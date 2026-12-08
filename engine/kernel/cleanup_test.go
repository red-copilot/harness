package kernel_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// TestCleanupFailureDoesNotMaskTheVerdict is the rule the bench broke: a
// session that refuses to close is teardown noise. It must be recorded, and it
// must never overwrite the reason the Run actually ended.
func TestCleanupFailureDoesNotMaskTheVerdict(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{Success: true, Level: core.VerifyLevelObserved}, nil
	}}
	spec := graphLevelSpec(core.VerifyLevelNone)
	spec.Verifier = verifier
	spec.VerifierDigest = "test-verifier-digest"
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		session := writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
		session.closeErr = errors.New("close refused")
		session.abortErr = errors.New("abort refused")
		return session
	}}
	spec.Executor = engine.AgentSpec{ID: "executor", Runtime: executorRuntime}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s (%s), want succeeded: teardown noise flipped the verdict",
			result.Outcome, result.Error)
	}
	for _, text := range []string{"abort refused", "close refused"} {
		if strings.Contains(result.Error, text) {
			t.Fatalf("result error contains teardown noise %q: %s", text, result.Error)
		}
	}

	events := eventsOf(t, store, result.RunID, core.RecordCleanupFailed)
	if len(events) != 1 {
		t.Fatalf("run.cleanup_failed = %d, want 1", len(events))
	}
	payload, err := core.DecodeRecord(events[0])
	if err != nil {
		t.Fatal(err)
	}
	record, ok := payload.(core.CleanupFailedRecord)
	if !ok {
		t.Fatalf("payload = %T", payload)
	}
	if !strings.Contains(record.Error, "refused") {
		t.Fatalf("cleanup record = %q", record.Error)
	}
}

// TestCleanupFailureIsTheFallbackReason keeps the other half honest: when there
// is nothing else to say, the teardown failure is still better than silence.
func TestCleanupFailureIsTheFallbackReason(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, nil)
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		session := writeSession(req.WorkspaceDir, `{}`, nil)
		session.closeErr = errors.New("close refused")
		return session
	}}
	spec.Executor = engine.AgentSpec{ID: "executor", Runtime: executorRuntime}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome == core.OutcomeSucceeded {
		t.Fatal("a run with no verdict reported success")
	}
	if records := eventsOf(t, store, result.RunID, core.RecordCleanupFailed); len(records) == 0 {
		t.Fatal("cleanup failure was not recorded")
	}
}
