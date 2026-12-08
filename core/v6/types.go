package v6

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SchemaVersion is the v6 event and protocol schema generation.
const SchemaVersion = 1

// ProjectStatus is the externally visible lifecycle of a search Project.
type ProjectStatus string

const (
	ProjectActive    ProjectStatus = "active"
	ProjectStopped   ProjectStatus = "stopped"
	ProjectCompleted ProjectStatus = "completed"
)

// FactKind is an open vocabulary constrained by the Project's domain pack.
// Core recognizes the protocol's baseline kinds.
type FactKind string

const (
	FactOrigin           FactKind = "origin"
	FactGoal             FactKind = "goal"
	FactFinding          FactKind = "finding"
	FactNegative         FactKind = "negative"
	FactExternalFeedback FactKind = "external_feedback"
	// FactPlan is a planning decision recorded by a reason or bootstrap turn.
	// It explains why a direction was chosen but is not a finding, not evidence
	// and not a completion authority.
	FactPlan FactKind = "plan"
	// FactGoalCandidate is a worker's non-authoritative completion proposal.
	// It is a Fact for auditability but never a completion authority and never
	// a valid anchor for new exploration.
	FactGoalCandidate FactKind = "goal_candidate"
)

// IntentKind is an open vocabulary constrained by the Project's domain pack.
type IntentKind string

const (
	IntentBootstrap  IntentKind = "bootstrap"
	IntentReason     IntentKind = "reason"
	IntentExplore    IntentKind = "explore"
	IntentComplete   IntentKind = "complete"
	IntentCorrection IntentKind = "correction"
)

// IntentState is the lifecycle state of one directed search action.
type IntentState string

const (
	IntentOpen       IntentState = "open"
	IntentClaimed    IntentState = "claimed"
	IntentConcluded  IntentState = "concluded"
	IntentReleased   IntentState = "released"
	IntentSuperseded IntentState = "superseded"
)

// MaxIntentRequeues is the number of times one Intent may be requeued
// (release with target=open, or lease expiry reaping) before the server
// abandons it. The cap is a server-side constant rather than a Project field
// so that adding it cannot change the canonical encoding of a stored Project.
const MaxIntentRequeues = 3

// MaxPlannerPriority is the highest priority an untrusted planner proposal may
// request. Operators may still author higher-priority Intents through
// intents.create; a planner cannot outrank a human decision.
const MaxPlannerPriority = 10

// MaxIntentSources bounds the source set of one Intent. The prompt keeps origin,
// goal and these sources ahead of the recency budget, so a larger set could not
// be injected without silently dropping premises.
const MaxIntentSources = 32

// MaxIntentActionBytes bounds the action name. Actions are rendered into every
// prompt that mentions the Intent, so an unbounded name is a prompt amplifier.
const MaxIntentActionBytes = 128

// MaxPlannerRationaleBytes bounds the optional planner rationale recorded with a
// proposal.
const MaxPlannerRationaleBytes = 512

// MaxOpenIntents bounds pending work per Project. Untrusted proposers could
// otherwise grow the frontier without limit and block completion.
const MaxOpenIntents = 64

// HintState is the lifecycle of an operator hint.
type HintState string

const (
	HintActive    HintState = "active"
	HintWithdrawn HintState = "withdrawn"
)

// ReferenceKind distinguishes Fact references from the intentional
// completion-Intent reference used by reopen correction Intents.
type ReferenceKind string

const (
	ReferenceFact   ReferenceKind = "fact"
	ReferenceIntent ReferenceKind = "intent"
)

// Reference is a typed project-local graph reference.
type Reference struct {
	Kind ReferenceKind `json:"kind"`
	ID   string        `json:"id"`
}

// Validate checks a typed reference.
func (r Reference) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return errors.New("reference id is required")
	}
	switch r.Kind {
	case ReferenceFact, ReferenceIntent:
		return nil
	default:
		return fmt.Errorf("unknown reference kind %q", r.Kind)
	}
}

// PackRef fixes the domain pack identity for a Project. Digest is the
// SHA-256 of the canonical id/version pair and is also the genesis chain hash.
type PackRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// NewPackRef computes the immutable pack digest.
func NewPackRef(id, version string) (PackRef, error) {
	pack := PackRef{ID: strings.TrimSpace(id), Version: strings.TrimSpace(version)}
	if pack.ID == "" || pack.Version == "" {
		return PackRef{}, errors.New("pack id and version are required")
	}
	data, err := canonicalJSON(struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}{ID: pack.ID, Version: pack.Version})
	if err != nil {
		return PackRef{}, fmt.Errorf("encode pack identity: %w", err)
	}
	sum := sha256.Sum256(data)
	pack.Digest = "sha256:" + hex.EncodeToString(sum[:])
	return pack, nil
}

// Validate checks that the pack identity and digest are complete.
func (p PackRef) Validate() error {
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Version) == "" {
		return errors.New("pack id and version are required")
	}
	expected, err := NewPackRef(p.ID, p.Version)
	if err != nil {
		return err
	}
	if p.Digest != expected.Digest {
		return fmt.Errorf("pack digest %q does not match canonical digest %q", p.Digest, expected.Digest)
	}
	return nil
}

// Target is the authorized starting target declaration. Metadata must already
// be sealed; target checks are identity/authorization checks, not network ACLs.
type Target struct {
	ID          string      `json:"id"`
	Description SealedText  `json:"description"`
	Addresses   []string    `json:"addresses,omitempty"`
	Metadata    *SealedJSON `json:"metadata,omitempty"`
}

// Validate checks target shape.
func (t Target) Validate() error {
	if strings.TrimSpace(t.ID) == "" {
		return errors.New("target id is required")
	}
	if t.Description.IsZero() || strings.TrimSpace(t.Description.String()) == "" {
		return errors.New("target description is not sealed or empty")
	}
	if err := ValidateTargetAddresses(t.Addresses); err != nil {
		return err
	}
	if t.Metadata != nil {
		if err := t.Metadata.Validate(); err != nil {
			return fmt.Errorf("target metadata: %w", err)
		}
	}
	return nil
}

// Project is the projected state of one search instance.
type Project struct {
	ID                 string         `json:"id"`
	OriginFactID       string         `json:"origin_fact_id"`
	GoalFactID         string         `json:"goal_fact_id"`
	Pack               PackRef        `json:"pack"`
	Target             Target         `json:"target"`
	Scope              *ScopeManifest `json:"scope,omitempty"`
	Status             ProjectStatus  `json:"status"`
	CompletionIntentID string         `json:"completion_intent_id,omitempty"`
	Revision           uint64         `json:"revision"`
	ReopenCount        uint64         `json:"reopen_count"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// Validate checks a Project's invariant fields independent of graph contents.
func (p Project) Validate() error {
	if strings.TrimSpace(p.ID) == "" {
		return errors.New("project id is required")
	}
	if strings.TrimSpace(p.OriginFactID) == "" || strings.TrimSpace(p.GoalFactID) == "" {
		return errors.New("project origin and goal fact ids are required")
	}
	if err := p.Pack.Validate(); err != nil {
		return err
	}
	if err := p.Target.Validate(); err != nil {
		return err
	}
	if p.Scope != nil {
		if err := p.Scope.Validate(); err != nil {
			return fmt.Errorf("project scope: %w", err)
		}
		if err := p.Scope.CheckTarget(p.Target); err != nil {
			return fmt.Errorf("project scope target: %w", err)
		}
	}
	if !validProjectStatus(p.Status) {
		return fmt.Errorf("unknown project status %q", p.Status)
	}
	if p.Status == ProjectCompleted && strings.TrimSpace(p.CompletionIntentID) == "" {
		return errors.New("completed project requires completion intent")
	}
	if p.Status != ProjectCompleted && p.CompletionIntentID != "" {
		return errors.New("only a completed project may expose a completion intent")
	}
	if p.Revision == 0 {
		return errors.New("project revision is required")
	}
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() {
		return errors.New("project timestamps are required")
	}
	return nil
}

// Fact is immutable state-space information. Description and optional payload
// are already sealed.
type Fact struct {
	ID           string      `json:"id"`
	ProjectID    string      `json:"project_id"`
	Kind         FactKind    `json:"kind"`
	Description  SealedText  `json:"description"`
	Payload      *SealedJSON `json:"payload,omitempty"`
	EvidenceRefs []string    `json:"evidence_refs,omitempty"`
	AssertedBy   string      `json:"asserted_by"`
	CreatedAt    time.Time   `json:"created_at"`
}

// Validate checks immutable Fact shape.
func (f Fact) Validate() error {
	if strings.TrimSpace(f.ID) == "" || strings.TrimSpace(f.ProjectID) == "" {
		return errors.New("fact id and project id are required")
	}
	if strings.TrimSpace(string(f.Kind)) == "" {
		return errors.New("fact kind is required")
	}
	if f.Description.IsZero() || strings.TrimSpace(f.Description.String()) == "" {
		return errors.New("fact description is not sealed or empty")
	}
	if f.Payload != nil {
		if err := f.Payload.Validate(); err != nil {
			return fmt.Errorf("fact payload: %w", err)
		}
	}
	seen := make(map[string]struct{}, len(f.EvidenceRefs))
	for _, ref := range f.EvidenceRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return errors.New("fact evidence references must not be empty")
		}
		if _, ok := seen[ref]; ok {
			return fmt.Errorf("fact evidence reference %q is duplicated", ref)
		}
		seen[ref] = struct{}{}
	}
	if strings.TrimSpace(f.AssertedBy) == "" {
		return errors.New("fact asserted_by is required")
	}
	if f.CreatedAt.IsZero() {
		return errors.New("fact created_at is required")
	}
	return nil
}

// Intent is a directed action from typed project references to an optional
// target reference. Conclusion Fact IDs record the action's produced facts.
type Intent struct {
	ID                string      `json:"id"`
	ProjectID         string      `json:"project_id"`
	From              []Reference `json:"from"`
	To                *Reference  `json:"to,omitempty"`
	Kind              IntentKind  `json:"kind"`
	Action            string      `json:"action"`
	Priority          int         `json:"priority,omitempty"`
	Payload           *SealedJSON `json:"payload,omitempty"`
	State             IntentState `json:"state"`
	Creator           string      `json:"creator"`
	ClaimedBy         string      `json:"claimed_by,omitempty"`
	LeaseToken        string      `json:"lease_token,omitempty"`
	Fence             uint64      `json:"fence"`
	HeartbeatAt       *time.Time  `json:"heartbeat_at,omitempty"`
	ExpiresAt         *time.Time  `json:"expires_at,omitempty"`
	ConcludedAt       *time.Time  `json:"concluded_at,omitempty"`
	ConclusionFactIDs []string    `json:"conclusion_fact_ids,omitempty"`
	Reason            *SealedText `json:"reason,omitempty"`
}

// Validate checks Intent shape and state-specific claim fields.
func (i Intent) Validate() error {
	if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.ProjectID) == "" {
		return errors.New("intent id and project id are required")
	}
	if len(i.From) == 0 {
		return errors.New("intent requires at least one source reference")
	}
	seen := make(map[Reference]struct{}, len(i.From))
	for _, ref := range i.From {
		if err := ref.Validate(); err != nil {
			return fmt.Errorf("intent source: %w", err)
		}
		if _, ok := seen[ref]; ok {
			return fmt.Errorf("intent source %s:%s is duplicated", ref.Kind, ref.ID)
		}
		seen[ref] = struct{}{}
	}
	if i.To != nil {
		if err := i.To.Validate(); err != nil {
			return fmt.Errorf("intent target: %w", err)
		}
	}
	if strings.TrimSpace(string(i.Kind)) == "" || strings.TrimSpace(i.Action) == "" {
		return errors.New("intent kind and action are required")
	}
	if i.Priority < 0 {
		return errors.New("intent priority must be non-negative")
	}
	if i.Payload != nil {
		if err := i.Payload.Validate(); err != nil {
			return fmt.Errorf("intent payload: %w", err)
		}
	}
	if strings.TrimSpace(i.Creator) == "" {
		return errors.New("intent creator is required")
	}
	if !validIntentState(i.State) {
		return fmt.Errorf("unknown intent state %q", i.State)
	}
	switch i.State {
	case IntentOpen:
		if i.ClaimedBy != "" || i.LeaseToken != "" || i.HeartbeatAt != nil || i.ExpiresAt != nil || i.ConcludedAt != nil || len(i.ConclusionFactIDs) > 0 {
			return errors.New("open intent cannot retain claim or conclusion data")
		}
	case IntentClaimed:
		if i.ClaimedBy == "" || i.LeaseToken == "" || i.Fence == 0 || i.HeartbeatAt == nil || i.ExpiresAt == nil {
			return errors.New("claimed intent requires worker, token, fence and lease timestamps")
		}
		if i.ExpiresAt.Before(*i.HeartbeatAt) {
			return errors.New("intent expiry precedes heartbeat")
		}
		if i.ConcludedAt != nil || len(i.ConclusionFactIDs) > 0 {
			return errors.New("claimed intent cannot retain conclusion data")
		}
	case IntentConcluded, IntentSuperseded:
		if i.ClaimedBy == "" || i.LeaseToken == "" || i.Fence == 0 || i.ConcludedAt == nil {
			return errors.New("concluded intent requires claim metadata and conclusion time")
		}
		if len(i.ConclusionFactIDs) == 0 {
			return errors.New("concluded intent requires at least one conclusion fact")
		}
	case IntentReleased:
		if i.Reason == nil || i.Reason.IsZero() || strings.TrimSpace(i.Reason.String()) == "" {
			return errors.New("released intent requires a sealed reason")
		}
	}
	return nil
}

// Hint is operator input outside the graph. Hints are append-only records whose
// withdrawal is represented by a state transition, never deletion.
type Hint struct {
	ID          string      `json:"id"`
	ProjectID   string      `json:"project_id"`
	Author      string      `json:"author"`
	Body        SealedText  `json:"body"`
	State       HintState   `json:"state"`
	CreatedAt   time.Time   `json:"created_at"`
	WithdrawnAt *time.Time  `json:"withdrawn_at,omitempty"`
	Reason      *SealedText `json:"reason,omitempty"`
}

// Validate checks Hint shape and state-specific fields.
func (h Hint) Validate() error {
	if strings.TrimSpace(h.ID) == "" || strings.TrimSpace(h.ProjectID) == "" {
		return errors.New("hint id and project id are required")
	}
	if strings.TrimSpace(h.Author) == "" {
		return errors.New("hint author is required")
	}
	if h.Body.IsZero() || strings.TrimSpace(h.Body.String()) == "" {
		return errors.New("hint body is not sealed or empty")
	}
	if h.CreatedAt.IsZero() {
		return errors.New("hint created_at is required")
	}
	switch h.State {
	case HintActive:
		if h.WithdrawnAt != nil || h.Reason != nil {
			return errors.New("active hint cannot retain withdrawal data")
		}
	case HintWithdrawn:
		if h.WithdrawnAt == nil || h.Reason == nil || h.Reason.IsZero() || strings.TrimSpace(h.Reason.String()) == "" {
			return errors.New("withdrawn hint requires withdrawal time and reason")
		}
	default:
		return fmt.Errorf("unknown hint state %q", h.State)
	}
	return nil
}

func validProjectStatus(status ProjectStatus) bool {
	switch status {
	case ProjectActive, ProjectStopped, ProjectCompleted:
		return true
	default:
		return false
	}
}

func validIntentState(state IntentState) bool {
	switch state {
	case IntentOpen, IntentClaimed, IntentConcluded, IntentReleased, IntentSuperseded:
		return true
	default:
		return false
	}
}

func validHintState(state HintState) bool {
	return state == HintActive || state == HintWithdrawn
}

// ValidateJSONValue rejects empty or malformed raw JSON.
func ValidateJSONValue(value json.RawMessage) error {
	if len(value) == 0 {
		return errors.New("json value is empty")
	}
	if !json.Valid(value) {
		return errors.New("json value is invalid")
	}
	return nil
}
