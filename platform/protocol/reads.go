package protocol

import (
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
)

// PackView is the immutable pack identity exposed by read APIs.
type PackView struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// PackActionView declares one action exposed by a registered domain pack.
type PackActionView struct {
	Name                 string   `json:"name"`
	RequiredCapabilities []string `json:"required_capabilities"`
}

// PackCatalogEntry is the process-local identity and action surface of one
// registered domain pack.
type PackCatalogEntry struct {
	ID      string           `json:"id"`
	Version string           `json:"version"`
	Actions []PackActionView `json:"actions"`
}

// PackCatalog is the authenticated read model returned by GET /v1/packs.
type PackCatalog struct {
	Packs []PackCatalogEntry `json:"packs"`
}

// TargetView is the authorized target declaration exposed by read APIs.
type TargetView struct {
	ID          string          `json:"id"`
	Description string          `json:"description"`
	Addresses   []string        `json:"addresses,omitempty"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
}

// ProjectView is the wire projection of a v6 Project.
type ProjectView struct {
	ID                 string                `json:"id"`
	OriginFactID       string                `json:"origin_fact_id"`
	GoalFactID         string                `json:"goal_fact_id"`
	Pack               PackView              `json:"pack"`
	Target             TargetView            `json:"target"`
	Scope              *domain.ScopeManifest `json:"scope,omitempty"`
	Status             domain.ProjectStatus  `json:"status"`
	CompletionIntentID string                `json:"completion_intent_id,omitempty"`
	Revision           uint64                `json:"revision"`
	ReopenCount        uint64                `json:"reopen_count"`
	CreatedAt          time.Time             `json:"created_at"`
	UpdatedAt          time.Time             `json:"updated_at"`
}

// FactView is the wire projection of an immutable Fact.
type FactView struct {
	ID           string          `json:"id"`
	ProjectID    string          `json:"project_id"`
	Kind         domain.FactKind `json:"kind"`
	Description  string          `json:"description"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	EvidenceRefs []string        `json:"evidence_refs,omitempty"`
	AssertedBy   string          `json:"asserted_by"`
	CreatedAt    time.Time       `json:"created_at"`
}

// ReferenceView is a typed Fact or Intent graph reference.
type ReferenceView struct {
	Kind domain.ReferenceKind `json:"kind"`
	ID   string               `json:"id"`
}

// IntentView is the wire projection of an Intent and its lease state.
type IntentView struct {
	ID                string             `json:"id"`
	ProjectID         string             `json:"project_id"`
	From              []ReferenceView    `json:"from"`
	To                *ReferenceView     `json:"to,omitempty"`
	Kind              domain.IntentKind  `json:"kind"`
	Action            string             `json:"action"`
	Priority          int                `json:"priority"`
	Payload           json.RawMessage    `json:"payload,omitempty"`
	State             domain.IntentState `json:"state"`
	Creator           string             `json:"creator"`
	ClaimedBy         string             `json:"claimed_by,omitempty"`
	LeaseToken        string             `json:"lease_token,omitempty"`
	Fence             uint64             `json:"fence"`
	HeartbeatAt       *time.Time         `json:"heartbeat_at,omitempty"`
	ExpiresAt         *time.Time         `json:"expires_at,omitempty"`
	ConcludedAt       *time.Time         `json:"concluded_at,omitempty"`
	ConclusionFactIDs []string           `json:"conclusion_fact_ids,omitempty"`
	Reason            string             `json:"reason,omitempty"`
}

// HintView is the wire projection of an operator hint.
type HintView struct {
	ID          string           `json:"id"`
	ProjectID   string           `json:"project_id"`
	Author      string           `json:"author"`
	Body        string           `json:"body"`
	State       domain.HintState `json:"state"`
	CreatedAt   time.Time        `json:"created_at"`
	WithdrawnAt *time.Time       `json:"withdrawn_at,omitempty"`
	Reason      string           `json:"reason,omitempty"`
}

// ProjectionView is the complete read projection for one Project.
type ProjectionView struct {
	Project  ProjectView  `json:"project"`
	Facts    []FactView   `json:"facts"`
	Intents  []IntentView `json:"intents"`
	Hints    []HintView   `json:"hints"`
	HeadSeq  uint64       `json:"head_seq"`
	HeadHash string       `json:"head_hash"`
}

// ProjectViewFromDomain converts a Project.
func ProjectViewFromDomain(project domain.Project) (ProjectView, error) {
	if err := project.Validate(); err != nil {
		return ProjectView{}, err
	}
	view := ProjectView{
		ID: project.ID, OriginFactID: project.OriginFactID, GoalFactID: project.GoalFactID,
		Pack: PackView{ID: project.Pack.ID, Version: project.Pack.Version, Digest: project.Pack.Digest},
		Target: TargetView{
			ID: project.Target.ID, Description: project.Target.Description.String(),
			Addresses: append([]string(nil), project.Target.Addresses...),
		},
		Status: project.Status, CompletionIntentID: project.CompletionIntentID,
		Revision: project.Revision, ReopenCount: project.ReopenCount,
		CreatedAt: project.CreatedAt, UpdatedAt: project.UpdatedAt,
	}
	if project.Target.Metadata != nil {
		view.Target.Metadata = project.Target.Metadata.Bytes()
	}
	if project.Scope != nil {
		scope := *project.Scope
		scope.CIDRs = append([]string(nil), project.Scope.CIDRs...)
		scope.Domains = append([]string(nil), project.Scope.Domains...)
		scope.Ports = append([]int(nil), project.Scope.Ports...)
		scope.Exclusions = append([]string(nil), project.Scope.Exclusions...)
		view.Scope = &scope
	}
	return view, nil
}

// FactViewFromDomain converts an immutable Fact.
func FactViewFromDomain(fact domain.Fact) (FactView, error) {
	if err := fact.Validate(); err != nil {
		return FactView{}, err
	}
	view := FactView{
		ID: fact.ID, ProjectID: fact.ProjectID, Kind: fact.Kind,
		Description: fact.Description.String(), EvidenceRefs: append([]string(nil), fact.EvidenceRefs...),
		AssertedBy: fact.AssertedBy, CreatedAt: fact.CreatedAt,
	}
	if fact.Payload != nil {
		view.Payload = fact.Payload.Bytes()
	}
	return view, nil
}

// IntentViewFromDomain converts an Intent.
func IntentViewFromDomain(intent domain.Intent) (IntentView, error) {
	if err := intent.Validate(); err != nil {
		return IntentView{}, err
	}
	view := IntentView{
		ID: intent.ID, ProjectID: intent.ProjectID, Kind: intent.Kind, Action: intent.Action, Priority: intent.Priority,
		State: intent.State, Creator: intent.Creator, ClaimedBy: intent.ClaimedBy, LeaseToken: intent.LeaseToken,
		Fence: intent.Fence, HeartbeatAt: intent.HeartbeatAt, ExpiresAt: intent.ExpiresAt,
		ConcludedAt: intent.ConcludedAt, ConclusionFactIDs: append([]string(nil), intent.ConclusionFactIDs...),
	}
	for _, ref := range intent.From {
		view.From = append(view.From, ReferenceView{Kind: ref.Kind, ID: ref.ID})
	}
	if intent.To != nil {
		view.To = &ReferenceView{Kind: intent.To.Kind, ID: intent.To.ID}
	}
	if intent.Payload != nil {
		view.Payload = intent.Payload.Bytes()
	}
	if intent.Reason != nil {
		view.Reason = intent.Reason.String()
	}
	return view, nil
}

// HintViewFromDomain converts a Hint.
func HintViewFromDomain(hint domain.Hint) (HintView, error) {
	if err := hint.Validate(); err != nil {
		return HintView{}, err
	}
	view := HintView{
		ID: hint.ID, ProjectID: hint.ProjectID, Author: hint.Author, Body: hint.Body.String(),
		State: hint.State, CreatedAt: hint.CreatedAt, WithdrawnAt: hint.WithdrawnAt,
	}
	if hint.Reason != nil {
		view.Reason = hint.Reason.String()
	}
	return view, nil
}

// ProjectionViewFromDomain converts a complete projection with deterministic
// entity ordering.
func ProjectionViewFromDomain(projection domain.Projection) (ProjectionView, error) {
	if err := projection.Validate(); err != nil {
		return ProjectionView{}, err
	}
	project, err := ProjectViewFromDomain(projection.Project)
	if err != nil {
		return ProjectionView{}, fmt.Errorf("project view: %w", err)
	}
	view := ProjectionView{Project: project, HeadSeq: projection.HeadSeq, HeadHash: projection.HeadHash}
	for _, id := range projection.FactIDs() {
		fact, err := FactViewFromDomain(projection.Facts[id])
		if err != nil {
			return ProjectionView{}, fmt.Errorf("fact %s: %w", id, err)
		}
		view.Facts = append(view.Facts, fact)
	}
	for _, id := range projection.IntentIDs() {
		intent, err := IntentViewFromDomain(projection.Intents[id])
		if err != nil {
			return ProjectionView{}, fmt.Errorf("intent %s: %w", id, err)
		}
		view.Intents = append(view.Intents, intent)
	}
	for _, id := range projection.HintIDs() {
		hint, err := HintViewFromDomain(projection.Hints[id])
		if err != nil {
			return ProjectionView{}, fmt.Errorf("hint %s: %w", id, err)
		}
		view.Hints = append(view.Hints, hint)
	}
	return view, nil
}
