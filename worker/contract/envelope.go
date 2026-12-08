package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	core "github.com/red-copilot/harness/core/v6"
)

// SchemaVersion is the worker envelope schema generation.
const SchemaVersion = 1

// GoalCandidateFactKind is the non-authoritative Fact kind emitted for a worker
// goal candidate. A consumer must still cite accepted graph Facts to complete a
// Project.
const GoalCandidateFactKind core.FactKind = core.FactGoalCandidate

// Limits bounds one worker task and its returned proposal.
type Limits struct {
	TimeoutSeconds  int `json:"timeout_seconds"`
	MaxFacts        int `json:"max_facts"`
	MaxEvidenceRefs int `json:"max_evidence_refs"`
	MaxPayloadBytes int `json:"max_payload_bytes"`
}

// DefaultLimits returns conservative process-local defaults. Deployment
// composition roots may choose stricter values.
func DefaultLimits() Limits {
	return Limits{
		TimeoutSeconds:  300,
		MaxFacts:        8,
		MaxEvidenceRefs: 8,
		MaxPayloadBytes: 1 << 20,
	}
}

// Validate checks that all limits are positive.
func (l Limits) Validate() error {
	if l.TimeoutSeconds <= 0 {
		return errors.New("limits.timeout_seconds must be positive")
	}
	if l.MaxFacts <= 0 {
		return errors.New("limits.max_facts must be positive")
	}
	if l.MaxEvidenceRefs <= 0 {
		return errors.New("limits.max_evidence_refs must be positive")
	}
	if l.MaxPayloadBytes <= 0 {
		return errors.New("limits.max_payload_bytes must be positive")
	}
	return nil
}

// Task is one idempotency-keyed worker invocation.
type Task struct {
	SchemaVersion int             `json:"schema_version"`
	TaskID        string          `json:"task_id"`
	ProjectID     string          `json:"project_id"`
	IntentID      string          `json:"intent_id"`
	PackID        string          `json:"pack_id"`
	PackVersion   string          `json:"pack_version"`
	Action        string          `json:"action"`
	Prompt        string          `json:"prompt"`
	Payload       json.RawMessage `json:"payload,omitempty"`
	Limits        Limits          `json:"limits"`
}

// Validate checks the task envelope.
func (t Task) Validate() error {
	if t.SchemaVersion != SchemaVersion {
		return fmt.Errorf("task schema_version %d is unsupported (want %d)", t.SchemaVersion, SchemaVersion)
	}
	if err := required("task_id", t.TaskID); err != nil {
		return err
	}
	if err := required("project_id", t.ProjectID); err != nil {
		return err
	}
	if err := required("intent_id", t.IntentID); err != nil {
		return err
	}
	if err := required("pack_id", t.PackID); err != nil {
		return err
	}
	if err := required("pack_version", t.PackVersion); err != nil {
		return err
	}
	if err := required("action", t.Action); err != nil {
		return err
	}
	if strings.TrimSpace(t.Prompt) == "" {
		return errors.New("task prompt is required")
	}
	if len(t.Payload) > 0 && !json.Valid(t.Payload) {
		return errors.New("task payload is invalid JSON")
	}
	if err := t.Limits.Validate(); err != nil {
		return err
	}
	if len(t.Payload) > t.Limits.MaxPayloadBytes {
		return fmt.Errorf("task payload is %d bytes, limit is %d", len(t.Payload), t.Limits.MaxPayloadBytes)
	}
	return nil
}

// FactProposal is worker-authored content submitted to intents.conclude. The
// server assigns IDs, seals payloads and validates graph references.
type FactProposal struct {
	Kind         core.FactKind   `json:"kind"`
	Description  string          `json:"description"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	EvidenceRefs []string        `json:"evidence_refs,omitempty"`
}

// Validate checks one Fact proposal.
func (f FactProposal) Validate() error {
	if strings.TrimSpace(string(f.Kind)) == "" {
		return errors.New("fact kind is required")
	}
	if strings.TrimSpace(f.Description) == "" {
		return errors.New("fact description is required")
	}
	if len(f.Payload) > 0 && !json.Valid(f.Payload) {
		return errors.New("fact payload is invalid JSON")
	}
	return validateRefs(f.EvidenceRefs)
}

// GoalCandidate is a non-authoritative completion proposal. The dispatcher
// records it as a goal_candidate Fact so consumers can inspect it, but it never
// changes Project completion state.
type GoalCandidate struct {
	Description  string          `json:"description"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	EvidenceRefs []string        `json:"evidence_refs,omitempty"`
}

// Validate checks a goal candidate.
func (g GoalCandidate) Validate() error {
	if strings.TrimSpace(g.Description) == "" {
		return errors.New("goal candidate description is required")
	}
	if len(g.Payload) > 0 && !json.Valid(g.Payload) {
		return errors.New("goal candidate payload is invalid JSON")
	}
	return validateRefs(g.EvidenceRefs)
}

// Error is a structured worker failure. Retryable failures may be requeued;
// non-retryable failures abandon the Intent direction.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// Validate checks a worker error.
func (e Error) Validate() error {
	if err := required("error.code", e.Code); err != nil {
		return err
	}
	return required("error.message", e.Message)
}

// MaxIntentProposals bounds the number of next-step directions one planning
// turn may suggest. Proposals are advisory: the dispatcher submits them through
// the planner role and the server validates every premise and action.
const MaxIntentProposals = 4

// IntentProposal is a planner-authored suggestion for the next search step. It
// is deliberately narrower than the protocol's intents.propose: a worker may
// only suggest explore work, never a reason/complete/correction step, and the
// proposal is never authoritative until the server accepts it.
type IntentProposal struct {
	From      []string        `json:"from"`
	Kind      core.IntentKind `json:"kind"`
	Action    string          `json:"action"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Priority  *int            `json:"priority,omitempty"`
	Rationale string          `json:"rationale,omitempty"`
}

// Validate checks the shape of one proposal. Premise existence and pack action
// membership are server-side checks; this only rejects malformed input early.
func (p IntentProposal) Validate() error {
	if len(p.From) == 0 {
		return errors.New("intent proposal from is required")
	}
	if len(p.From) > core.MaxIntentSources {
		return fmt.Errorf("intent proposal has %d sources, limit is %d", len(p.From), core.MaxIntentSources)
	}
	if err := validateRefs(p.From); err != nil {
		return fmt.Errorf("intent proposal from: %w", err)
	}
	if p.Kind != core.IntentExplore {
		return fmt.Errorf("worker intent proposal must be an explore intent, got %q", p.Kind)
	}
	action := strings.TrimSpace(p.Action)
	if action == "" {
		return errors.New("intent proposal action is required")
	}
	if len(action) > core.MaxIntentActionBytes {
		return fmt.Errorf("intent proposal action has %d bytes, limit is %d", len(action), core.MaxIntentActionBytes)
	}
	if p.Priority != nil {
		if *p.Priority < 0 {
			return errors.New("intent proposal priority must be non-negative")
		}
		if *p.Priority > core.MaxPlannerPriority {
			return fmt.Errorf("intent proposal priority %d exceeds planner cap %d", *p.Priority, core.MaxPlannerPriority)
		}
	}
	if len(p.Rationale) > core.MaxPlannerRationaleBytes {
		return fmt.Errorf("intent proposal rationale has %d bytes, limit is %d", len(p.Rationale), core.MaxPlannerRationaleBytes)
	}
	if len(p.Payload) > 0 && !json.Valid(p.Payload) {
		return errors.New("intent proposal payload is invalid JSON")
	}
	return nil
}

// Result is one worker response. A successful Result contains at least one
// conclusion Fact proposal or a goal candidate. Planning actions may additionally
// carry bounded non-authoritative intent proposals.
type Result struct {
	SchemaVersion   int              `json:"schema_version"`
	TaskID          string           `json:"task_id"`
	ConclusionFacts []FactProposal   `json:"conclusion_facts,omitempty"`
	GoalCandidate   *GoalCandidate   `json:"goal_candidate,omitempty"`
	IntentProposals []IntentProposal `json:"intent_proposals,omitempty"`
	Reason          string           `json:"reason,omitempty"`
	Error           *Error           `json:"error,omitempty"`
}

// ValidateFor checks a result against its originating task and limits.
func (r Result) ValidateFor(task Task) error {
	if err := task.Validate(); err != nil {
		return fmt.Errorf("task: %w", err)
	}
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("result schema_version %d is unsupported (want %d)", r.SchemaVersion, SchemaVersion)
	}
	if r.TaskID != task.TaskID {
		return fmt.Errorf("result task_id %q does not match task %q", r.TaskID, task.TaskID)
	}
	if r.Error != nil {
		if err := r.Error.Validate(); err != nil {
			return fmt.Errorf("result error: %w", err)
		}
		if len(r.ConclusionFacts) != 0 || r.GoalCandidate != nil || len(r.IntentProposals) != 0 {
			return errors.New("failed result cannot contain proposals")
		}
		return nil
	}
	if len(r.ConclusionFacts) == 0 && r.GoalCandidate == nil {
		return errors.New("successful result requires conclusion facts or a goal candidate")
	}
	factCount := len(r.ConclusionFacts)
	if r.GoalCandidate != nil {
		factCount++
	}
	if factCount > task.Limits.MaxFacts {
		return fmt.Errorf("result has %d facts, limit is %d", factCount, task.Limits.MaxFacts)
	}
	for i, fact := range r.ConclusionFacts {
		if err := fact.Validate(); err != nil {
			return fmt.Errorf("conclusion_facts[%d]: %w", i, err)
		}
		if len(fact.EvidenceRefs) > task.Limits.MaxEvidenceRefs {
			return fmt.Errorf("conclusion_facts[%d] has %d evidence refs, limit is %d", i, len(fact.EvidenceRefs), task.Limits.MaxEvidenceRefs)
		}
		if err := payloadLimit(fact.Payload, task.Limits.MaxPayloadBytes); err != nil {
			return fmt.Errorf("conclusion_facts[%d]: %w", i, err)
		}
	}
	if r.GoalCandidate != nil {
		if err := r.GoalCandidate.Validate(); err != nil {
			return fmt.Errorf("goal_candidate: %w", err)
		}
		if len(r.GoalCandidate.EvidenceRefs) > task.Limits.MaxEvidenceRefs {
			return fmt.Errorf("goal_candidate has %d evidence refs, limit is %d", len(r.GoalCandidate.EvidenceRefs), task.Limits.MaxEvidenceRefs)
		}
		if err := payloadLimit(r.GoalCandidate.Payload, task.Limits.MaxPayloadBytes); err != nil {
			return fmt.Errorf("goal_candidate: %w", err)
		}
	}
	if len(r.IntentProposals) > MaxIntentProposals {
		return fmt.Errorf("result has %d intent proposals, limit is %d", len(r.IntentProposals), MaxIntentProposals)
	}
	for i, proposal := range r.IntentProposals {
		if err := proposal.Validate(); err != nil {
			return fmt.Errorf("intent_proposals[%d]: %w", i, err)
		}
		if err := payloadLimit(proposal.Payload, task.Limits.MaxPayloadBytes); err != nil {
			return fmt.Errorf("intent_proposals[%d]: %w", i, err)
		}
	}
	return nil
}

// Worker executes one task. Implementations must honor context cancellation and
// may be invoked concurrently by the dispatcher.
type Worker interface {
	Execute(context.Context, Task) (Result, error)
}

func required(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return nil
}

func validateRefs(refs []string) error {
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if err := required("evidence ref", ref); err != nil {
			return err
		}
		if _, ok := seen[ref]; ok {
			return fmt.Errorf("evidence ref %q is duplicated", ref)
		}
		seen[ref] = struct{}{}
	}
	return nil
}

func payloadLimit(payload json.RawMessage, limit int) error {
	if len(payload) > limit {
		return fmt.Errorf("payload is %d bytes, limit is %d", len(payload), limit)
	}
	return nil
}
