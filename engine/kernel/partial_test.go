package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
)

// TestPartialCreditKeepsWorkingUntilRoundsRunOut covers a multi-flag arena: the
// verifier accepts one artefact and reports 1/2, so the Run must go back to
// work instead of declaring victory on half the objective.
func TestPartialCreditKeepsWorkingUntilRoundsRunOut(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	incomplete := false
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{
			Success: true, Complete: &incomplete, Progress: "1/2",
			Level: core.VerifyLevelObserved,
		}, nil
	}}
	spec := testSpec(&proofReason{}, verifier)
	spec.Task.AcceptPattern = `flag\{[ -~]{1,200}\}`

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome == core.OutcomeSucceeded {
		t.Fatal("a half-finished objective was reported as success")
	}
	if !strings.Contains(result.Error, "partial 1/2") {
		t.Fatalf("error = %q, want it to name the partial credit", result.Error)
	}
	if records := eventsOf(t, store, result.RunID, core.RecordObjectivePartial); len(records) == 0 {
		t.Fatal("objective.partial was not recorded")
	}
	if verifier.calls > 3 {
		t.Fatalf("verifier calls = %d, want the round cap to bound them", verifier.calls)
	}
}

// TestCompleteVerdictEndsImmediately keeps the single-flag case cheap: a
// verifier that reports completion must not send the Run back to work.
func TestCompleteVerdictEndsImmediately(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	complete := true
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{Success: true, Complete: &complete, Progress: "1/1", Level: core.VerifyLevelObserved}, nil
	}}
	spec := testSpec(&proofReason{}, verifier)
	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s (%s)", result.Outcome, result.Error)
	}
	if records := eventsOf(t, store, result.RunID, core.RecordObjectivePartial); len(records) != 0 {
		t.Fatal("a complete verdict produced a partial round")
	}
}
