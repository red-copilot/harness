package kernel_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// batchRecordingStore captures each Append batch so a test can assert that a
// lifecycle record and its graph mirror were committed together.
type batchRecordingStore struct {
	engine.V5Store
	mu      sync.Mutex
	batches [][]core.Record
}

func (s *batchRecordingStore) Append(ctx context.Context, batch core.SealedBatch) (core.AppendResult, error) {
	records := append([]core.Record(nil), batch.Batch().Records...)
	s.mu.Lock()
	s.batches = append(s.batches, records)
	s.mu.Unlock()
	return s.V5Store.Append(ctx, batch)
}

func (s *batchRecordingStore) snapshot() [][]core.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]core.Record(nil), s.batches...)
}

func batchNodeTransition(t *testing.T, records []core.Record, nodeID string) (core.NodeState, bool) {
	t.Helper()
	for _, record := range records {
		if record.Type != core.RecordNodeStateChanged {
			continue
		}
		payload, err := core.DecodeRecord(record)
		if err != nil {
			t.Fatalf("decode node state change: %v", err)
		}
		change, ok := payload.(core.NodeStateChangedRecord)
		if ok && change.NodeID == nodeID {
			return change.To, true
		}
	}
	return "", false
}

func batchHasRecord(records []core.Record, typ core.RecordType) bool {
	for _, record := range records {
		if record.Type == typ {
			return true
		}
	}
	return false
}

func TestLifecycleTransitionsAreAtomic(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := &batchRecordingStore{V5Store: factory.open(t)}
			runner := newRunner(t, store)
			result, err := runner.Run(context.Background(), testSpec(&scriptedReason{}, &testVerifier{}))
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Intents) != 1 {
				t.Fatalf("intents = %d", len(result.Intents))
			}
			intentID := result.Intents[0].ID

			startSeen, doneSeen := false, false
			for _, batch := range store.snapshot() {
				switch {
				case batchHasRecord(batch, core.RecordAttemptStarted):
					to, ok := batchNodeTransition(t, batch, intentID)
					if !ok || to != core.NodeRunning {
						t.Fatalf("attempt.started batch lacks open->running node change: %+v", batch)
					}
					startSeen = true
				case batchHasRecord(batch, core.RecordIntentConcluded):
					to, ok := batchNodeTransition(t, batch, intentID)
					if !ok || to != core.NodeDone {
						t.Fatalf("intent.concluded batch lacks running->done node change: %+v", batch)
					}
					doneSeen = true
				}
			}
			if !startSeen || !doneSeen {
				t.Fatalf("lifecycle batches not observed (start=%v done=%v)", startSeen, doneSeen)
			}
			_ = runner.Close(context.Background())
		})
	}
}

func TestFailedAttemptTransitionIsAtomic(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := &batchRecordingStore{V5Store: factory.open(t)}
			runner := newRunner(t, store)
			spec := testSpec(&scriptedReason{}, nil)
			spec.Executor.Runtime = &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return &fakeSession{events: make(chan engine.AgentEvent, 4), prompt: func(context.Context, string, int) error {
					return errors.New("executor exploded before reporting")
				}}
			}}
			result, err := runner.Run(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Intents) != 1 {
				t.Fatalf("intents = %d", len(result.Intents))
			}
			failedSeen := false
			for _, batch := range store.snapshot() {
				if !batchHasRecord(batch, core.RecordAttemptFailed) {
					continue
				}
				to, ok := batchNodeTransition(t, batch, result.Intents[0].ID)
				if !ok || to != core.NodeAbandoned {
					t.Fatalf("attempt.failed batch lacks running->abandoned node change: %+v", batch)
				}
				failedSeen = true
			}
			if !failedSeen {
				t.Fatal("no attempt.failed batch observed")
			}
			if err := runner.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// proveOnce proposes two Intents, then proves the goal as soon as any evidence
// lands. The second intent is still in flight, which is the race the late-fail
// path must close.
type proveOnce struct {
	mu     sync.Mutex
	calls  int
	proven bool
}

func (p *proveOnce) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (p *proveOnce) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.calls == 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{
			{From: []string{"origin"}, Description: "probe a"},
			{From: []string{"origin"}, Description: "probe b"},
		}}, nil
	}
	if p.proven {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	evidence := observedClaimID(req.Claims)
	if evidence == "" {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	p.proven = true
	return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
		GoalID: "goal", EvidenceID: evidence, Reason: "the first probe observed it",
	}}}, nil
}

func TestLateAttemptFailureAfterGoalProofAbandonsIntent(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := &batchRecordingStore{V5Store: factory.open(t)}
			runner := newRunner(t, store)
			spec := testSpec(&proveOnce{}, nil)
			spec.Policy.Exploration.MaxConcurrentAttempts = 2
			// Keep settle grace long enough that only the attempt's own failure
			// (not cancelActive) can end the wait.
			spec.Policy.Exploration.SettleGrace = 5 * time.Minute
			spec.Policy.Exploration.PlannerHeartbeat = 20 * time.Millisecond
			spec.Executor.Runtime = &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				if req.Role != core.AgentRoleExecutor || req.SessionID != "executor-2" {
					return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
				}
				return &fakeSession{events: make(chan engine.AgentEvent, 4), prompt: func(ctx context.Context, _ string, _ int) error {
					select {
					case <-time.After(150 * time.Millisecond):
						return errors.New("late executor failure")
					case <-ctx.Done():
						return ctx.Err()
					}
				}}
			}}

			result, err := runner.Run(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("outcome = %q, want succeeded: %s", result.Outcome, result.Error)
			}
			var late core.Intent
			for _, intent := range result.Intents {
				if intent.State == core.IntentAbandoned {
					late = intent
				}
			}
			if late.ID == "" {
				t.Fatalf("late failed intent was not abandoned: %+v", result.Intents)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var node core.Node
			for _, candidate := range board.Nodes {
				if candidate.ID == late.ID {
					node = candidate
				}
			}
			if node.State != core.NodeAbandoned {
				t.Fatalf("late intent node = %+v, want abandoned", node)
			}
			var attempt core.IntentAttempt
			for _, candidate := range result.Attempts {
				if candidate.IntentID == late.ID {
					attempt = candidate
				}
			}
			if attempt.Phase != core.IntentAttemptCancelled {
				t.Fatalf("late attempt = %+v, want cancelled", attempt)
			}
			_ = runner.Close(context.Background())
		})
	}
}
