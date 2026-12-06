package workbench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
	"github.com/red-copilot/harness/runtime"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/store/sqlite"
)

type fixedIDs struct{ n int }

func (f *fixedIDs) NewRunID() (string, error) {
	f.n++
	return "run-" + string(rune('0'+f.n)), nil
}

func newTestSupervisor(t *testing.T, maxQueued int) (*Supervisor, *sqlite.Store, *sqlite.Store) {
	t.Helper()
	dir := t.TempDir()
	workbenchDir := filepath.Join(dir, "workbench")
	if err := os.MkdirAll(workbenchDir, 0o700); err != nil {
		t.Fatal(err)
	}
	presets := `version: workbench/v1
presets:
  - id: default
    name: Default
    reasoner: {id: planner}
    executor: {id: executor}
`
	if err := os.WriteFile(filepath.Join(workbenchDir, "presets.yaml"), []byte(presets), 0o600); err != nil {
		t.Fatal(err)
	}
	sidecar, err := store.Open(workbenchDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sidecar.CreateTarget(store.Target{ID: "target-1", Name: "Lab", Addresses: []string{"10.0.0.1"}}); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "harness.db")
	writeStore, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writeStore.Close() })
	readStore, err := sqlite.OpenReadOnly(dbPath)
	if err != nil {
		_ = writeStore.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readStore.Close() })
	runner, err := kernel.New(kernel.Config{
		Store: sqlite.NewV4Bridge(writeStore), Clock: runtime.SystemClock{}, IDs: runtime.CryptoIDs{},
		Secrets: runtime.OSSecrets{}, Workspace: runtime.OSWorkspace{}, MaxSessions: 4,
		CloseTimeout: time.Second, FinalizeTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := New(Config{
		Sidecar: sidecar, Bridge: sqlite.NewV4Bridge(writeStore), ReadStore: readStore, Runner: runner,
		Starter: docker.NewWithOwner("test"), IDs: &fixedIDs{}, Secrets: runtime.OSSecrets{}, Owner: "test",
		MaxRuns: 1, MaxQueued: maxQueued, Recovery: RecoveryNone,
	})
	if err != nil {
		t.Fatal(err)
	}
	return supervisor, writeStore, readStore
}

func TestStartIsDurableIdempotentAndBounded(t *testing.T) {
	supervisor, _, _ := newTestSupervisor(t, 1)
	actor := auth.Principal{Name: "alice", Role: auth.RoleOperator}
	request := StartRequest{
		PresetID: "default", TargetID: "target-1", Task: StartTask{Objective: "find flag"},
		IdempotencyKey: "same-key",
	}
	first, err := supervisor.Start(context.Background(), actor, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := supervisor.Start(context.Background(), actor, request)
	if err != nil {
		t.Fatal(err)
	}
	if first.RunID != second.RunID || !second.Reused {
		t.Fatalf("idempotent results = %+v %+v", first, second)
	}
	request.Task.Objective = "different objective"
	if _, err := supervisor.Start(context.Background(), actor, request); err == nil || err.(*Error).Code != "conflict" {
		t.Fatalf("changed idempotent request err = %v", err)
	}
	other := request
	other.IdempotencyKey = "other-key"
	if _, err := supervisor.Start(context.Background(), actor, other); err == nil || err.(*Error).Code != "capacity_exhausted" {
		t.Fatalf("capacity err = %v", err)
	}

	record, ok := supervisor.Sidecar().RunIndex(first.RunID)
	if !ok || record.Status != store.IndexQueued {
		t.Fatalf("run index = %+v ok=%v", record, ok)
	}
	var queued QueuedRequest
	if err := json.Unmarshal(record.Request, &queued); err != nil || queued.Request.PresetID != "default" {
		t.Fatalf("queued request = %+v err=%v", queued, err)
	}
}

func TestPolicyOverrideOnlyTouchesSafeSubset(t *testing.T) {
	base := core.DefaultRunPolicy()
	base.Exploration.MaxToolCallsPerAttempt = 9
	value, duration := 7, Duration(3*time.Minute)
	got := applyPolicyOverride(base, &PolicyOverride{
		MaxTotalIntents: &value, MaxWallTimePerAttempt: &duration,
		Budget: &BudgetOverride{WallTime: &duration},
	})
	if got.Exploration.MaxTotalIntents != 7 || got.Exploration.MaxWallTimePerAttempt != 3*time.Minute || got.Budget.WallTime != 3*time.Minute {
		t.Fatalf("policy = %+v", got)
	}
	if got.Exploration.MaxToolCallsPerAttempt != 9 {
		t.Fatalf("unrelated field changed: %+v", got.Exploration)
	}
}

func TestReuseResultRejectsDigestMismatch(t *testing.T) {
	supervisor, _, _ := newTestSupervisor(t, 1)
	existing := store.RunIndexRecord{RunID: "run-1", RequestDigest: "digest-a", Status: store.IndexQueued}
	if _, err := supervisor.reuseResult(existing, "digest-b"); err == nil || err.(*Error).Code != "conflict" {
		t.Fatalf("mismatched digest err = %v", err)
	}
	result, err := supervisor.reuseResult(existing, "digest-a")
	if err != nil || !result.Reused || result.RunID != "run-1" {
		t.Fatalf("matching digest result = %+v err=%v", result, err)
	}
}

func TestQueuedRequestPinsTargetSnapshot(t *testing.T) {
	supervisor, _, _ := newTestSupervisor(t, 1)
	actor := auth.Principal{Name: "alice", Role: auth.RoleOperator}
	result, err := supervisor.Start(context.Background(), actor, StartRequest{
		PresetID: "default", TargetID: "target-1", Task: StartTask{Objective: "find flag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	record, ok := supervisor.Sidecar().RunIndex(result.RunID)
	if !ok {
		t.Fatal("missing run index")
	}
	var queued QueuedRequest
	if err := json.Unmarshal(record.Request, &queued); err != nil {
		t.Fatal(err)
	}
	if queued.Target == nil || len(queued.Target.Addresses) != 1 || queued.Target.Addresses[0] != "10.0.0.1" {
		t.Fatalf("snapshot = %+v", queued.Target)
	}

	target, err := supervisor.Sidecar().GetTarget("target-1")
	if err != nil {
		t.Fatal(err)
	}
	target.Addresses = []string{"10.9.9.9"}
	if _, err := supervisor.Sidecar().UpdateTarget("target-1", target.ETag, target); err != nil {
		t.Fatal(err)
	}
	record, _ = supervisor.Sidecar().RunIndex(result.RunID)
	if err := json.Unmarshal(record.Request, &queued); err != nil {
		t.Fatal(err)
	}
	if queued.Target.Addresses[0] != "10.0.0.1" {
		t.Fatalf("queued snapshot was rebound to %v", queued.Target.Addresses)
	}
}

func TestCancelPersistsQueuedCancellation(t *testing.T) {
	supervisor, _, _ := newTestSupervisor(t, 1)
	actor := auth.Principal{Name: "alice", Role: auth.RoleOperator}
	result, err := supervisor.Start(context.Background(), actor, StartRequest{
		PresetID: "default", TargetID: "target-1", Task: StartTask{Objective: "find flag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.Cancel(context.Background(), result.RunID); err != nil {
		t.Fatal(err)
	}
	record, ok := supervisor.Sidecar().RunIndex(result.RunID)
	if !ok || record.Status != store.IndexCancelled {
		t.Fatalf("queued cancel index = %+v ok=%v", record, ok)
	}
}

func TestCancelPersistsActiveCancellationIntent(t *testing.T) {
	supervisor, _, _ := newTestSupervisor(t, 1)
	if err := supervisor.Sidecar().AppendRunIndex(store.RunIndexRecord{
		RunID: "run-active", PresetID: "default", TargetID: "target-1", Actor: "alice", Status: store.IndexRunning,
	}); err != nil {
		t.Fatal(err)
	}
	supervisor.mu.Lock()
	supervisor.active["run-active"] = &activeRun{}
	supervisor.mu.Unlock()
	if err := supervisor.Cancel(context.Background(), "run-active"); err != nil {
		t.Fatal(err)
	}
	record, _ := supervisor.Sidecar().RunIndex("run-active")
	if record.Status != store.IndexCancelling {
		t.Fatalf("active cancel index = %+v", record)
	}
	supervisor.mu.Lock()
	requested := supervisor.active["run-active"] != nil && supervisor.active["run-active"].cancelRequested
	supervisor.mu.Unlock()
	if !requested {
		t.Fatal("cancel intent was not recorded in memory")
	}
}
