package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// busySession emits more tool calls than the attempt budget allows, then
// settles, which is what an executor that ignores its budget looks like.
func busySession() *fakeSession {
	session := &fakeSession{events: make(chan engine.AgentEvent, 8)}
	session.prompt = func(ctx context.Context, _ string, _ int) error {
		for i := 0; i < 2; i++ {
			select {
			case session.events <- engine.AgentEvent{Kind: engine.AgentEventToolStart}:
			case <-ctx.Done():
				return ctx.Err()
			}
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

// TestAttemptOverToolBudgetFailsButTheRunContinues is MCL-08: hitting an attempt
// budget is a local failure, not a reason to destroy the Run and the evidence it
// already holds.
func TestAttemptOverToolBudgetFailsButTheRunContinues(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	spec.Executor = engine.AgentSpec{ID: "executor", Runtime: &fakeRuntime{new: func(engine.RuntimeRequest) engine.AgentSession {
		return busySession()
	}}}
	spec.Policy.Exploration.MaxToolCallsPerAttempt = 1

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("a budget breach must not abort the Run: %v", err)
	}
	failures := eventsOf(t, store, result.RunID, core.RecordAttemptFailed)
	if len(failures) != 1 {
		t.Fatalf("attempt.failed = %d, want 1", len(failures))
	}
	payload, err := core.DecodeRecord(failures[0])
	if err != nil {
		t.Fatal(err)
	}
	if message := payload.(core.AttemptFailedRecord).Error; !strings.Contains(message, "tool call limit exceeded") {
		t.Fatalf("attempt error = %q, want the tool-call limit", message)
	}
	// The frontier shrank and the planner was woken again, so the Run reached a
	// terminal decision instead of stopping on the first failed attempt.
	if result.Phase != core.PhaseTerminal {
		t.Fatalf("phase = %s, want terminal", result.Phase)
	}
	if result.Outcome == core.OutcomeFailed && strings.Contains(result.Error, "tool call") {
		t.Fatalf("the attempt budget became the Run's verdict: %s", result.Error)
	}
}
