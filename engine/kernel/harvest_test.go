package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// TestObjectiveArtefactIsHarvested is the case that cost the bench 16 of 32
// solves: the agent wrote the flag to its workspace but never archived it, so
// the verifier saw nothing. Harvest turns the file into evidence.
func TestObjectiveArtefactIsHarvested(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{Success: true, Level: core.VerifyLevelObserved}, nil
	}})
	spec.Task.AcceptPattern = `flag\{[ -~]{1,200}\}`
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{
			"evidence.txt": "no signal",
			"flag.txt":     "flag{harvested-by-kernel}\n",
		})
	}}
	spec.Executor = engine.AgentSpec{ID: "executor", Runtime: executorRuntime}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s (%s), want succeeded via harvest", result.Outcome, result.Error)
	}
	found := false
	for _, record := range eventsOf(t, store, result.RunID, core.RecordClaimCreated) {
		payload, err := core.DecodeRecord(record)
		if err != nil {
			t.Fatal(err)
		}
		claim := payload.(core.ClaimCreatedRecord).Claim
		if claim.Kind == core.ClaimFinding && strings.Contains(claim.Description, "harvested from") {
			found = true
			if len(claim.ArtifactIDs) == 0 {
				t.Fatal("harvest claim has no artefact: the evidence chain would be broken")
			}
		}
	}
	if !found {
		for _, record := range eventsOf(t, store, result.RunID, core.RecordCleanupFailed) {
			payload, _ := core.DecodeRecord(record)
			t.Logf("cleanup: %+v", payload)
		}
		t.Fatal("no harvest finding was recorded")
	}
	if stored := eventsOf(t, store, result.RunID, core.RecordArtifactStored); len(stored) < 2 {
		t.Fatalf("artifact.stored = %d, want the harvested file archived too", len(stored))
	}
}

// TestNoPatternMeansNoHarvest keeps the fail-closed rule: without a declared
// pattern the kernel does not go looking for anything.
func TestNoPatternMeansNoHarvest(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, nil)
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{
			"evidence.txt": "no signal",
			"flag.txt":     "flag{should-not-be-harvested}\n",
		})
	}}
	spec.Executor = engine.AgentSpec{ID: "executor", Runtime: executorRuntime}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		// Without a verifier and without a proof the Run is refused outright;
		// either way the harvest must not have happened.
		return
	}
	for _, record := range eventsOf(t, store, result.RunID, core.RecordClaimCreated) {
		payload, err := core.DecodeRecord(record)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(payload.(core.ClaimCreatedRecord).Claim.Description, "harvested from") {
			t.Fatal("harvested without a declared pattern")
		}
	}
}
