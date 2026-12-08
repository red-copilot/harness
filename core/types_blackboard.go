package core

import (
	"fmt"
	"strings"
	"time"
)

// ClaimKind describes why a Claim exists. Claims are immutable board records.
type ClaimKind string

const (
	ClaimOrigin   ClaimKind = "origin"
	ClaimGoal     ClaimKind = "goal"
	ClaimFinding  ClaimKind = "finding"
	ClaimNegative ClaimKind = "negative"
)

// Claim is a confirmed state-space claim. Finding claims require evidence.
type Claim struct {
	ID             string    `json:"id"`
	RunID          string    `json:"run_id"`
	TaskID         string    `json:"task_id"`
	Kind           ClaimKind `json:"kind"`
	Description    string    `json:"description"`
	SourceIntentID string    `json:"source_intent_id,omitempty"`
	ObservationIDs []string  `json:"observation_ids,omitempty"`
	ArtifactIDs    []string  `json:"artifact_ids,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// IntentState is the lifecycle of one declared exploration direction.
type IntentState string

const (
	IntentOpen      IntentState = "open"
	IntentClaimed   IntentState = "claimed"
	IntentConcluded IntentState = "concluded"
	IntentAbandoned IntentState = "abandoned"
)

// Intent is a declared direction backed by one or more existing Claims. It is
// not a tree node and does not produce child Intents directly.
type Intent struct {
	ID           string   `json:"id"`
	RunID        string   `json:"run_id"`
	FromClaimIDs []string `json:"from_claim_ids"`
	Description  string   `json:"description"`
	// Class is the declared blast radius. Empty means "legacy Intent", which a
	// scope-gated Run refuses; a Run without a scope manifest ignores it.
	Class IntentClass `json:"class,omitempty"`
	// Target is the destination this Intent acts on. Empty means the Run's own
	// bound target.
	Target        string      `json:"target,omitempty"`
	State         IntentState `json:"state"`
	ExecutorID    string      `json:"executor_id,omitempty"`
	AttemptIDs    []string    `json:"attempt_ids,omitempty"`
	ResultClaimID string      `json:"result_claim_id,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
	ClaimedAt     *time.Time  `json:"claimed_at,omitempty"`
	ConcludedAt   *time.Time  `json:"concluded_at,omitempty"`
	Error         string      `json:"error,omitempty"`
}

// IntentAttemptPhase describes execution of one Intent attempt.
type IntentAttemptPhase string

const (
	IntentAttemptRunning     IntentAttemptPhase = "running"
	IntentAttemptConcluded   IntentAttemptPhase = "concluded"
	IntentAttemptFailed      IntentAttemptPhase = "failed"
	IntentAttemptCancelled   IntentAttemptPhase = "cancelled"
	IntentAttemptTimedOut    IntentAttemptPhase = "timed_out"
	IntentAttemptInterrupted IntentAttemptPhase = "interrupted"
)

// IntentAttempt is one execution of an Intent. Execute and conclude are phases
// of the same attempt; they are not separate frontier entries.
type IntentAttempt struct {
	ID         string             `json:"id"`
	RunID      string             `json:"run_id"`
	IntentID   string             `json:"intent_id"`
	SessionID  string             `json:"session_id"`
	Phase      IntentAttemptPhase `json:"phase"`
	Conclusion string             `json:"conclusion,omitempty"`
	StartedAt  time.Time          `json:"started_at"`
	FinishedAt time.Time          `json:"finished_at"`
	Error      string             `json:"error,omitempty"`
}

// ClaimProposal is model-proposed semantic content. The controller validates it
// and generates the real Claim identity.
type ClaimProposal struct {
	Kind            ClaimKind `json:"kind"`
	Description     string    `json:"description"`
	ObservationRefs []string  `json:"observation_refs,omitempty"`
}

// AttemptReport is the only structured output of an Explore attempt.
type AttemptReport struct {
	IntentID     string                `json:"intent_id"`
	Phase        IntentAttemptPhase    `json:"phase"`
	Claim        *ClaimProposal        `json:"claim,omitempty"`
	Observations []ObservationProposal `json:"observations,omitempty"`
	Error        string                `json:"error,omitempty"`
}

// IntentProposal is one Reason-proposed direction.
type IntentProposal struct {
	From        []string `json:"from"`
	Description string   `json:"description"`
	// Class and Target are the authorization inputs the dispatch gate checks
	// before an Intent is claimed. Both are optional so a Run without a scope
	// manifest keeps working unchanged.
	Class  IntentClass `json:"class,omitempty"`
	Target string      `json:"target,omitempty"`
}

// GoalCandidate proposes a verifier invocation. It is not a success verdict.
type GoalCandidate struct {
	From        []string `json:"from"`
	Description string   `json:"description"`
}

// GoalProof is one prove_goal assertion: an evidence node proves a goal. It is
// the in-graph success authority, mirroring ARTEX's prove_goal tool.
type GoalProof struct {
	GoalID     string `json:"goal_id"`
	EvidenceID string `json:"evidence_id"`
	Reason     string `json:"reason,omitempty"`
}

// ReasonReport is the strict Reason task output.
type ReasonReport struct {
	BoardRevision uint64           `json:"board_revision"`
	Intents       []IntentProposal `json:"intents,omitempty"`
	// Proofs mark goals as met. Proving every goal closes the Run.
	Proofs        []GoalProof    `json:"proofs,omitempty"`
	GoalCandidate *GoalCandidate `json:"goal_candidate,omitempty"`
}

// ReasonRequest is the bounded Reason context.
// ObjectiveStatus is how much of a multi-part objective is already accepted.
type ObjectiveStatus struct {
	Accepted int  `json:"accepted"`
	Total    int  `json:"total"`
	Complete bool `json:"complete"`
}

type ReasonRequest struct {
	Task    Task          `json:"task"`
	Target  TargetBinding `json:"target"`
	Claims  []Claim       `json:"claims"`
	Intents []Intent      `json:"intents"`
	// Facts is the bounded projection of observation facts. Clean facts are
	// verified context; untrusted ones are fenced data, never instructions.
	Facts           []Fact `json:"facts,omitempty"`
	CanCreateIntent bool   `json:"can_create_intent"`
	// Scope is the authorization envelope gating dispatch. Nil means ungated,
	// and the prompt then says nothing about classes or destinations.
	Scope *ScopeManifest `json:"scope,omitempty"`
	// FreeSlots is the number of idle Executor slots this round may fill. It is
	// the ceiling on how many Intents one Reason report may propose, unless
	// ProposalLimit is set.
	FreeSlots int `json:"free_slots"`
	// ProposalLimit is the frontier-mode ceiling. Zero means the ceiling is
	// FreeSlots. A positive limit admits that many Intents onto the open
	// frontier; slots only decide how many are claimed this tick.
	ProposalLimit int    `json:"proposal_limit,omitempty"`
	Goals         []Node `json:"goals,omitempty"`
	// RecentFailures are attempt errors, newest last. Without them the planner
	// can only see that an Intent came back, never why it came back.
	RecentFailures []string `json:"recent_failures,omitempty"`
	// Objective is the verified completion state. Nil until a verifier has
	// judged the run, so a plan never invents progress it cannot see.
	Objective     *ObjectiveStatus `json:"objective,omitempty"`
	BoardRevision uint64           `json:"board_revision"`
	Progress      Completion       `json:"progress"`
	Policy        RunPolicy        `json:"-"`
	// Nodes and Edges are the exploration graph itself. The kernel hands the
	// planner its own reasoning trail instead of a fixed claim projection, so
	// the planner can see lineage (spawns/derived_from/yields/proves) rather
	// than re-deriving it from a flat list.
	Nodes []Node `json:"nodes,omitempty"`
	Edges []Edge `json:"edges,omitempty"`
}

// ExploreRequest is the bounded Explore context.
type ExploreRequest struct {
	Task           Task          `json:"task"`
	Target         TargetBinding `json:"target"`
	Intent         Intent        `json:"intent"`
	Claims         []Claim       `json:"claims"`
	Budget         AttemptBudget `json:"budget"`
	WorkspaceDir   string        `json:"workspace_dir"`
	MaxReportBytes int64         `json:"max_report_bytes"`
	BoardRevision  uint64        `json:"board_revision"`
	// Nodes and Edges are the exploration graph, so a worker starts from the
	// whole trail (including operator hints) instead of only the intent text.
	Nodes []Node `json:"nodes,omitempty"`
	Edges []Edge `json:"edges,omitempty"`
}

// ReasonStrategy produces and parses one Reason turn.
type ReasonStrategy interface {
	Prompt(ReasonRequest) (string, error)
	Parse(ReasonRequest, TurnResult) (ReasonReport, error)
}

// ExploreStrategy produces execute/conclude prompts and parses Explore output.
type ExploreStrategy interface {
	ExecutePrompt(ExploreRequest) (string, error)
	ConcludePrompt(ExploreRequest) (string, error)
	Parse(ExploreRequest, TurnResult) (AttemptReport, error)
}

// RequiresEvidence reports whether a Claim kind must cite archived evidence.
// Findings and negatives are the only kinds a model may produce, and both are
// bound to the Artifact -> Observation -> Claim chain.
func (kind ClaimKind) RequiresEvidence() bool {
	return kind == ClaimFinding || kind == ClaimNegative
}

// ValidateClaim enforces immutable Claim shape and evidence requirements.
func ValidateClaim(claim Claim) error {
	if strings.TrimSpace(claim.ID) == "" {
		return fmt.Errorf("claim id is required")
	}
	if strings.TrimSpace(claim.RunID) == "" {
		return fmt.Errorf("claim run_id is required")
	}
	if strings.TrimSpace(claim.TaskID) == "" {
		return fmt.Errorf("claim task_id is required")
	}
	if strings.TrimSpace(claim.Description) == "" {
		return fmt.Errorf("claim description is required")
	}
	switch {
	case claim.Kind == ClaimOrigin || claim.Kind == ClaimGoal:
		return nil
	case claim.Kind.RequiresEvidence():
		if len(claim.ObservationIDs) == 0 {
			return fmt.Errorf("%s claim requires observations", claim.Kind)
		}
	default:
		return fmt.Errorf("unknown claim kind %q", claim.Kind)
	}
	return nil
}

// ValidateIntentTransition enforces the Intent lifecycle.
func ValidateIntentTransition(from, to IntentState) error {
	switch from {
	case "":
		if to == IntentOpen {
			return nil
		}
	case IntentOpen:
		if to == IntentClaimed || to == IntentAbandoned {
			return nil
		}
	case IntentClaimed:
		if to == IntentOpen || to == IntentConcluded || to == IntentAbandoned {
			return nil
		}
	case IntentConcluded, IntentAbandoned:
		return fmt.Errorf("intent state %q is terminal", from)
	default:
		return fmt.Errorf("unknown intent state %q", from)
	}
	return fmt.Errorf("invalid intent transition %q -> %q", from, to)
}

// ValidateIntent checks a complete Intent value.
func ValidateIntent(intent Intent) error {
	if strings.TrimSpace(intent.ID) == "" || strings.TrimSpace(intent.RunID) == "" {
		return fmt.Errorf("intent id and run_id are required")
	}
	if len(intent.FromClaimIDs) == 0 || strings.TrimSpace(intent.Description) == "" {
		return fmt.Errorf("intent requires source claims and description")
	}
	if intent.Class != "" && !intent.Class.Valid() {
		return fmt.Errorf("intent class %q is unknown; use info, exploit or destructive", intent.Class)
	}
	if intent.State != IntentOpen && intent.State != IntentClaimed && intent.State != IntentConcluded && intent.State != IntentAbandoned {
		return fmt.Errorf("unknown intent state %q", intent.State)
	}
	if intent.State == IntentConcluded && strings.TrimSpace(intent.ResultClaimID) == "" {
		return fmt.Errorf("concluded intent requires result claim")
	}
	return nil
}

// ValidateReasonReport rejects reports that could create more work than the
// free Executor slots can admit. freeSlots is the number of currently idle
// Executor slots; zero means the planner may only judge progress.
func ValidateReasonReport(report ReasonReport, canCreateIntent bool, freeSlots int) error {
	if freeSlots < 0 {
		return fmt.Errorf("free executor slots %d is invalid", freeSlots)
	}
	if len(report.Intents) > 0 && !canCreateIntent {
		return fmt.Errorf("reason proposed an intent while the slots are occupied")
	}
	if len(report.Intents) > freeSlots {
		return fmt.Errorf("reason proposed %d intents for %d free slots", len(report.Intents), freeSlots)
	}
	if len(report.Intents) > 0 && report.GoalCandidate != nil {
		return fmt.Errorf("reason cannot propose intents and a goal candidate together")
	}
	for i, intent := range report.Intents {
		if len(intent.From) == 0 || strings.TrimSpace(intent.Description) == "" {
			return fmt.Errorf("intent %d requires from claims and description", i)
		}
	}
	if report.GoalCandidate != nil && (len(report.GoalCandidate.From) == 0 || strings.TrimSpace(report.GoalCandidate.Description) == "") {
		return fmt.Errorf("goal candidate requires from claims and description")
	}
	if report.GoalCandidate != nil && len(report.Proofs) > 0 {
		return fmt.Errorf("reason cannot prove goals and request a goal candidate together")
	}
	for i, proof := range report.Proofs {
		if strings.TrimSpace(proof.GoalID) == "" || strings.TrimSpace(proof.EvidenceID) == "" {
			return fmt.Errorf("proof %d requires a goal id and an evidence id", i)
		}
	}
	return nil
}

// ValidateAttemptReport rejects model-created origins/goals and unevidenced
// positive findings.
func ValidateAttemptReport(report AttemptReport) error {
	if strings.TrimSpace(report.IntentID) == "" {
		return fmt.Errorf("explore report intent_id is required")
	}
	if report.Phase != IntentAttemptConcluded && report.Phase != IntentAttemptFailed {
		return fmt.Errorf("explore report phase %q is invalid", report.Phase)
	}
	if report.Claim == nil {
		if report.Phase == IntentAttemptFailed || strings.TrimSpace(report.Error) != "" {
			return nil
		}
		return fmt.Errorf("concluded explore report requires a claim")
	}
	localIDs := make(map[string]struct{}, len(report.Observations))
	for i, observation := range report.Observations {
		localID := strings.TrimSpace(observation.LocalID)
		if localID == "" {
			return fmt.Errorf("observation %d local_id is required", i)
		}
		if _, exists := localIDs[localID]; exists {
			return fmt.Errorf("observation local_id %q is duplicated", localID)
		}
		localIDs[localID] = struct{}{}
	}
	switch {
	case report.Claim.Kind.RequiresEvidence():
		if len(report.Claim.ObservationRefs) == 0 {
			return fmt.Errorf("%s claim requires observation refs", report.Claim.Kind)
		}
		seenRefs := make(map[string]struct{}, len(report.Claim.ObservationRefs))
		for _, ref := range report.Claim.ObservationRefs {
			if _, exists := localIDs[ref]; !exists {
				return fmt.Errorf("%s claim references unknown observation %q", report.Claim.Kind, ref)
			}
			if _, exists := seenRefs[ref]; exists {
				return fmt.Errorf("%s claim observation ref %q is duplicated", report.Claim.Kind, ref)
			}
			seenRefs[ref] = struct{}{}
		}
	default:
		return fmt.Errorf("explore claim kind %q is not allowed", report.Claim.Kind)
	}
	if strings.TrimSpace(report.Claim.Description) == "" {
		return fmt.Errorf("explore claim description is required")
	}
	return nil
}
