package kernel_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
)

// levelVerifier reports the configured level and echoes one per-claim entry for
// every evidence-backed claim it was shown, which is what a real verifier can do
// once the request carries the claim set.
func levelVerifier(level core.VerificationLevel) *testVerifier {
	return &testVerifier{fn: func(_ context.Context, req core.VerifyRequest) (core.Verdict, error) {
		claims := make([]core.ClaimVerdict, 0, len(req.Claims))
		for _, claim := range req.Claims {
			if len(claim.ObservationIDs) == 0 {
				continue
			}
			claims = append(claims, core.ClaimVerdict{ClaimID: claim.ID, Level: level, Note: "level test"})
		}
		return core.Verdict{Success: true, Level: level, Claims: claims, Score: 100, Message: "level test"}, nil
	}}
}

// TestVerificationLevelBelowMinimumFailsRun is MCL-06: a command that ran but
// was never independently observed is not a confirmed finding.
func TestVerificationLevelBelowMinimumFailsRun(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, levelVerifier(core.VerifyLevelExecuted))
	spec.Policy.Verification = &core.VerificationPolicy{MinLevelForSuccess: core.VerifyLevelObserved}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
	if result.Verdict == nil {
		t.Fatal("a rejected verdict was dropped instead of being kept for review")
	}
	if result.Verdict.Success {
		t.Fatal("a rejected verdict still claims success")
	}
	if result.Verdict.Level != core.VerifyLevelExecuted {
		t.Fatalf("verdict level = %s, want executed", result.Verdict.Level)
	}
	if !strings.Contains(result.Error, "below the required") {
		t.Fatalf("error = %q, want a level explanation", result.Error)
	}
}

// TestVerificationLevelAtMinimumSucceeds is MCL-07.
func TestVerificationLevelAtMinimumSucceeds(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, levelVerifier(core.VerifyLevelObserved))
	spec.Policy.Verification = &core.VerificationPolicy{MinLevelForSuccess: core.VerifyLevelObserved}

	result, err := runner.Run(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s (%s), want succeeded", result.Outcome, result.Error)
	}
	if result.Verdict == nil || !result.Verdict.Success || result.Verdict.Level != core.VerifyLevelObserved {
		t.Fatalf("verdict = %+v", result.Verdict)
	}
	if len(result.Verdict.Claims) != 1 {
		t.Fatalf("per-claim entries = %d, want 1", len(result.Verdict.Claims))
	}
	entry := result.Verdict.Claims[0]
	var matched *core.Claim
	for i := range result.Claims {
		if result.Claims[i].ID == entry.ClaimID {
			matched = &result.Claims[i]
			break
		}
	}
	if matched == nil {
		t.Fatalf("verdict cites unknown claim %q", entry.ClaimID)
	}
	// The confirmed finding must be traceable: claim -> observation -> artifact.
	if len(matched.ObservationIDs) == 0 || len(matched.ArtifactIDs) == 0 {
		t.Fatalf("confirmed claim is not traceable: %+v", matched)
	}
	if len(result.Observations) == 0 || len(result.Artifacts) == 0 {
		t.Fatal("confirmed run archived no evidence")
	}
}

// proofReason proves the goal from the first evidence-backed claim, which makes
// the exploration graph the success authority.
type proofReason struct {
	mu    sync.Mutex
	calls int
}

func (p *proofReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (p *proofReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
			From: []string{"origin"}, Description: "probe the target", Class: core.IntentClassInfo,
		}}}, nil
	}
	for _, claim := range req.Claims {
		if len(claim.ObservationIDs) > 0 {
			return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
				GoalID: "goal", EvidenceID: claim.ID, Reason: "evidence satisfies the goal",
			}}}, nil
		}
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
}

func graphLevelSpec(level core.VerificationLevel) kernel.Spec {
	spec := testSpec(&proofReason{}, nil)
	spec.Policy.Verification = &core.VerificationPolicy{MinLevelForSuccess: level}
	spec.Policy.Exploration.MaxReasonerWallTime = 2 * time.Second
	return spec
}

// TestGraphVerdictCarriesItsEvidenceLevel: the in-graph authority is a weaker
// check than a verifier replay, and it must say so instead of implying L3.
func TestGraphVerdictCarriesItsEvidenceLevel(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	result, err := runner.Run(context.Background(), graphLevelSpec(core.VerifyLevelObserved))
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s (%s), want succeeded", result.Outcome, result.Error)
	}
	if result.Verdict == nil || result.Verdict.Authority != core.VerdictAuthorityGraph {
		t.Fatalf("verdict = %+v", result.Verdict)
	}
	if result.Verdict.Level != core.VerifyLevelObserved {
		t.Fatalf("graph level = %s, want observed", result.Verdict.Level)
	}
	if len(result.Verdict.Claims) != 1 {
		t.Fatalf("graph per-claim entries = %d, want 1", len(result.Verdict.Claims))
	}
}

// TestGraphVerdictCannotClaimAReplayLevel: a policy that demands an independent
// replay cannot be satisfied by an in-graph proof.
func TestGraphVerdictCannotClaimAReplayLevel(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	result, err := runner.Run(context.Background(), graphLevelSpec(core.VerifyLevelReplayed))
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
	if result.Verdict == nil || result.Verdict.Success {
		t.Fatalf("verdict = %+v", result.Verdict)
	}
	if !strings.Contains(result.Error, "below the required") {
		t.Fatalf("error = %q", result.Error)
	}
}

var _ engine.Verifier = (*testVerifier)(nil)
