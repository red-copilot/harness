package kernel_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
	"github.com/red-copilot/harness/store/sqlite"
)

type testClock struct {
	mu   sync.Mutex
	tick int64
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick++
	return time.Unix(1_700_000_000, c.tick*int64(time.Millisecond)).UTC()
}

type testIDs struct {
	mu   sync.Mutex
	next uint64
}

func (i *testIDs) NewRunID() (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.next++
	return "run-" + itoa(i.next), nil
}

func itoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for v > 0 {
		pos--
		buf[pos] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[pos:])
}

type testSecrets struct{}

func (testSecrets) LookupEnv(name string) (string, bool) { return os.LookupEnv(name) }

type fakeSession struct {
	events   chan engine.AgentEvent
	mu       sync.Mutex
	calls    int
	prompt   func(context.Context, string, int) error
	abortErr error
	closeErr error
}

func (s *fakeSession) Prompt(ctx context.Context, text string) error {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	if s.prompt != nil {
		return s.prompt(ctx, text, call)
	}
	select {
	case s.events <- engine.AgentEvent{Kind: engine.AgentEventSettled}:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}
func (s *fakeSession) Reset(context.Context) error         { return nil }
func (s *fakeSession) Events() <-chan engine.AgentEvent    { return s.events }
func (s *fakeSession) Logs() <-chan core.LogEvent          { return nil }
func (s *fakeSession) Abort(context.Context) error         { return s.abortErr }
func (s *fakeSession) Close(context.Context) error         { return s.closeErr }
func (s *fakeSession) Steer(context.Context, string) error { return nil }

func (s *fakeSession) Usage() core.Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return core.Usage{
		InputTokens: 10 * s.calls, OutputTokens: 5 * s.calls, TotalTokens: 15 * s.calls,
		ModelCalls: s.calls, ToolCalls: 2 * s.calls, CostUSD: 0.01 * float64(s.calls),
	}
}

type fakeRuntime struct {
	mu  sync.Mutex
	new func(engine.RuntimeRequest) engine.AgentSession
}

func (r *fakeRuntime) NewSession(_ context.Context, req engine.RuntimeRequest) (engine.AgentSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.new(req), nil
}

func writeSession(workspace, report string, evidence map[string]string) *fakeSession {
	session := &fakeSession{events: make(chan engine.AgentEvent, 8)}
	session.prompt = func(ctx context.Context, _ string, _ int) error {
		if err := os.MkdirAll(workspace, 0o700); err != nil {
			return err
		}
		for name, content := range evidence {
			if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(workspace, "report.json"), []byte(report), 0o600); err != nil {
			return err
		}
		select {
		case session.events <- engine.AgentEvent{Kind: engine.AgentEventSettled}:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
	return session
}

// Reason strategies.
type scriptedReason struct {
	mu        sync.Mutex
	calls     int
	goalFirst bool
	zero      bool
	delay     time.Duration
}

func (s *scriptedReason) Prompt(core.ReasonRequest) (string, error) {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return "reason", nil
}

func (s *scriptedReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	if s.zero {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	if s.goalFirst || call > 1 {
		from := observedClaimID(req.Claims)
		if from == "" {
			from = "origin"
		}
		return core.ReasonReport{BoardRevision: req.BoardRevision, GoalCandidate: &core.GoalCandidate{
			From: []string{from}, Description: "evidence should satisfy the goal",
		}}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
		From: []string{"origin"}, Description: "probe the target",
	}}}, nil
}

type testExplore struct{}

func (testExplore) ExecutePrompt(core.ExploreRequest) (string, error)  { return "explore", nil }
func (testExplore) ConcludePrompt(core.ExploreRequest) (string, error) { return "conclude", nil }
func (testExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{Kind: core.ClaimNegative, Description: "no signal", ObservationRefs: []string{"obs-1"}},
		Observations: []core.ObservationProposal{{
			LocalID: "obs-1", Kind: "test.result", Summary: "no signal", Target: "target-1",
			EvidenceFiles: []string{"evidence.txt"},
		}},
	}, nil
}

type testVerifier struct {
	mu    sync.Mutex
	calls int
	fn    func(context.Context, core.VerifyRequest) (core.Verdict, error)
}

func (v *testVerifier) Verify(ctx context.Context, req core.VerifyRequest) (core.Verdict, error) {
	v.mu.Lock()
	v.calls++
	v.mu.Unlock()
	if v.fn != nil {
		return v.fn(ctx, req)
	}
	return core.Verdict{Success: true, Score: 70}, nil
}

func (v *testVerifier) count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls
}

func testPolicy() core.RunPolicy {
	policy := core.DefaultRunPolicy()
	policy.Exploration.MaxAttemptsPerIntent = 1
	policy.Exploration.MaxTotalIntents = 4
	policy.Exploration.EnginePollInterval = 5 * time.Millisecond
	policy.Exploration.MaxReasonerWallTime = 2 * time.Second
	policy.Exploration.MaxWallTimePerAttempt = 2 * time.Second
	policy.Exploration.ConcludeTimeout = time.Second
	policy.Exploration.DrainTimeout = 500 * time.Millisecond
	policy.Exploration.MaxReasonerFailures = 2
	return policy
}

func testSpec(reason core.ReasonStrategy, verifier engine.Verifier) kernel.Spec {
	reasonRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, nil)
	}}
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
	}}
	spec := kernel.Spec{
		Task:            core.Task{ID: "task-1", Objective: "test the authorized target"},
		Target:          core.TargetSpec{ID: "target-1", Addresses: []string{"10.0.0.1:80"}, Isolation: core.IsolationCallerManaged},
		Policy:          testPolicy(),
		Reasoner:        engine.AgentSpec{ID: "reasoner", Runtime: reasonRuntime},
		Executor:        engine.AgentSpec{ID: "executor", Runtime: executorRuntime},
		ReasonStrategy:  reason,
		ExploreStrategy: testExplore{},
		Verifier:        verifier,
	}
	if verifier != nil {
		spec.VerifierDigest = "test-verifier-digest"
	}
	return spec
}

type storeFactory struct {
	name string
	open func(t *testing.T) engine.V5Store
}

func storeFactories() []storeFactory {
	return []storeFactory{
		{name: "v5", open: func(t *testing.T) engine.V5Store {
			store, err := sqlite.OpenV5Fresh(filepath.Join(t.TempDir(), "harness.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			return store
		}},
		{name: "bridge", open: func(t *testing.T) engine.V5Store {
			store, err := sqlite.Open(filepath.Join(t.TempDir(), "harness.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			return sqlite.NewV4Bridge(store)
		}},
	}
}

func newRunner(t *testing.T, store engine.V5Store) *kernel.Runner {
	t.Helper()
	runner, err := kernel.New(kernel.Config{
		Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(),
		CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func TestKernelLifecycleSucceedsOnlyFromVerifier(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			verifier := &testVerifier{}
			result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, verifier))
			if err != nil {
				t.Fatal(err)
			}
			if result.Phase != core.PhaseTerminal || result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("result = %+v", result)
			}
			if result.Verdict == nil || !result.Verdict.Success || result.Verdict.Authority != core.VerdictAuthorityVerifier {
				t.Fatalf("verdict = %+v", result.Verdict)
			}
			if verifier.count() != 1 {
				t.Fatalf("verifier calls = %d, want 1", verifier.count())
			}
			if len(result.Claims) != 3 || len(result.Intents) != 1 || len(result.Attempts) != 1 || len(result.Observations) != 1 || len(result.Artifacts) != 1 {
				t.Fatalf("board projection = claims %d intents %d attempts %d observations %d artifacts %d",
					len(result.Claims), len(result.Intents), len(result.Attempts), len(result.Observations), len(result.Artifacts))
			}
			if result.Usage.TotalTokens == 0 || result.Usage.ModelCalls != 3 {
				t.Fatalf("usage = %+v, want single accounting for two turns", result.Usage)
			}
			ctx := context.Background()
			if err := store.VerifyChain(ctx, result.RunID); err != nil {
				t.Fatal(err)
			}
			board, err := store.Board(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			// 16 records plus the origin->goal spawns edge and two mirrored Intent
			// node transitions (open->running on claim, running->done on
			// conclusion). The graph mirrors the Intent lifecycle so a planner can
			// tell finished work from unstarted work when it reads the graph back.
			if board.Revision != 19 {
				t.Fatalf("board revision = %d, want 19", board.Revision)
			}
			verdict, err := store.Verdict(ctx, result.RunID)
			if err != nil || verdict == nil || !verdict.Success {
				t.Fatalf("stored verdict = %+v, err = %v", verdict, err)
			}
			if _, err := runner.Resume(ctx, result.RunID, testSpec(&scriptedReason{}, verifier)); err == nil {
				t.Fatal("terminal run accepted for resume")
			}
			if err := runner.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKernelRunResultAndPersistedVerdictAreRedacted(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			const secret = "oc_sk_kernel_result"
			store := factory.open(t)
			runner := newRunner(t, store)
			verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
				return core.Verdict{Success: true, Message: "verified with " + secret, Evidence: []byte(`{"token":"` + secret + `"}`)}, nil
			}}
			spec := testSpec(&scriptedReason{}, verifier)
			spec.KnownSecrets = []string{secret}
			result, err := runner.Run(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if result.Verdict == nil || !result.Verdict.Success {
				t.Fatalf("verdict = %+v", result.Verdict)
			}
			encoded, err := core.CanonicalJSON(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("RunResult leaked a registered secret: %s", encoded)
			}
			persisted, err := store.Verdict(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			persistedJSON, err := core.CanonicalJSON(persisted)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(persistedJSON), secret) {
				t.Fatalf("persisted verdict leaked a registered secret: %s", persistedJSON)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelRunErrorIsRedactedButKeepsChain(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			const secret = "oc_sk_kernel_error"
			sentinel := errors.New("verifier exploded with " + secret)
			runner := newRunner(t, factory.open(t))
			verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
				return core.Verdict{}, sentinel
			}}
			spec := testSpec(&scriptedReason{}, verifier)
			spec.KnownSecrets = []string{secret}
			result, err := runner.Run(context.Background(), spec)
			if err == nil {
				t.Fatal("expected the verifier error to fail the run")
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("run error leaked a registered secret: %v", err)
			}
			if !errors.Is(err, sentinel) {
				t.Fatalf("redacted error lost its chain: %v", err)
			}
			if result.Outcome != core.OutcomeFailed {
				t.Fatalf("outcome = %q, want failed", result.Outcome)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// leakingExplore wraps the standard test explorer but puts a secret into the
// model-authored claim description, proving the redactor scrubs persisted
// output even when the secret came through env_from.
type leakingExplore struct {
	testExplore
	secret string
}

func (e leakingExplore) Parse(req core.ExploreRequest, turn core.TurnResult) (core.AttemptReport, error) {
	report, err := e.testExplore.Parse(req, turn)
	if report.Claim != nil {
		report.Claim.Description = "model leaked " + e.secret
	}
	return report, err
}

func TestKernelEnvFromSecretIsRedactedInPersistedRun(t *testing.T) {
	const secret = "oc_sk_env_from_value"
	t.Setenv("EXECUTOR_TOKEN", secret)
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			spec := testSpec(&scriptedReason{}, nil)
			spec.Executor.EnvFrom = []string{"EXECUTOR_TOKEN"}
			spec.ExploreStrategy = leakingExplore{secret: secret}
			result, _ := runner.Run(context.Background(), spec)
			events, err := store.Events(context.Background(), result.RunID, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) == 0 {
				t.Fatal("expected persisted journal records")
			}
			encoded, err := core.CanonicalJSON(events)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("env_from secret reached the journal: %s", encoded)
			}
			resultJSON, err := core.CanonicalJSON(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(resultJSON), secret) {
				t.Fatalf("env_from secret reached RunResult: %s", resultJSON)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelVerifierFailureIsNotSuccess(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			runner := newRunner(t, factory.open(t))
			verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
				return core.Verdict{Success: false, Message: "not confirmed"}, nil
			}}
			result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, verifier))
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != core.OutcomeFailed || result.Verdict == nil || result.Verdict.Success {
				t.Fatalf("result = %+v", result)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelVerifierPanicFailsClosed(t *testing.T) {
	runner := newRunner(t, storeFactories()[0].open(t))
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		panic("verifier exploded")
	}}
	result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, verifier))
	if err == nil || !strings.Contains(err.Error(), "panic: verifier exploded") {
		t.Fatalf("err = %v, want verifier panic", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %q, want failed", result.Outcome)
	}
	_ = runner.Close(context.Background())
}

func TestKernelStagnationNeverVerifies(t *testing.T) {
	runner := newRunner(t, storeFactories()[0].open(t))
	verifier := &testVerifier{}
	result, err := runner.Run(context.Background(), testSpec(&scriptedReason{zero: true}, verifier))
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeStagnated {
		t.Fatalf("outcome = %q, want stagnated", result.Outcome)
	}
	if verifier.count() != 0 {
		t.Fatalf("verifier called %d times during stagnation", verifier.count())
	}
	_ = runner.Close(context.Background())
}

func TestKernelCancelFinalizesCancelled(t *testing.T) {
	factory := storeFactories()[0]
	store := factory.open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{delay: time.Second}, &testVerifier{})
	run, err := runner.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case record := <-run.Events():
			if record.Type == core.RecordReasonStarted {
				_ = run.Cancel(context.Background())
				result, waitErr := run.Wait(context.Background())
				if !errors.Is(waitErr, context.Canceled) {
					t.Fatalf("wait err = %v, want context canceled", waitErr)
				}
				if result.Outcome != core.OutcomeCancelled {
					t.Fatalf("outcome = %q, want cancelled", result.Outcome)
				}
				state, err := store.State(context.Background(), run.ID)
				if err != nil || state.Phase != core.PhaseTerminal || state.Outcome != core.OutcomeCancelled {
					t.Fatalf("state = %+v, err = %v", state, err)
				}
				_ = runner.Close(context.Background())
				return
			}
		case <-deadline:
			t.Fatal("reason.started not observed")
		}
	}
}

// seedRunningRun writes a crashed Run whose intent is claimed by an in-flight
// attempt. Resume must normalize both before continuing.
func seedRunningRun(t *testing.T, store engine.V5Store, manifest core.Manifest, opts ...func(*core.State)) {
	t.Helper()
	ctx := context.Background()
	at := time.Unix(1_700_000_500, 0).UTC()
	redactor := core.NewRedactor()
	sealedManifest, err := redactor.SealManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := manifest.Digest()
	if err != nil {
		t.Fatal(err)
	}
	build := func(start uint64, prev string, items ...struct {
		typ     core.RecordType
		payload any
	}) ([]core.Record, string) {
		recs := make([]core.Record, 0, len(items))
		for i, item := range items {
			record, err := core.NewRecord(manifest.RunID, start+uint64(i), item.typ, at, item.payload, prev)
			if err != nil {
				t.Fatal(err)
			}
			recs = append(recs, record)
			prev = record.Hash
		}
		return recs, prev
	}
	created, _ := build(1, digest, struct {
		typ     core.RecordType
		payload any
	}{core.RecordRunCreated, core.RunCreatedRecord{TaskID: manifest.Task.ID, TargetID: manifest.Target.ID, ManifestDigest: digest, ReasonerID: manifest.Reasoner.ID, ExecutorID: manifest.Executor.ID}})
	first, err := redactor.SealBatch(core.Batch{RunID: manifest.RunID, ExpectedHead: 0, State: &core.State{RunID: manifest.RunID, Phase: core.PhaseQueued}, Records: created})
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Create(ctx, sealedManifest, first)
	if err != nil {
		t.Fatal(err)
	}
	origin := core.Claim{ID: "origin", RunID: manifest.RunID, TaskID: manifest.Task.ID, Kind: core.ClaimOrigin, Description: manifest.Task.Objective, CreatedAt: at}
	goal := core.Claim{ID: "goal", RunID: manifest.RunID, TaskID: manifest.Task.ID, Kind: core.ClaimGoal, Description: manifest.Task.Objective, CreatedAt: at}
	intent := core.Intent{ID: "intent-1", RunID: manifest.RunID, FromClaimIDs: []string{"origin"}, Description: "probe", State: core.IntentOpen, CreatedAt: at}
	attempt := core.IntentAttempt{ID: "attempt-1", RunID: manifest.RunID, IntentID: intent.ID, SessionID: "executor", Phase: core.IntentAttemptRunning, StartedAt: at}
	originNode := core.Node{ID: "origin", RunID: manifest.RunID, Kind: core.NodeFact, State: core.NodeConfirmed, CreatedAt: at, UpdatedAt: at}
	goalNode := core.Node{ID: "goal", RunID: manifest.RunID, Kind: core.NodeGoal, State: core.NodeOpen, CreatedAt: at, UpdatedAt: at}
	// The crashed process left the intent node running; resume normalization must
	// reopen both the Intent and its graph mirror.
	intentNode := core.Node{ID: "intent-1", RunID: manifest.RunID, Kind: core.NodeIntent, State: core.NodeRunning, CreatedAt: at, UpdatedAt: at}
	spawnEdge := core.Edge{RunID: manifest.RunID, From: "origin", Rel: core.EdgeSpawns, To: "goal", CreatedAt: at}
	derivedEdge := core.Edge{RunID: manifest.RunID, From: "origin", Rel: core.EdgeDerivedFrom, To: "intent-1", CreatedAt: at}
	phase1, _ := build(state.HeadSeq+1, state.HeadHash,
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordRunPhase, core.RunPhaseRecord{From: core.PhaseQueued, To: core.PhaseProvisioning, At: at}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: origin}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordNodeCreated, core.NodeCreatedRecord{Node: originNode}},
	)
	provisioning := core.State{RunID: manifest.RunID, Phase: core.PhaseProvisioning}
	batch, err := redactor.SealBatch(core.Batch{RunID: manifest.RunID, ExpectedHead: state.HeadSeq, State: &provisioning, BoardRevision: 2, Records: phase1})
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.Append(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	phase2, _ := build(result.State.HeadSeq+1, result.State.HeadHash,
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordRunPhase, core.RunPhaseRecord{From: core.PhaseProvisioning, To: core.PhaseRunning, At: at}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: goal}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordNodeCreated, core.NodeCreatedRecord{Node: goalNode}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: spawnEdge}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordIntentProposed, core.IntentProposedRecord{Intent: intent}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordNodeCreated, core.NodeCreatedRecord{Node: intentNode}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: derivedEdge}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordIntentClaimed, core.IntentClaimedRecord{IntentID: intent.ID, ExecutorID: "executor", At: at}},
		struct {
			typ     core.RecordType
			payload any
		}{core.RecordAttemptStarted, core.AttemptStartedRecord{Attempt: attempt}},
	)
	running := core.State{RunID: manifest.RunID, Phase: core.PhaseRunning}
	for _, opt := range opts {
		opt(&running)
	}
	batch, err = redactor.SealBatch(core.Batch{RunID: manifest.RunID, ExpectedHead: result.State.HeadSeq, State: &running, BoardRevision: 10, Records: phase2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, batch); err != nil {
		t.Fatal(err)
	}
}

// seedExtraGraphNodes appends filler confirmed fact nodes so a test can exceed
// the prompt graph budget without driving dozens of rounds.
func seedExtraGraphNodes(t *testing.T, store engine.V5Store, runID string, count int) {
	t.Helper()
	ctx := context.Background()
	state, err := store.State(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	redactor := core.NewRedactor()
	at := time.Unix(1_700_000_600, 0).UTC()
	prev := state.HeadHash
	records := make([]core.Record, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("filler-%03d", i)
		payload, err := core.CanonicalJSON(map[string]any{"description": id})
		if err != nil {
			t.Fatal(err)
		}
		node := core.Node{ID: id, RunID: runID, Kind: core.NodeFact, State: core.NodeConfirmed,
			Payload: payload, CreatedAt: at.Add(time.Duration(i) * time.Second), UpdatedAt: at}
		record, err := core.NewRecord(runID, state.HeadSeq+uint64(i)+1, core.RecordNodeCreated, at, core.NodeCreatedRecord{Node: node}, prev)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
		prev = record.Hash
	}
	next := state
	next.HeadSeq = state.HeadSeq + uint64(count)
	next.HeadHash = prev
	next.BoardRevision = state.BoardRevision + uint64(count)
	sealed, err := redactor.SealBatch(core.Batch{
		RunID: runID, ExpectedHead: state.HeadSeq, State: &next,
		BoardRevision: next.BoardRevision, Records: records,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, sealed); err != nil {
		t.Fatal(err)
	}
}

func TestKernelJournalsGraphTruncation(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			spec := testSpec(&scriptedReason{}, &testVerifier{})
			manifest := spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC())
			seedRunningRun(t, store, manifest)
			seedExtraGraphNodes(t, store, "run-1", 90)

			run, err := runner.Resume(context.Background(), "run-1", spec)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := run.Wait(context.Background()); err != nil {
				t.Fatal(err)
			}
			events, err := store.Events(context.Background(), "run-1", 0)
			if err != nil {
				t.Fatal(err)
			}
			reasonTruncated, exploreTruncated := false, false
			for _, record := range events {
				if record.Type != core.RecordContextTruncated {
					continue
				}
				payload, err := core.DecodeRecord(record)
				if err != nil {
					t.Fatal(err)
				}
				truncation := payload.(core.ContextTruncatedRecord)
				if truncation.Dropped <= 0 {
					t.Fatalf("graph truncation record has no drops: %+v", truncation)
				}
				if truncation.Context == "graph:reason" {
					reasonTruncated = true
				}
				if strings.HasPrefix(truncation.Context, "graph:explore:") {
					exploreTruncated = true
				}
			}
			if !reasonTruncated {
				t.Fatal("graph truncation was not journaled for the planner")
			}
			if !exploreTruncated {
				t.Fatal("graph truncation was not journaled for an executor")
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelResumeNormalizesAndContinues(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			spec := testSpec(&scriptedReason{goalFirst: true}, &testVerifier{})
			manifest := spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC())
			seedRunningRun(t, store, manifest)
			run, err := runner.Resume(context.Background(), "run-1", spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("result = %+v", result)
			}
			events, err := store.Events(context.Background(), "run-1", 0)
			if err != nil {
				t.Fatal(err)
			}
			resumed := false
			nodeReopened := false
			for _, record := range events {
				switch record.Type {
				case core.RecordRunResumed:
					resumed = true
					payload, err := core.DecodeRecord(record)
					if err != nil {
						t.Fatal(err)
					}
					if len(payload.(core.RunResumedRecord).Normalizations) == 0 {
						t.Fatal("run.resumed did not carry normalization")
					}
				case core.RecordNodeStateChanged:
					payload, err := core.DecodeRecord(record)
					if err != nil {
						t.Fatal(err)
					}
					change := payload.(core.NodeStateChangedRecord)
					if change.NodeID == "intent-1" && change.From == core.NodeOpen && change.To == core.NodeRunning {
						nodeReopened = true
					}
				}
			}
			if !resumed {
				t.Fatal("resume did not append run.resumed")
			}
			if !nodeReopened {
				t.Fatal("resume did not reopen the graph intent node before re-running it")
			}
			board, err := store.Board(context.Background(), "run-1")
			if err != nil {
				t.Fatal(err)
			}
			if len(board.Attempts) != 2 {
				t.Fatalf("attempts = %+v, want the interrupted attempt plus the new one", board.Attempts)
			}
			if board.Attempts[0].Phase != core.IntentAttemptInterrupted {
				t.Fatalf("attempt 0 phase = %q, want interrupted", board.Attempts[0].Phase)
			}
			if board.Attempts[1].Phase != core.IntentAttemptConcluded {
				t.Fatalf("attempt 1 phase = %q, want concluded", board.Attempts[1].Phase)
			}
			if len(board.Intents) != 1 || board.Intents[0].State != core.IntentConcluded {
				t.Fatalf("intents = %+v", board.Intents)
			}
			if err := store.VerifyChain(context.Background(), "run-1"); err != nil {
				t.Fatal(err)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelResumeStagnatedFinalizesWithoutDispatch(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			spec := testSpec(&scriptedReason{}, &testVerifier{})
			manifest := spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC())
			seedRunningRun(t, store, manifest, func(state *core.State) { state.Stagnated = true })
			reasonSessions := 0
			spec.Reasoner.Runtime = &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				reasonSessions++
				return writeSession(req.WorkspaceDir, `{}`, nil)
			}}
			run, err := runner.Resume(context.Background(), "run-1", spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != core.OutcomeStagnated {
				t.Fatalf("outcome = %q, want stagnated", result.Outcome)
			}
			if reasonSessions != 0 {
				t.Fatalf("reasoner sessions = %d, want 0 for a persisted stagnation", reasonSessions)
			}
			state, err := store.State(context.Background(), "run-1")
			if err != nil {
				t.Fatal(err)
			}
			if state.Phase != core.PhaseTerminal || !state.Stagnated {
				t.Fatalf("state = %+v, want terminal stagnated", state)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestKernelResumeRejectsChangedAgentDescriptor(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*kernel.Spec)
	}{
		{name: "reasoner image", mutate: func(spec *kernel.Spec) { spec.Reasoner.Image = "other-image" }},
		{name: "executor command", mutate: func(spec *kernel.Spec) { spec.Executor.Command = []string{"other"} }},
		{name: "executor capabilities", mutate: func(spec *kernel.Spec) { spec.Executor.CapAdd = []string{"NET_ADMIN"} }},
		{name: "executor runtime config", mutate: func(spec *kernel.Spec) {
			spec.Executor.RuntimeConfig = []byte(`{"type":"pi","model":"other"}`)
		}},
	}
	for _, factory := range storeFactories() {
		for _, tc := range cases {
			t.Run(factory.name+"/"+tc.name, func(t *testing.T) {
				store := factory.open(t)
				runner := newRunner(t, store)
				spec := testSpec(&scriptedReason{}, &testVerifier{})
				seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
				changed := spec
				tc.mutate(&changed)
				if _, err := runner.Resume(context.Background(), "run-1", changed); err == nil || !strings.Contains(err.Error(), "binding changed") {
					t.Fatalf("resume err = %v, want a binding mismatch", err)
				}
				_ = runner.Close(context.Background())
			})
		}
	}
}

func TestKernelResumeRejectsChangedVerifierBinding(t *testing.T) {
	verifyErr := func(t *testing.T, spec *kernel.Spec) {
		t.Helper()
		if err := spec.Validate(); err != nil {
			t.Fatalf("test spec is invalid: %v", err)
		}
	}
	t.Run("digest mismatch", func(t *testing.T) {
		store := storeFactories()[0].open(t)
		runner := newRunner(t, store)
		spec := testSpec(&scriptedReason{}, &testVerifier{})
		verifyErr(t, &spec)
		seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
		changed := spec
		changed.VerifierDigest = "different-digest"
		if _, err := runner.Resume(context.Background(), "run-1", changed); err == nil || !strings.Contains(err.Error(), "digest") {
			t.Fatalf("resume err = %v, want a verifier digest mismatch", err)
		}
		_ = runner.Close(context.Background())
	})
	t.Run("missing verifier", func(t *testing.T) {
		store := storeFactories()[0].open(t)
		runner := newRunner(t, store)
		spec := testSpec(&scriptedReason{}, &testVerifier{})
		seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
		changed := spec
		changed.Verifier = nil
		changed.VerifierDigest = ""
		if _, err := runner.Resume(context.Background(), "run-1", changed); err == nil || !strings.Contains(err.Error(), "requires the same verifier") {
			t.Fatalf("resume err = %v, want a missing-verifier rejection", err)
		}
		_ = runner.Close(context.Background())
	})
	t.Run("verifier added to unbound manifest", func(t *testing.T) {
		store := storeFactories()[0].open(t)
		runner := newRunner(t, store)
		spec := testSpec(&scriptedReason{}, nil)
		seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
		changed := spec
		changed.Verifier = &testVerifier{}
		changed.VerifierDigest = "new-digest"
		if _, err := runner.Resume(context.Background(), "run-1", changed); err == nil || !strings.Contains(err.Error(), "cannot be added") {
			t.Fatalf("resume err = %v, want an unbound-verifier rejection", err)
		}
		_ = runner.Close(context.Background())
	})
}

func TestKernelSpecValidateVerifierDigestRules(t *testing.T) {
	withVerifier := testSpec(&scriptedReason{}, &testVerifier{})
	withVerifier.VerifierDigest = ""
	if err := withVerifier.Validate(); err == nil || !strings.Contains(err.Error(), "verifier config digest") {
		t.Fatalf("err = %v, want a missing verifier digest rejection", err)
	}
	withoutVerifier := testSpec(&scriptedReason{}, nil)
	withoutVerifier.VerifierDigest = "orphan-digest"
	if err := withoutVerifier.Validate(); err == nil || !strings.Contains(err.Error(), "requires a configured verifier") {
		t.Fatalf("err = %v, want an orphan verifier digest rejection", err)
	}
}

type failingStore struct {
	engine.V5Store
	mu     sync.Mutex
	count  int
	failAt int
	err    error
}

func (s *failingStore) Append(ctx context.Context, batch core.SealedBatch) (core.AppendResult, error) {
	s.mu.Lock()
	s.count++
	fail := s.count == s.failAt
	s.mu.Unlock()
	if fail {
		return core.AppendResult{}, s.err
	}
	return s.V5Store.Append(ctx, batch)
}

func TestKernelSessionPanicFailsClosed(t *testing.T) {
	runner := newRunner(t, storeFactories()[0].open(t))
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	panicRuntime := &fakeRuntime{new: func(engine.RuntimeRequest) engine.AgentSession {
		return &fakeSession{events: make(chan engine.AgentEvent, 4), prompt: func(context.Context, string, int) error {
			panic("executor exploded")
		}}
	}}
	spec.Executor.Runtime = panicRuntime
	result, err := runner.Run(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "panic: executor exploded") {
		t.Fatalf("err = %v, want executor panic", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %q, want failed", result.Outcome)
	}
	_ = runner.Close(context.Background())
}

func TestKernelRunDeadlineTimesOut(t *testing.T) {
	runner := newRunner(t, storeFactories()[0].open(t))
	spec := testSpec(&scriptedReason{delay: time.Second}, &testVerifier{})
	spec.Policy.Budget.WallTime = 100 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := runner.Run(ctx, spec)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want run deadline", err)
	}
	if result.Outcome != core.OutcomeTimedOut {
		t.Fatalf("outcome = %q, want timed_out", result.Outcome)
	}
	_ = runner.Close(context.Background())
}

func TestKernelAppendFailureFailsClosed(t *testing.T) {
	inner := storeFactories()[0].open(t)
	injected := errors.New("injected append failure")
	store := &failingStore{V5Store: inner, failAt: 3, err: injected}
	runner := newRunner(t, store)
	result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, &testVerifier{}))
	if err == nil || !strings.Contains(err.Error(), "injected append failure") {
		t.Fatalf("err = %v, want injected failure", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %q, want failed", result.Outcome)
	}
	state, stateErr := inner.State(context.Background(), result.RunID)
	if stateErr != nil || state.Phase != core.PhaseTerminal || state.Outcome != core.OutcomeFailed {
		t.Fatalf("state = %+v, err = %v", state, stateErr)
	}
	if err := inner.VerifyChain(context.Background(), result.RunID); err != nil {
		t.Fatal(err)
	}
	_ = runner.Close(context.Background())
}

func TestKernelResumeRejectsMismatchedBindings(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{goalFirst: true}, &testVerifier{})
	seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
	bad := spec
	bad.Reasoner.ID = "someone-else"
	if _, err := runner.Resume(context.Background(), "run-1", bad); err == nil || !strings.Contains(err.Error(), "reasoner") {
		t.Fatalf("err = %v, want binding mismatch", err)
	}
	_ = runner.Close(context.Background())
}

func TestKernelResumeUsesPersistedManifest(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	var gotTask string
	var gotTarget string
	verifier := &testVerifier{fn: func(_ context.Context, req core.VerifyRequest) (core.Verdict, error) {
		gotTask = req.Task.ID
		gotTarget = req.Target.TargetID
		return core.Verdict{Success: true}, nil
	}}
	spec := testSpec(&scriptedReason{goalFirst: true}, verifier)
	seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
	overridden := spec
	overridden.Task = core.Task{ID: "caller-task", Objective: "caller override"}
	overridden.Target = core.TargetSpec{ID: "caller-target", Isolation: core.IsolationCallerManaged}
	run, err := runner.Resume(context.Background(), "run-1", overridden)
	if err != nil {
		t.Fatal(err)
	}
	result, err := run.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if gotTask != "task-1" || gotTarget != "target-1" {
		t.Fatalf("verifier saw task %q target %q, want the persisted manifest", gotTask, gotTarget)
	}
	_ = runner.Close(context.Background())
}

func TestKernelConcurrentResumeIsExclusive(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{delay: 500 * time.Millisecond}, &testVerifier{})
	seedRunningRun(t, store, spec.Manifest("run-1", time.Unix(1_700_000_500, 0).UTC()))
	first, err := runner.Resume(context.Background(), "run-1", spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Resume(context.Background(), "run-1", spec); err == nil || !strings.Contains(err.Error(), "already active") {
		t.Fatalf("second resume err = %v, want already active", err)
	}
	_ = first.Cancel(context.Background())
	_, _ = first.Wait(context.Background())
	_ = runner.Close(context.Background())
}

func TestKernelRetryReopensIntent(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	spec.Policy.Exploration.MaxAttemptsPerIntent = 2
	var prompts atomic.Int32
	spec.Executor.Runtime = &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		session := &fakeSession{events: make(chan engine.AgentEvent, 8)}
		session.prompt = func(ctx context.Context, _ string, _ int) error {
			if prompts.Add(1) == 1 {
				return fmt.Errorf("%w: simulated lost session", engine.ErrAgentUnavailable)
			}
			if err := os.MkdirAll(req.WorkspaceDir, 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "evidence.txt"), []byte("no signal"), 0o600); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "report.json"), []byte(`{}`), 0o600); err != nil {
				return err
			}
			select {
			case session.events <- engine.AgentEvent{Kind: engine.AgentEventSettled}:
			case <-ctx.Done():
				return ctx.Err()
			}
			return nil
		}
		return session
	}}
	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Attempts) != 2 {
		t.Fatalf("attempts = %+v, want a failed attempt and a retried one", result.Attempts)
	}
	if result.Attempts[0].Phase != core.IntentAttemptFailed || result.Attempts[1].Phase != core.IntentAttemptConcluded {
		t.Fatalf("attempt phases = %q (%s), %q (%s)", result.Attempts[0].Phase, result.Attempts[0].Error, result.Attempts[1].Phase, result.Attempts[1].Error)
	}
	events, err := store.Events(context.Background(), result.RunID, 0)
	if err != nil {
		t.Fatal(err)
	}
	reopened := false
	for _, record := range events {
		if record.Type == core.RecordIntentReopened {
			reopened = true
		}
	}
	if !reopened {
		t.Fatal("retry did not append intent.reopened")
	}
	if err := store.VerifyChain(context.Background(), result.RunID); err != nil {
		t.Fatal(err)
	}
	_ = runner.Close(context.Background())
}

// TestKernelProjectsExplorationGraph proves the dual-graph write-back: origin
// and goal become graph nodes, each proposed Intent becomes an intent node with
// a derived_from edge to its source claim, and the concluded Claim becomes a
// fact/finding yielded by that Intent.
func TestKernelProjectsExplorationGraph(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, &testVerifier{}))
			if err != nil {
				t.Fatal(err)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			kinds := map[string]core.NodeKind{}
			for _, node := range board.Nodes {
				kinds[node.ID] = node.Kind
			}
			if kinds["origin"] != core.NodeFact {
				t.Fatalf("origin node kind = %q, want fact", kinds["origin"])
			}
			if kinds["goal"] != core.NodeGoal {
				t.Fatalf("goal node kind = %q, want goal", kinds["goal"])
			}
			intentNodes := 0
			for _, node := range board.Nodes {
				if node.Kind == core.NodeIntent {
					intentNodes++
				}
			}
			if intentNodes == 0 {
				t.Fatal("no intent nodes projected")
			}
			rels := map[core.EdgeRel]int{}
			for _, edge := range board.Edges {
				rels[edge.Rel]++
			}
			if rels[core.EdgeDerivedFrom] == 0 {
				t.Fatal("no derived_from edge projected")
			}
			if rels[core.EdgeYields] == 0 {
				t.Fatal("no yields edge projected")
			}
			if rels[core.EdgeSpawns] == 0 {
				t.Fatal("no spawns edge projected")
			}
			spawns := false
			for _, edge := range board.Edges {
				if edge.From == "origin" && edge.Rel == core.EdgeSpawns && edge.To == "goal" {
					spawns = true
				}
			}
			if !spawns {
				t.Fatal("origin --spawns--> goal edge missing")
			}
			if err := board.Validate(); err != nil {
				t.Fatalf("projected board invalid: %v", err)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestRunnerStartWithIDKeepsSelectedRunID(t *testing.T) {
	store := storeFactories()[1].open(t)
	runner := newRunner(t, store)
	run, err := runner.StartWithID(context.Background(), testSpec(&scriptedReason{}, &testVerifier{}), "control-run-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.ID != "control-run-1" {
		t.Fatalf("run id = %q", run.ID)
	}
	result, err := run.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.RunID != "control-run-1" || result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("result = %+v", result)
	}
}

func TestRunnerStartWithIDRejectsUnsafeIdentity(t *testing.T) {
	runner := &kernel.Runner{}
	for _, id := range []string{"", " run-1", "../run", "run/1", ".", ".."} {
		if _, err := runner.StartWithID(context.Background(), kernel.Spec{}, id); err == nil {
			t.Fatalf("unsafe id %q accepted", id)
		}
	}
}
