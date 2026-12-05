package api_test

// This file seeds a real Run through the v5 journal and asserts the read-only
// API projects its exploration graph correctly. It exercises the same code path
// the operator UI uses, over a genuine store rather than a stub.

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/store/sqlite"
)

// seedRun writes a minimal but complete journal: run.created, then a running
// board carrying origin/goal/intent nodes plus the edges between them.
func seedRun(t *testing.T, store *sqlite.Store) (string, core.Manifest) {
	t.Helper()
	bridge := sqlite.NewV4Bridge(store)
	manifest := core.Manifest{
		SchemaVersion: core.ManifestSchemaVersion,
		RunID:         "run-api-1",
		Task:          core.Task{ID: "task-1", Objective: "take the flag"},
		Target:        core.TargetSpec{ID: "target-1", Addresses: []string{"10.0.0.1:80"}, Isolation: core.IsolationCallerManaged},
		Policy:        core.DefaultRunPolicy(),
		Reasoner:      core.AgentDescriptor{ID: "reasoner"},
		Executor:      core.AgentDescriptor{ID: "executor"},
		Verifier:      core.VerifierDescriptor{ID: "verifier"},
		CreatedAt:     time.Unix(1_700_000_000, 0).UTC(),
	}
	redactor := core.NewRedactor()
	sealed, err := redactor.SealManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := manifest.Digest()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_700_000_000, 0).UTC()
	newRecord := func(seq uint64, prev string, typ core.RecordType, payload any) core.Record {
		record, err := core.NewRecord(manifest.RunID, seq, typ, at, payload, prev)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	created := newRecord(1, digest, core.RecordRunCreated, core.RunCreatedRecord{
		TaskID: manifest.Task.ID, TargetID: manifest.Target.ID, ManifestDigest: digest,
		ReasonerID: manifest.Reasoner.ID, ExecutorID: manifest.Executor.ID,
	})
	batch, err := redactor.SealBatch(core.Batch{
		RunID: manifest.RunID, ExpectedHead: 0,
		State:   &core.State{RunID: manifest.RunID, Phase: core.PhaseQueued},
		Records: []core.Record{created},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := bridge.Create(t.Context(), sealed, batch)
	if err != nil {
		t.Fatal(err)
	}

	originNode := core.Node{ID: "origin", RunID: manifest.RunID, Kind: core.NodeFact, State: core.NodeConfirmed, CreatedAt: at, UpdatedAt: at}
	goalNode := core.Node{ID: "goal", RunID: manifest.RunID, Kind: core.NodeGoal, State: core.NodeOpen, CreatedAt: at, UpdatedAt: at}
	intentNode := core.Node{ID: "intent-1", RunID: manifest.RunID, Kind: core.NodeIntent, State: core.NodeOpen, CreatedAt: at, UpdatedAt: at}
	factNode := core.Node{ID: "fact-1", RunID: manifest.RunID, Kind: core.NodeFact, State: core.NodeConfirmed,
		Payload: []byte(`{"claim_id":"claim-1"}`), CreatedAt: at, UpdatedAt: at}
	contentHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	evidence := core.Artifact{
		ID: contentHash, RunID: manifest.RunID, AttemptID: "attempt-1", SessionID: "executor-1",
		Name: "evidence.txt", MediaType: "text/plain", Size: 5,
		SHA256: contentHash, CreatedAt: at,
	}
	observation := core.Observation{
		ID: "obs-1", RunID: manifest.RunID, IntentID: "intent-1", AttemptID: "attempt-1",
		Kind: "test.result", Summary: "observed", Target: "target-1",
		Evidence: []core.Artifact{evidence}, CreatedAt: at,
	}
	evidenceClaim := core.Claim{
		ID: "claim-1", RunID: manifest.RunID, TaskID: manifest.Task.ID, Kind: core.ClaimFinding,
		Description: "found the flag", SourceIntentID: "intent-1",
		ObservationIDs: []string{"obs-1"}, ArtifactIDs: []string{contentHash}, CreatedAt: at,
	}
	var records []core.Record
	prev, seq := state.HeadHash, state.HeadSeq
	add := func(typ core.RecordType, payload any) {
		seq++
		record := newRecord(seq, prev, typ, payload)
		prev = record.Hash
		records = append(records, record)
	}
	add(core.RecordRunPhase, core.RunPhaseRecord{From: core.PhaseQueued, To: core.PhaseRunning, At: at})
	add(core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: core.Claim{ID: "origin", RunID: manifest.RunID, TaskID: manifest.Task.ID, Kind: core.ClaimOrigin, Description: "take the flag", CreatedAt: at}})
	add(core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: core.Claim{ID: "goal", RunID: manifest.RunID, TaskID: manifest.Task.ID, Kind: core.ClaimGoal, Description: "take the flag", CreatedAt: at}})
	add(core.RecordIntentProposed, core.IntentProposedRecord{Intent: core.Intent{ID: "intent-1", RunID: manifest.RunID, FromClaimIDs: []string{"origin"}, Description: "probe", State: core.IntentOpen, CreatedAt: at}})
	add(core.RecordIntentClaimed, core.IntentClaimedRecord{IntentID: "intent-1", ExecutorID: "executor-1", At: at})
	add(core.RecordAttemptStarted, core.AttemptStartedRecord{Attempt: core.IntentAttempt{ID: "attempt-1", RunID: manifest.RunID, IntentID: "intent-1", SessionID: "executor-1", Phase: core.IntentAttemptRunning, StartedAt: at}})
	add(core.RecordArtifactStored, core.ArtifactStoredRecord{Artifact: evidence})
	add(core.RecordObservationCreated, core.ObservationCreatedRecord{Observation: observation})
	add(core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: evidenceClaim})
	for _, node := range []core.Node{originNode, goalNode, intentNode, factNode} {
		add(core.RecordNodeCreated, core.NodeCreatedRecord{Node: node})
	}
	add(core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{RunID: manifest.RunID, From: "origin", Rel: core.EdgeSpawns, To: "goal", CreatedAt: at}})
	add(core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{RunID: manifest.RunID, From: "origin", Rel: core.EdgeDerivedFrom, To: "intent-1", CreatedAt: at}})
	add(core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{RunID: manifest.RunID, From: "intent-1", Rel: core.EdgeYields, To: "fact-1", CreatedAt: at}})
	add(core.RecordGoalMet, core.GoalMetRecord{GoalID: "goal", EvidenceID: "fact-1", Reason: "proven", At: at})

	running := core.State{RunID: manifest.RunID, Phase: core.PhaseRunning}
	next, err := redactor.SealBatch(core.Batch{
		RunID: manifest.RunID, ExpectedHead: state.HeadSeq,
		State: &running, Records: records,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.Append(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	return manifest.RunID, manifest
}

func TestRunGraphProjection(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runID, _ := seedRun(t, store)
	handler := api.New(store, "test.db").Handler()

	rec := get(t, handler, "/api/runs/"+runID+"/graph")
	if rec.Code != 200 {
		t.Fatalf("graph status = %d body = %s", rec.Code, rec.Body)
	}
	var graph struct {
		RunID    string      `json:"run_id"`
		Revision uint64      `json:"revision"`
		Nodes    []core.Node `json:"nodes"`
		Edges    []core.Edge `json:"edges"`
		GoalsMet bool        `json:"goals_met"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &graph); err != nil {
		t.Fatal(err)
	}
	if graph.RunID != runID {
		t.Fatalf("run_id = %q", graph.RunID)
	}
	if len(graph.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4", len(graph.Nodes))
	}
	// Three explicit edges plus the proves edge that GoalMetRecord adds.
	if len(graph.Edges) != 4 {
		t.Fatalf("edges = %d, want 4", len(graph.Edges))
	}
	if !graph.GoalsMet {
		t.Fatal("goals_met should be true after prove_goal")
	}
}

func TestRunSummaryCounts(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runID, _ := seedRun(t, store)
	handler := api.New(store, "test.db").Handler()

	rec := get(t, handler, "/api/runs/"+runID)
	if rec.Code != 200 {
		t.Fatalf("summary status = %d body = %s", rec.Code, rec.Body)
	}
	var summary struct {
		RunID      string `json:"run_id"`
		Nodes      int    `json:"nodes"`
		GoalsMet   int    `json:"goals_met"`
		GoalsTotal int    `json:"goals_total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.GoalsTotal != 1 || summary.GoalsMet != 1 {
		t.Fatalf("goals = %d/%d, want 1/1", summary.GoalsMet, summary.GoalsTotal)
	}
	if summary.Nodes != 4 {
		t.Fatalf("nodes = %d, want 4", summary.Nodes)
	}
}

var _ = engine.V5Store(nil)
