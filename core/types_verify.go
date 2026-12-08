package core

import (
	"fmt"
)

// VerificationLevel is how strongly the evidence behind a verdict was checked.
// It is written by the verifier only: a planner or executor that reports a
// level is ignored, because the level describes the check, not the claim.
type VerificationLevel int

const (
	// VerifyLevelNone is a model statement with no independent check.
	VerifyLevelNone VerificationLevel = 0
	// VerifyLevelExecuted means the command or tool actually ran and produced
	// output. It proves the action happened, not that the effect exists.
	VerifyLevelExecuted VerificationLevel = 1
	// VerifyLevelObserved means an independent observation confirmed the
	// effect (a response, a state change, an artifact).
	VerifyLevelObserved VerificationLevel = 2
	// VerifyLevelReplayed means the effect was reproduced by a replay that did
	// not reuse the original session.
	VerifyLevelReplayed VerificationLevel = 3
	// VerifyLevelDifferential means the effect was confirmed by comparing the
	// vulnerable and the fixed state.
	VerifyLevelDifferential VerificationLevel = 4
)

// Valid reports whether the level is a declared level.
func (l VerificationLevel) Valid() bool {
	return l >= VerifyLevelNone && l <= VerifyLevelDifferential
}

// String names the level so operator output reads as a check, not a number.
func (l VerificationLevel) String() string {
	switch l {
	case VerifyLevelNone:
		return "none"
	case VerifyLevelExecuted:
		return "executed"
	case VerifyLevelObserved:
		return "observed"
	case VerifyLevelReplayed:
		return "replayed"
	case VerifyLevelDifferential:
		return "differential"
	default:
		return fmt.Sprintf("unknown(%d)", int(l))
	}
}

// ClaimVerdict is the verifier's per-finding judgement. A finding without an
// entry here is reported as needs_review, never as confirmed.
type ClaimVerdict struct {
	ClaimID string            `json:"claim_id"`
	Level   VerificationLevel `json:"level"`
	Note    string            `json:"note,omitempty"`
}

// ValidateSuccessVerdictWithPolicy applies the configured minimum level on top
// of the existing success authority. A zero minimum keeps the historical
// behaviour, so a Run that never opted in is unaffected.
func ValidateSuccessVerdictWithPolicy(verdict *Verdict, min VerificationLevel) error {
	if err := ValidateSuccessVerdict(verdict); err != nil {
		return err
	}
	if !min.Valid() {
		return fmt.Errorf("minimum verification level %d is invalid", int(min))
	}
	if !verdict.Level.Valid() {
		return fmt.Errorf("verdict level %d is invalid", int(verdict.Level))
	}
	seen := make(map[string]struct{}, len(verdict.Claims))
	for i, claim := range verdict.Claims {
		if claim.ClaimID == "" {
			return fmt.Errorf("verdict claim %d has no claim id", i)
		}
		if _, exists := seen[claim.ClaimID]; exists {
			return fmt.Errorf("verdict claim %q is duplicated", claim.ClaimID)
		}
		seen[claim.ClaimID] = struct{}{}
		if !claim.Level.Valid() {
			return fmt.Errorf("verdict claim %q level %d is invalid", claim.ClaimID, int(claim.Level))
		}
		// A per-finding level cannot be stronger than the verdict that carries
		// it, nor weaker than the ceiling the operator asked for on success.
		if claim.Level > verdict.Level {
			return fmt.Errorf("verdict claim %q level %s exceeds the verdict level %s", claim.ClaimID, claim.Level, verdict.Level)
		}
	}
	if min > VerifyLevelNone && verdict.Level < min {
		return fmt.Errorf("verification level %s is below the required %s", verdict.Level, min)
	}
	return nil
}
