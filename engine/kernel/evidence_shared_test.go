package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
)

// sharedEvidenceExplore concludes one finding whose two observations both cite
// the same file. Agents do this constantly (one screenshot, two observations),
// and sealing it twice used to make the projection refuse the whole attempt.
type sharedEvidenceExplore struct{}

func (sharedEvidenceExplore) ExecutePrompt(core.ExploreRequest) (string, error) {
	return "explore", nil
}
func (sharedEvidenceExplore) ConcludePrompt(core.ExploreRequest) (string, error) {
	return "conclude", nil
}

func (sharedEvidenceExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{
			Kind: core.ClaimFinding, Description: "the same response proves two things",
			ObservationRefs: []string{"obs-1", "obs-2"},
		},
		Observations: []core.ObservationProposal{
			{
				LocalID: "obs-1", Kind: "http_probe", Summary: "status", Target: "target-1",
				EvidenceFiles: []string{"evidence.txt"},
				Facts: []core.FactProposal{{
					Kind: "endpoint", Subject: "10.0.0.1:80", Predicate: "status", Value: "200",
					Taint: core.TaintClean, EvidenceFiles: []string{"evidence.txt"},
				}},
			},
			{
				LocalID: "obs-2", Kind: "http_probe", Summary: "body", Target: "target-1",
				EvidenceFiles: []string{"evidence.txt"},
				Facts: []core.FactProposal{{
					Kind: "endpoint", Subject: "10.0.0.1:80", Predicate: "body", Value: "no signal",
					Taint: core.TaintUntrusted, EvidenceFiles: []string{"evidence.txt"},
				}},
			},
		},
	}, nil
}

// TestSharedEvidenceIsArchivedOnce keeps one file as one artifact per attempt
// while both observations still cite it.
func TestSharedEvidenceIsArchivedOnce(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	result, err := runner.Run(context.Background(), factSpec(sharedEvidenceExplore{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Error, "duplicate artifact") {
		t.Fatalf("a shared evidence file still broke the projection: %s", result.Error)
	}
	if stored := eventsOf(t, store, result.RunID, core.RecordArtifactStored); len(stored) != 1 {
		t.Fatalf("artifact.stored = %d, want 1 (one file, one artifact)", len(stored))
	}
	if observations := eventsOf(t, store, result.RunID, core.RecordObservationCreated); len(observations) != 2 {
		t.Fatalf("observation.created = %d, want 2", len(observations))
	}
	if len(result.Observations) != 2 {
		t.Fatalf("observations = %d", len(result.Observations))
	}
	first, second := result.Observations[0], result.Observations[1]
	if len(first.Evidence) != 1 || len(second.Evidence) != 1 {
		t.Fatalf("evidence = %d/%d, want 1/1", len(first.Evidence), len(second.Evidence))
	}
	if first.Evidence[0].ID != second.Evidence[0].ID {
		t.Fatalf("the two observations resolved different artifacts: %q vs %q",
			first.Evidence[0].ID, second.Evidence[0].ID)
	}
}
