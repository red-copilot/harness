package kernel_test

// Regression tests for the two judgement gates that were previously untested:
// `stagnation_rounds` (a knob that existed but was never enforced) and the
// free-slot count used to validate planner proposals.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
)

// emptyThenWork returns nothing for the first `empties` rounds, then proposes a
// real Intent. It is how a smaller model behaves: one or two empty rounds before
// it produces a plan.
type emptyThenWork struct {
	mu      sync.Mutex
	calls   int
	empties int
}

func (e *emptyThenWork) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (e *emptyThenWork) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if e.calls <= e.empties {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	if e.calls == e.empties+1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
			From: []string{"origin"}, Description: "the plan that arrives after the empty rounds",
		}}}, nil
	}
	from := observedClaimID(req.Claims)
	if from == "" {
		from = "origin"
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, GoalCandidate: &core.GoalCandidate{
		From: []string{from}, Description: "done enough",
	}}, nil
}

// TestStagnationRoundsToleratesEarlyEmptyRounds pins the retry budget: with
// stagnation_rounds at its default 3, two empty planner rounds must not end the
// Run; the third-round plan has to be allowed to run.
func TestStagnationRoundsToleratesEarlyEmptyRounds(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &emptyThenWork{empties: 2}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.StagnationRounds = 3
			spec.Policy.Exploration.PlannerHeartbeat = 50 * time.Millisecond
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan core.RunResult, 1)
			go func() {
				result, _ := run.Wait(context.Background())
				done <- result
			}()
			var result core.RunResult
			select {
			case result = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("Run never terminated")
			}
			if result.Outcome == core.OutcomeStagnated {
				t.Fatalf("two empty rounds stagnated a Run with a 3-round budget: %s", result.Error)
			}
			reason.mu.Lock()
			calls := reason.calls
			reason.mu.Unlock()
			if calls < 3 {
				t.Fatalf("planner rounds = %d, want at least 3 (it must be retried)", calls)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestStagnationRoundsEventuallyStops pins the other side of the budget: a
// planner that never produces anything does eventually end the Run, so the knob
// bounds a genuinely stuck board instead of looping forever.
func TestStagnationRoundsEventuallyStops(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, nil)
			}}
			reason := &emptyThenWork{empties: 1_000_000}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.StagnationRounds = 2
			spec.Policy.Exploration.PlannerHeartbeat = 40 * time.Millisecond
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan core.RunResult, 1)
			go func() {
				result, _ := run.Wait(context.Background())
				done <- result
			}()
			var result core.RunResult
			select {
			case result = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("a permanently empty planner never ended the Run: stagnation_rounds did not bound it")
			}
			if result.Outcome != core.OutcomeStagnated {
				t.Fatalf("outcome = %s, want stagnated", result.Outcome)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestProposalsValidatedAgainstShownSlots pins the mid-turn race: a planner
// that proposes for the slots it was shown must not be rejected because an
// attempt finished while it was thinking.
func TestProposalsValidatedAgainstShownSlots(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 8,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			// Attempts settle almost immediately, so the free-slot count changes
			// while the planner is thinking.
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				session := writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
				session.prompt = func(ctx context.Context, _ string, _ int) error {
					select {
					case <-time.After(5 * time.Millisecond):
					case <-ctx.Done():
						return ctx.Err()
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
			reason := &alwaysMoreIntents{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 3)
			spec.Policy.Exploration.MaxTotalIntents = 40
			spec.Policy.Exploration.StagnationRounds = 10
			spec.Policy.Exploration.PlannerHeartbeat = 40 * time.Millisecond
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan core.RunResult, 1)
			go func() {
				result, _ := run.Wait(context.Background())
				done <- result
			}()
			select {
			case <-done:
			case <-time.After(90 * time.Second):
				// This Run deliberately dispatches many short attempts to race
				// the planner against slot churn. Under `-race` with the rest of
				// the suite running it takes ~43s, so the bound has to clear that
				// comfortably; it exists to fail a deadlock, not to time a run.
				t.Fatal("Run never terminated")
			}
			events, err := store.Events(context.Background(), "run-1", 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range events {
				if event.Type != core.RecordReasonRejected {
					continue
				}
				if containsText(event.Payload, "free slots") {
					t.Fatalf("a proposal was rejected for a slot race the planner could not see: %s", event.Payload)
				}
			}
			_ = runner.Close(context.Background())
		})
	}
}

func containsText(raw []byte, needle string) bool {
	text := string(raw)
	for i := 0; i+len(needle) <= len(text); i++ {
		if text[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
