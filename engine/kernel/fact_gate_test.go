package kernel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine/kernel"
)

// factExplore concludes one finding with a single proposed fact, so a test can
// vary exactly the fact and nothing else.
type factExplore struct{ fact core.FactProposal }

func (factExplore) ExecutePrompt(core.ExploreRequest) (string, error)  { return "explore", nil }
func (factExplore) ConcludePrompt(core.ExploreRequest) (string, error) { return "conclude", nil }

func (f factExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{
			Kind: core.ClaimFinding, Description: "login has no rate limiting",
			ObservationRefs: []string{"obs-1"},
		},
		Observations: []core.ObservationProposal{{
			LocalID: "obs-1", Kind: "http_probe", Summary: "five rapid POSTs returned 200",
			Target: "target-1", EvidenceFiles: []string{"evidence.txt"},
			Facts: []core.FactProposal{f.fact},
		}},
	}, nil
}

func factSpec(explore core.ExploreStrategy) kernel.Spec {
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	spec.ExploreStrategy = explore
	return spec
}

// TestFactWithoutProvenanceIsDroppedNotFatal is MCL-04, revised after a real
// run: a fact the kernel cannot trace to archived evidence is dropped and
// recorded, but the observation and its claim survive. Failing the whole
// attempt threw away a solved challenge because one metadata field was wrong.
func TestFactWithoutProvenanceIsDroppedNotFatal(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := factSpec(factExplore{fact: core.FactProposal{
		Kind: "endpoint", Subject: "http://127.0.0.1:8080/login", Predicate: "method", Value: "POST",
		EvidenceFiles: []string{"not-archived.txt"},
	}})
	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if failures := eventsOf(t, store, result.RunID, core.RecordAttemptFailed); len(failures) != 0 {
		t.Fatalf("attempt.failed = %d, want 0: one bad fact must not discard the work", len(failures))
	}
	rejections := eventsOf(t, store, result.RunID, core.RecordFactRejected)
	if len(rejections) != 1 {
		t.Fatalf("fact.rejected = %d, want 1", len(rejections))
	}
	payload, err := core.DecodeRecord(rejections[0])
	if err != nil {
		t.Fatal(err)
	}
	rejected, ok := payload.(core.FactRejectedRecord)
	if !ok {
		t.Fatalf("payload = %T", payload)
	}
	if !strings.Contains(rejected.Reason, "not-archived.txt") {
		t.Fatalf("rejection reason = %q, want it to name the offending file", rejected.Reason)
	}
	// The observation and its artifact are still archived: the work happened.
	if observations := eventsOf(t, store, result.RunID, core.RecordObservationCreated); len(observations) != 1 {
		t.Fatalf("observation.created = %d, want 1", len(observations))
	}
	// The board must not carry the unsourced fact.
	if len(result.Observations) != 1 || len(result.Observations[0].Facts) != 0 {
		t.Fatalf("observations = %+v, want one observation with no facts", result.Observations)
	}
}

// TestFactWithProvenanceIsArchived is the positive control: the same fact with
// real evidence lands on the board, bound to the observation and its artifact.
func TestFactWithProvenanceIsArchived(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := factSpec(factExplore{fact: core.FactProposal{
		Kind: "endpoint", Subject: "http://127.0.0.1:8080/login", Predicate: "method", Value: "POST",
		EvidenceFiles: []string{"evidence.txt"},
	}})
	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if observations := eventsOf(t, store, result.RunID, core.RecordObservationCreated); len(observations) != 1 {
		t.Fatalf("observation.created = %d, want 1", len(observations))
	}
	if len(result.Observations) != 1 || len(result.Observations[0].Facts) != 1 {
		t.Fatalf("projected observations = %+v", result.Observations)
	}
	fact := result.Observations[0].Facts[0]
	if fact.ObservationID != result.Observations[0].ID {
		t.Fatalf("fact observation = %q, want %q", fact.ObservationID, result.Observations[0].ID)
	}
	if len(fact.ArtifactIDs) == 0 || fact.ArtifactIDs[0] != result.Observations[0].Evidence[0].ID {
		t.Fatalf("fact artifacts = %v, want %s", fact.ArtifactIDs, result.Observations[0].Evidence[0].ID)
	}
	// A fact that does not declare clean taint is untrusted by default.
	if fact.Taint != core.TaintUntrusted {
		t.Fatalf("fact taint = %q, want untrusted", fact.Taint)
	}
}
