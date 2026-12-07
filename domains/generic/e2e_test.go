package generic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/generic"
	"github.com/red-copilot/harness/platform/dispatch"
	"github.com/red-copilot/harness/platform/dispatch/storeclient"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitestore "github.com/red-copilot/harness/platform/store/sqlite"
	workercontract "github.com/red-copilot/harness/worker/contract"
	workerprocess "github.com/red-copilot/harness/worker/process"
)

type syntheticAgentRunner struct {
	mu    sync.Mutex
	tasks []workercontract.Task
}

func (r *syntheticAgentRunner) Run(_ context.Context, request workerprocess.AgentRequest) (workerprocess.AgentResponse, error) {
	frame := bytes.TrimSuffix(request.Stdin, []byte("\n"))
	if bytes.ContainsAny(frame, "\r\n") {
		return workerprocess.AgentResponse{}, fmt.Errorf("task is not one JSONL frame")
	}
	var task workercontract.Task
	if err := json.Unmarshal(frame, &task); err != nil {
		return workerprocess.AgentResponse{}, err
	}
	r.mu.Lock()
	r.tasks = append(r.tasks, task)
	r.mu.Unlock()
	result := workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:         core.FactFinding,
			Description:  "generic " + task.Action + " produced a search finding",
			EvidenceRefs: []string{"artifact://generic/" + task.TaskID},
		}},
		Reason: task.Action + " completed by synthetic generic worker",
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return workerprocess.AgentResponse{}, err
	}
	return workerprocess.AgentResponse{Stdout: append(encoded, '\n')}, nil
}

func (r *syntheticAgentRunner) tasksSnapshot() []workercontract.Task {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]workercontract.Task(nil), r.tasks...)
}

func TestSyntheticGenericClosureWithoutDocker(t *testing.T) {
	const (
		adminActor    = "dispatcher-admin"
		consumerActor = "consumer-1"
		workerActor   = "worker-1"
	)
	now := time.Unix(1_800_000_000, 0).UTC()
	clock := func() time.Time { return now }
	var counter atomic.Uint64
	ids := func(prefix string) string { return fmt.Sprintf("%s-%d", prefix, counter.Add(1)) }
	redactor := core.NewRedactor("registered-secret")
	pack := generic.New("registered-secret")
	registry := domain.NewRegistry()
	if err := registry.Register(pack); err != nil {
		t.Fatal(err)
	}

	database, err := sqlitestore.OpenFresh(filepath.Join(t.TempDir(), "generic-e2e.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitestore.NewStore(database,
		sqlitestore.WithClock(clock),
		sqlitestore.WithIDGenerator(ids),
		sqlitestore.WithRedactor(redactor),
		sqlitestore.WithGoalRule(pack.GoalRule()),
	)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	admin, err := storeclient.New(store, platformstore.Principal{Actor: adminActor, Role: protocol.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := storeclient.New(store, platformstore.Principal{Actor: consumerActor, Role: protocol.RoleConsumer})
	if err != nil {
		t.Fatal(err)
	}
	workerClient, err := storeclient.New(store, platformstore.Principal{Actor: workerActor, Role: protocol.RoleWorker})
	if err != nil {
		t.Fatal(err)
	}

	create := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create-project"},
		Origin:          protocol.Origin{Description: "authorized generic corpus registered-secret"},
		Goal:            protocol.Goal{Description: "find a citable search result"},
		Target:          protocol.Target{ID: "generic-target", Description: "authorized search corpus"},
		Pack:            protocol.Pack{ID: generic.ID, Version: generic.Version},
	}
	created := executeCommand(t, admin, protocol.CommandProjectCreate, "", "create-project", create)
	projectID := created.ProjectID

	runner := &syntheticAgentRunner{}
	processWorker, err := workerprocess.New([]string{"synthetic-generic-worker"}, workerprocess.WithRunner(runner))
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := dispatch.New(dispatch.Config{
		Admin:                 admin,
		Packs:                 registry,
		ProjectIDs:            []string{projectID},
		Workers:               []dispatch.Worker{{ID: workerActor, Capabilities: []string{"reason", "search"}, Client: workerClient, Worker: processWorker}},
		PollInterval:          10 * time.Millisecond,
		LeaseTTL:              10 * time.Second,
		HeartbeatInterval:     time.Second,
		StagnationWindow:      time.Minute,
		MaxProjectConcurrency: 1,
		MaxWorkerConcurrency:  1,
		Limits:                workercontract.DefaultLimits(),
		Now:                   clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	projection := readProjection(t, store, projectID)
	explorePriority := 25
	explore := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create-explore"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            core.IntentExplore,
		Action:          generic.ActionExplore,
		Priority:        &explorePriority,
	}
	executeCommand(t, admin, protocol.CommandIntentCreate, projectID, "create-explore", explore)
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	tasks := runner.tasksSnapshot()
	actions := make([]string, len(tasks))
	for i, task := range tasks {
		actions[i] = task.Action
		if task.PackID != generic.ID || task.PackVersion != generic.Version {
			t.Fatalf("worker task pack = %s@%s, want %s@%s", task.PackID, task.PackVersion, generic.ID, generic.Version)
		}
	}
	for _, want := range []string{domain.ActionBootstrap, domain.ActionReason, generic.ActionExplore} {
		if !containsString(actions, want) {
			t.Fatalf("worker actions = %v, missing %q", actions, want)
		}
	}
	projection = readProjection(t, store, projectID)
	findingIDs := factIDsByKind(projection, core.FactFinding)
	if len(findingIDs) != len(actions) {
		t.Fatalf("findings = %v, worker actions = %v", findingIDs, actions)
	}
	exploreIntent := intentByAction(projection, generic.ActionExplore)
	if exploreIntent == nil || exploreIntent.State != core.IntentConcluded || exploreIntent.Priority != explorePriority {
		t.Fatalf("explore intent = %+v", exploreIntent)
	}

	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-project"},
		CitedFacts:      append([]string{projection.Project.OriginFactID}, findingIDs...),
		Reason:          "consumer accepted synthetic generic findings",
	}
	executeCommand(t, consumer, protocol.CommandProjectComplete, projectID, "complete-project", complete)
	projection = readProjection(t, store, projectID)
	if projection.Project.Status != core.ProjectCompleted {
		t.Fatalf("status after complete = %s", projection.Project.Status)
	}
	if projection.Project.CompletionIntentID == "" {
		t.Fatal("completion intent not projected")
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatalf("verify completed project: %v", err)
	}
}

func executeCommand(t *testing.T, client *storeclient.Client, typ protocol.CommandType, projectID, commandID string, body any) protocol.WriteResult {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Execute(context.Background(), protocol.CommandEnvelope{
		Type: typ, ProjectID: projectID, CommandID: commandID, Body: encoded,
	})
	if err != nil {
		t.Fatalf("execute %s: %v", typ, err)
	}
	return result
}

func readProjection(t *testing.T, store *sqlitestore.Store, projectID string) core.Projection {
	t.Helper()
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

func factIDsByKind(projection core.Projection, kind core.FactKind) []string {
	ids := make([]string, 0)
	for _, id := range projection.FactIDs() {
		if projection.Facts[id].Kind == kind {
			ids = append(ids, id)
		}
	}
	return ids
}

func intentByAction(projection core.Projection, action string) *core.Intent {
	for _, id := range projection.IntentIDs() {
		intent := projection.Intents[id]
		if intent.Action == action {
			return &intent
		}
	}
	return nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
