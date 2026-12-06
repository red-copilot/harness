package v6

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Projection is the replayable, read-only result of applying a project event
// chain. The event journal remains the source of truth.
type Projection struct {
	Project    Project           `json:"project"`
	HasProject bool              `json:"has_project"`
	Facts      map[string]Fact   `json:"facts"`
	Intents    map[string]Intent `json:"intents"`
	Hints      map[string]Hint   `json:"hints"`
	HeadSeq    uint64            `json:"head_seq"`
	HeadHash   string            `json:"head_hash"`
}

// NewProjection returns an empty projection.
func NewProjection() Projection {
	return Projection{
		Facts:   make(map[string]Fact),
		Intents: make(map[string]Intent),
		Hints:   make(map[string]Hint),
	}
}

// Replay verifies the complete chain and rebuilds the projection from empty.
func Replay(events []Event) (Projection, error) {
	if err := VerifyProjectChain(events); err != nil {
		return Projection{}, err
	}
	projection := NewProjection()
	for _, event := range events {
		if err := projection.Apply(event); err != nil {
			return Projection{}, fmt.Errorf("apply event seq %d (%s): %w", event.Seq, event.Type, err)
		}
	}
	return projection, nil
}

// Apply validates and applies one event to the projection. Applying an event
// twice is rejected by sequence continuity, not treated as idempotent replay.
func (p *Projection) Apply(event Event) error {
	if p == nil {
		return errors.New("projection is nil")
	}
	if p.Facts == nil || p.Intents == nil || p.Hints == nil {
		return errors.New("projection maps are uninitialized")
	}
	if err := event.Validate(); err != nil {
		return err
	}
	hash, err := ComputeEventHash(event)
	if err != nil {
		return err
	}
	if hash != event.Hash {
		return fmt.Errorf("event hash does not match recomputed %s", hash)
	}

	if !p.HasProject {
		if event.Seq != 1 {
			return fmt.Errorf("first project event has seq %d, want 1", event.Seq)
		}
		if event.Type != EventProjectCreated {
			return fmt.Errorf("first project event is %q, want project.created", event.Type)
		}
	} else {
		if event.ProjectID != p.Project.ID {
			return fmt.Errorf("event project %q does not match projection %q", event.ProjectID, p.Project.ID)
		}
		if event.Seq != p.HeadSeq+1 {
			return fmt.Errorf("event seq %d does not follow head %d", event.Seq, p.HeadSeq)
		}
		if event.PrevHash != p.HeadHash {
			return fmt.Errorf("event prev_hash %s does not match head %s", event.PrevHash, p.HeadHash)
		}
	}

	switch event.Type {
	case EventProjectCreated:
		if err := p.applyProjectCreated(event); err != nil {
			return err
		}
	case EventFactCreated:
		if err := p.applyFactCreated(event); err != nil {
			return err
		}
	case EventIntentCreated:
		if err := p.applyIntentCreated(event); err != nil {
			return err
		}
	case EventIntentClaimed:
		if err := p.applyIntentClaimed(event); err != nil {
			return err
		}
	case EventIntentReleased:
		if err := p.applyIntentReleased(event); err != nil {
			return err
		}
	case EventIntentConcluded:
		if err := p.applyIntentConcluded(event); err != nil {
			return err
		}
	case EventIntentSuperseded:
		if err := p.applyIntentSuperseded(event); err != nil {
			return err
		}
	case EventProjectCompleted:
		if err := p.applyProjectCompleted(event); err != nil {
			return err
		}
	case EventProjectReopened:
		if err := p.applyProjectReopened(event); err != nil {
			return err
		}
	case EventProjectStopped, EventProjectResumed, EventProjectStagnated:
		if err := p.applyProjectStatus(event); err != nil {
			return err
		}
	case EventHintCreated:
		if err := p.applyHintCreated(event); err != nil {
			return err
		}
	case EventHintWithdrawn:
		if err := p.applyHintWithdrawn(event); err != nil {
			return err
		}
	case EventWorkerRegistered:
		if err := p.applyWorkerRegistered(event); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown event type %q", event.Type)
	}

	if p.HasProject && event.Type != EventProjectCreated {
		p.Project.Revision = event.Seq
		p.Project.UpdatedAt = event.At.UTC().Round(0)
	}
	p.HeadSeq = event.Seq
	p.HeadHash = event.Hash
	return p.Validate()
}

func (p *Projection) applyProjectCreated(event Event) error {
	if p.HasProject {
		return errors.New("project is already initialized")
	}
	var payload ProjectCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.Project.ID != event.ProjectID {
		return fmt.Errorf("created project id %q does not match event project %q", payload.Project.ID, event.ProjectID)
	}
	if payload.Project.Status != ProjectActive {
		return fmt.Errorf("created project status %q is not active", payload.Project.Status)
	}
	if payload.Project.Revision != event.Seq {
		return fmt.Errorf("created project revision %d does not match genesis seq %d", payload.Project.Revision, event.Seq)
	}
	if payload.OriginFact.Kind != FactOrigin || payload.GoalFact.Kind != FactGoal {
		return errors.New("project.created requires origin and goal facts")
	}
	if payload.OriginFact.ID != payload.Project.OriginFactID || payload.GoalFact.ID != payload.Project.GoalFactID {
		return errors.New("project.created fact ids do not match project projection")
	}
	if payload.Project.Pack.Digest != event.PrevHash {
		return fmt.Errorf("genesis prev_hash %s does not match pack digest %s", event.PrevHash, payload.Project.Pack.Digest)
	}
	if payload.Project.CreatedAt != event.At && !payload.Project.CreatedAt.Equal(event.At) {
		return errors.New("created project timestamp does not match genesis event")
	}
	for _, fact := range []Fact{payload.OriginFact, payload.GoalFact} {
		if err := fact.Validate(); err != nil {
			return fmt.Errorf("genesis %s fact: %w", fact.Kind, err)
		}
		if fact.ProjectID != payload.Project.ID {
			return fmt.Errorf("genesis fact %q belongs to %q", fact.ID, fact.ProjectID)
		}
		if fact.CreatedAt.After(event.At) {
			return fmt.Errorf("genesis fact %q was created after its event", fact.ID)
		}
	}
	if payload.OriginFact.ID == payload.GoalFact.ID {
		return errors.New("origin and goal facts must be distinct")
	}
	if err := payload.Project.Validate(); err != nil {
		return err
	}
	p.Project = payload.Project
	p.HasProject = true
	p.Facts[payload.OriginFact.ID] = payload.OriginFact
	p.Facts[payload.GoalFact.ID] = payload.GoalFact
	return nil
}

func (p *Projection) applyFactCreated(event Event) error {
	if !p.HasProject {
		return errors.New("facts.create requires initialized project")
	}
	var payload FactCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if p.Project.Status != ProjectActive &&
		!(p.Project.Status == ProjectCompleted && payload.Fact.Kind == FactExternalFeedback) {
		return fmt.Errorf("facts.create requires active project or completed compensation feedback, got %q", p.Project.Status)
	}
	if err := payload.Fact.Validate(); err != nil {
		return err
	}
	if payload.Fact.ProjectID != event.ProjectID {
		return fmt.Errorf("fact project %q does not match event project %q", payload.Fact.ProjectID, event.ProjectID)
	}
	if _, exists := p.Facts[payload.Fact.ID]; exists {
		return fmt.Errorf("fact %q already exists", payload.Fact.ID)
	}
	if payload.Fact.CreatedAt.After(event.At) {
		return fmt.Errorf("fact %q was created after its event", payload.Fact.ID)
	}
	p.Facts[payload.Fact.ID] = payload.Fact
	return nil
}

func (p *Projection) applyIntentCreated(event Event) error {
	if !p.HasProject {
		return errors.New("project is not initialized")
	}
	var payload IntentCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	intent := payload.Intent
	if err := intent.Validate(); err != nil {
		return err
	}
	if intent.ProjectID != event.ProjectID {
		return fmt.Errorf("intent project %q does not match event project %q", intent.ProjectID, event.ProjectID)
	}
	if _, exists := p.Intents[intent.ID]; exists {
		return fmt.Errorf("intent %q already exists", intent.ID)
	}
	if err := ValidateIntentTransition("", intent.State); err != nil {
		return err
	}
	if p.Project.Status == ProjectCompleted && intent.Kind != IntentCorrection {
		return errors.New("completed project only accepts correction intents before reopen")
	}
	if p.Project.Status == ProjectStopped {
		return errors.New("stopped project cannot create intents")
	}
	for _, ref := range intent.From {
		if err := p.requireReference(ref); err != nil {
			return fmt.Errorf("intent source: %w", err)
		}
		if ref.Kind == ReferenceIntent && intent.Kind != IntentCorrection {
			return fmt.Errorf("intent kind %q cannot reference another intent", intent.Kind)
		}
	}
	if intent.To != nil {
		if err := p.requireReference(*intent.To); err != nil {
			return fmt.Errorf("intent target: %w", err)
		}
	}
	p.Intents[intent.ID] = intent
	return nil
}

func (p *Projection) applyIntentClaimed(event Event) error {
	if err := p.requireActiveProject("intents.claim"); err != nil {
		return err
	}
	var payload IntentClaimedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	intent, err := p.requireIntent(payload.IntentID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(payload.WorkerID) == "" || strings.TrimSpace(payload.LeaseToken) == "" {
		return errors.New("claim requires worker and lease token")
	}
	if payload.ClaimedAt.IsZero() || payload.ExpiresAt.IsZero() || !payload.ExpiresAt.After(payload.ClaimedAt) {
		return errors.New("claim requires a positive lease interval")
	}
	if payload.ClaimedAt.After(event.At) {
		return errors.New("claim time is after its event")
	}
	if intent.State == IntentClaimed {
		// The schema permits claimed -> claimed to represent a heartbeat renewal.
		// A renewal must retain the exact lease identity and fence; only the
		// expiry moves forward.
		if payload.WorkerID != intent.ClaimedBy || payload.LeaseToken != intent.LeaseToken || payload.Fence != intent.Fence {
			return errors.New("heartbeat claim identity does not match active lease")
		}
		if intent.HeartbeatAt != nil && payload.ClaimedAt.Before(*intent.HeartbeatAt) {
			return errors.New("heartbeat time precedes the prior heartbeat")
		}
	} else {
		if err := ValidateIntentTransition(intent.State, IntentClaimed); err != nil {
			return err
		}
		if payload.Fence <= intent.Fence {
			return fmt.Errorf("claim fence %d must exceed prior fence %d", payload.Fence, intent.Fence)
		}
		intent.State = IntentClaimed
		intent.ClaimedBy = payload.WorkerID
		intent.LeaseToken = payload.LeaseToken
		intent.Fence = payload.Fence
		intent.ConcludedAt = nil
		intent.ConclusionFactIDs = nil
		intent.Reason = nil
	}
	intent.HeartbeatAt = timePtr(payload.ClaimedAt)
	intent.ExpiresAt = timePtr(payload.ExpiresAt)
	if err := intent.Validate(); err != nil {
		return err
	}
	p.Intents[intent.ID] = intent
	return nil
}

func (p *Projection) applyIntentReleased(event Event) error {
	if err := p.requireActiveProject("intents.release"); err != nil {
		return err
	}
	var payload IntentReleasedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("release timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	intent, err := p.requireIntent(payload.IntentID)
	if err != nil {
		return err
	}
	priorState := intent.State
	switch payload.Target {
	case IntentOpen:
		if priorState != IntentClaimed {
			return fmt.Errorf("requeue requires claimed intent, got %q", priorState)
		}
		if payload.WorkerID != intent.ClaimedBy || payload.LeaseToken != intent.LeaseToken || payload.Fence != intent.Fence {
			return errors.New("release claim identity does not match active lease")
		}
		intent.State = IntentOpen
		intent.ClaimedBy = ""
		intent.LeaseToken = ""
		intent.HeartbeatAt = nil
		intent.ExpiresAt = nil
		intent.Reason = &payload.Reason
	case IntentReleased:
		if priorState != IntentOpen && priorState != IntentClaimed {
			return fmt.Errorf("abandon requires open or claimed intent, got %q", priorState)
		}
		if priorState == IntentClaimed {
			if payload.WorkerID != intent.ClaimedBy || payload.LeaseToken != intent.LeaseToken || payload.Fence != intent.Fence {
				return errors.New("abandon claim identity does not match active lease")
			}
		} else if payload.WorkerID != "" || payload.LeaseToken != "" || payload.Fence != 0 {
			return errors.New("abandoning an open intent must not carry a lease")
		}
		intent.State = IntentReleased
		intent.HeartbeatAt = nil
		intent.ExpiresAt = nil
		intent.Reason = &payload.Reason
	default:
		return fmt.Errorf("release target %q is invalid", payload.Target)
	}
	if err := intent.Validate(); err != nil {
		return err
	}
	p.Intents[intent.ID] = intent
	return nil
}

func (p *Projection) applyIntentConcluded(event Event) error {
	if err := p.requireActiveProject("intents.conclude"); err != nil {
		return err
	}
	var payload IntentConcludedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("conclusion timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	intent, err := p.requireIntent(payload.IntentID)
	if err != nil {
		return err
	}
	if err := ValidateIntentTransition(intent.State, IntentConcluded); err != nil {
		return err
	}
	if payload.WorkerID != intent.ClaimedBy || payload.LeaseToken != intent.LeaseToken || payload.Fence != intent.Fence {
		return errors.New("conclusion claim identity does not match active lease")
	}
	if len(payload.ConclusionFacts) == 0 {
		return errors.New("conclusion requires at least one fact")
	}
	factIDs := make([]string, 0, len(payload.ConclusionFacts))
	seen := make(map[string]struct{}, len(payload.ConclusionFacts))
	for _, fact := range payload.ConclusionFacts {
		if err := fact.Validate(); err != nil {
			return err
		}
		if fact.ProjectID != event.ProjectID {
			return fmt.Errorf("conclusion fact %q belongs to %q", fact.ID, fact.ProjectID)
		}
		if _, exists := p.Facts[fact.ID]; exists {
			return fmt.Errorf("conclusion fact %q already exists", fact.ID)
		}
		if _, exists := seen[fact.ID]; exists {
			return fmt.Errorf("conclusion fact %q is duplicated", fact.ID)
		}
		if fact.CreatedAt.After(event.At) {
			return fmt.Errorf("conclusion fact %q was created after its event", fact.ID)
		}
		seen[fact.ID] = struct{}{}
		factIDs = append(factIDs, fact.ID)
	}
	for _, fact := range payload.ConclusionFacts {
		p.Facts[fact.ID] = fact
	}
	intent.State = IntentConcluded
	intent.ConcludedAt = timePtr(payload.At)
	intent.ConclusionFactIDs = factIDs
	intent.Reason = &payload.Reason
	intent.HeartbeatAt = nil
	intent.ExpiresAt = nil
	if err := intent.Validate(); err != nil {
		return err
	}
	p.Intents[intent.ID] = intent
	return nil
}

func (p *Projection) applyIntentSuperseded(event Event) error {
	if !p.HasProject || p.Project.Status != ProjectCompleted {
		return errors.New("intent supersede requires a completed project")
	}
	var payload IntentSupersededPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("supersede timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	intent, err := p.requireIntent(payload.IntentID)
	if err != nil {
		return err
	}
	if err := ValidateIntentTransition(intent.State, IntentSuperseded); err != nil {
		return err
	}
	intent.State = IntentSuperseded
	intent.Reason = &payload.Reason
	if err := intent.Validate(); err != nil {
		return err
	}
	p.Intents[intent.ID] = intent
	return nil
}

func (p *Projection) applyProjectCompleted(event Event) error {
	if err := p.requireActiveProject("projects.complete"); err != nil {
		return err
	}
	var payload ProjectCompletedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("completion timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	if strings.TrimSpace(payload.CompletionIntentID) == "" || len(payload.CitedFactIDs) == 0 {
		return errors.New("completion requires intent and cited facts")
	}
	intent, err := p.requireIntent(payload.CompletionIntentID)
	if err != nil {
		return err
	}
	if intent.Kind != IntentComplete || intent.Action != "complete" || intent.State != IntentConcluded {
		return errors.New("completion intent must be a concluded complete action")
	}
	if intent.To == nil || intent.To.Kind != ReferenceFact || intent.To.ID != p.Project.GoalFactID {
		return errors.New("completion intent target must be the project goal fact")
	}
	cited := append([]string(nil), payload.CitedFactIDs...)
	if hasDuplicateStrings(cited) {
		return errors.New("completion cited facts contain duplicates")
	}
	for _, id := range cited {
		if _, exists := p.Facts[id]; !exists {
			return fmt.Errorf("completion cites missing fact %q", id)
		}
	}
	fromFacts := make([]string, 0, len(intent.From))
	for _, ref := range intent.From {
		if ref.Kind != ReferenceFact {
			return fmt.Errorf("completion intent source %s:%s is not a fact", ref.Kind, ref.ID)
		}
		fromFacts = append(fromFacts, ref.ID)
	}
	if !sameStringSet(cited, fromFacts) {
		return errors.New("completion cited facts do not match completion intent sources")
	}
	p.Project.Status = ProjectCompleted
	p.Project.CompletionIntentID = intent.ID
	return p.Project.Validate()
}

func (p *Projection) applyProjectReopened(event Event) error {
	if !p.HasProject || p.Project.Status != ProjectCompleted {
		return errors.New("project.reopened requires completed project")
	}
	var payload ProjectReopenedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("reopen timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	feedback, err := p.requireFact(payload.FeedbackFactID)
	if err != nil {
		return err
	}
	if feedback.Kind != FactExternalFeedback {
		return fmt.Errorf("reopen feedback fact kind is %q, want external_feedback", feedback.Kind)
	}
	old, err := p.requireIntent(payload.SupersededCompletionIntentID)
	if err != nil {
		return err
	}
	if old.ID != p.Project.CompletionIntentID {
		return fmt.Errorf("reopened intent %q is not current completion intent %q", old.ID, p.Project.CompletionIntentID)
	}
	if old.State != IntentConcluded && old.State != IntentSuperseded {
		return fmt.Errorf("completion intent state %q cannot be superseded", old.State)
	}
	correction, err := p.requireIntent(payload.CorrectionIntentID)
	if err != nil {
		return err
	}
	if correction.Kind != IntentCorrection || correction.State != IntentOpen {
		return errors.New("reopen correction intent must be open and kind correction")
	}
	if !hasReference(correction.From, Reference{Kind: ReferenceFact, ID: feedback.ID}) ||
		!hasReference(correction.From, Reference{Kind: ReferenceIntent, ID: old.ID}) {
		return errors.New("correction intent must reference feedback fact and superseded completion intent")
	}
	old.State = IntentSuperseded
	old.Reason = &payload.Reason
	if err := old.Validate(); err != nil {
		return err
	}
	p.Intents[old.ID] = old
	p.Project.Status = ProjectActive
	p.Project.CompletionIntentID = ""
	p.Project.ReopenCount++
	return p.Project.Validate()
}

func (p *Projection) applyProjectStatus(event Event) error {
	if !p.HasProject {
		return errors.New("project is not initialized")
	}
	var payload ProjectStatusPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("project status timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	prior := p.Project.Status
	switch event.Type {
	case EventProjectStopped:
		if err := ValidateProjectEventTransition(prior, ProjectStopped, event.Type); err != nil {
			return err
		}
		p.Project.Status = ProjectStopped
		p.Project.CompletionIntentID = ""
		for id, intent := range p.Intents {
			if intent.State == IntentClaimed {
				intent.Fence++
				p.Intents[id] = intent
			}
		}
	case EventProjectResumed:
		if err := ValidateProjectEventTransition(prior, ProjectActive, event.Type); err != nil {
			return err
		}
		p.Project.Status = ProjectActive
		for id, intent := range p.Intents {
			if intent.State == IntentClaimed {
				intent.Fence++
				p.Intents[id] = intent
			}
		}
	case EventProjectStagnated:
		if prior != ProjectActive {
			return fmt.Errorf("project.stagnated requires active project, got %q", prior)
		}
	default:
		return fmt.Errorf("event %q is not a project status event", event.Type)
	}
	return p.Project.Validate()
}

func (p *Projection) applyHintCreated(event Event) error {
	if !p.HasProject {
		return errors.New("project is not initialized")
	}
	var payload HintCreatedPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	hint := payload.Hint
	if err := hint.Validate(); err != nil {
		return err
	}
	if hint.ProjectID != event.ProjectID {
		return fmt.Errorf("hint project %q does not match event project %q", hint.ProjectID, event.ProjectID)
	}
	if _, exists := p.Hints[hint.ID]; exists {
		return fmt.Errorf("hint %q already exists", hint.ID)
	}
	if err := ValidateHintTransition("", hint.State); err != nil {
		return err
	}
	if hint.CreatedAt.After(event.At) {
		return fmt.Errorf("hint %q was created after its event", hint.ID)
	}
	p.Hints[hint.ID] = hint
	return nil
}

func (p *Projection) applyHintWithdrawn(event Event) error {
	if !p.HasProject {
		return errors.New("project is not initialized")
	}
	var payload HintWithdrawnPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if payload.At.IsZero() || !payload.At.Equal(event.At) {
		return errors.New("hint withdrawal timestamp does not match event")
	}
	if err := requireSealedReason(payload.Reason); err != nil {
		return err
	}
	hint, err := p.requireHint(payload.HintID)
	if err != nil {
		return err
	}
	if err := ValidateHintTransition(hint.State, HintWithdrawn); err != nil {
		return err
	}
	hint.State = HintWithdrawn
	hint.WithdrawnAt = timePtr(payload.At)
	hint.Reason = &payload.Reason
	if err := hint.Validate(); err != nil {
		return err
	}
	p.Hints[hint.ID] = hint
	return nil
}

func (p *Projection) applyWorkerRegistered(event Event) error {
	if !p.HasProject {
		return errors.New("project is not initialized")
	}
	var payload WorkerRegisteredPayload
	if err := decodeEventPayload(event, &payload); err != nil {
		return err
	}
	if strings.TrimSpace(payload.WorkerID) == "" || strings.TrimSpace(payload.Kind) == "" {
		return errors.New("worker registration requires id and kind")
	}
	return nil
}

// Validate checks projection identity and referential integrity.
func (p Projection) Validate() error {
	if !p.HasProject {
		if len(p.Facts) != 0 || len(p.Intents) != 0 || len(p.Hints) != 0 || p.HeadSeq != 0 || p.HeadHash != "" {
			return errors.New("empty projection contains data")
		}
		return nil
	}
	if err := p.Project.Validate(); err != nil {
		return err
	}
	if p.HeadSeq == 0 || !ValidChainHash(p.HeadHash) {
		return errors.New("projection head is missing")
	}
	for id, fact := range p.Facts {
		if id != fact.ID {
			return fmt.Errorf("fact map key %q does not match id %q", id, fact.ID)
		}
		if err := fact.Validate(); err != nil {
			return err
		}
		if fact.ProjectID != p.Project.ID {
			return fmt.Errorf("fact %q belongs to foreign project %q", id, fact.ProjectID)
		}
	}
	if _, ok := p.Facts[p.Project.OriginFactID]; !ok {
		return errors.New("project origin fact is missing")
	}
	if _, ok := p.Facts[p.Project.GoalFactID]; !ok {
		return errors.New("project goal fact is missing")
	}
	if p.Project.Status == ProjectCompleted {
		completion, ok := p.Intents[p.Project.CompletionIntentID]
		if !ok || (completion.State != IntentConcluded && completion.State != IntentSuperseded) {
			// Superseded is a transient replay state inside the atomic reopen
			// command, before project.reopened returns the Project to active.
			return errors.New("completed project completion intent is missing or not concluded")
		}
	}
	for id, intent := range p.Intents {
		if id != intent.ID {
			return fmt.Errorf("intent map key %q does not match id %q", id, intent.ID)
		}
		if err := intent.Validate(); err != nil {
			return err
		}
		if intent.ProjectID != p.Project.ID {
			return fmt.Errorf("intent %q belongs to foreign project %q", id, intent.ProjectID)
		}
		for _, ref := range intent.From {
			if err := p.requireReference(ref); err != nil {
				return fmt.Errorf("intent %q: %w", id, err)
			}
		}
		if intent.To != nil {
			if err := p.requireReference(*intent.To); err != nil {
				return fmt.Errorf("intent %q: %w", id, err)
			}
		}
		for _, factID := range intent.ConclusionFactIDs {
			if _, ok := p.Facts[factID]; !ok {
				return fmt.Errorf("intent %q references missing conclusion fact %q", id, factID)
			}
		}
	}
	for id, hint := range p.Hints {
		if id != hint.ID {
			return fmt.Errorf("hint map key %q does not match id %q", id, hint.ID)
		}
		if err := hint.Validate(); err != nil {
			return err
		}
		if hint.ProjectID != p.Project.ID {
			return fmt.Errorf("hint %q belongs to foreign project %q", id, hint.ProjectID)
		}
	}
	return nil
}

// Digest returns a deterministic digest of the complete projection.
func (p Projection) Digest() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	data, err := canonicalJSON(p)
	if err != nil {
		return "", fmt.Errorf("encode projection: %w", err)
	}
	return hashBytes(data), nil
}

// FactIDs returns fact ids in deterministic order.
func (p Projection) FactIDs() []string {
	ids := make([]string, 0, len(p.Facts))
	for id := range p.Facts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// IntentIDs returns intent ids in deterministic order.
func (p Projection) IntentIDs() []string {
	ids := make([]string, 0, len(p.Intents))
	for id := range p.Intents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// HintIDs returns hint ids in deterministic order.
func (p Projection) HintIDs() []string {
	ids := make([]string, 0, len(p.Hints))
	for id := range p.Hints {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func decodeEventPayload(event Event, out any) error {
	if err := json.Unmarshal(event.Payload, out); err != nil {
		return fmt.Errorf("decode %s payload: %w", event.Type, err)
	}
	return nil
}

func (p Projection) requireActiveProject(operation string) error {
	if !p.HasProject {
		return fmt.Errorf("%s requires initialized project", operation)
	}
	if p.Project.Status != ProjectActive {
		return fmt.Errorf("%s requires active project, got %q", operation, p.Project.Status)
	}
	return nil
}

func (p Projection) requireFact(id string) (Fact, error) {
	fact, ok := p.Facts[id]
	if !ok {
		return Fact{}, fmt.Errorf("fact %q not found", id)
	}
	return fact, nil
}

func (p Projection) requireIntent(id string) (Intent, error) {
	intent, ok := p.Intents[id]
	if !ok {
		return Intent{}, fmt.Errorf("intent %q not found", id)
	}
	return intent, nil
}

func (p Projection) requireHint(id string) (Hint, error) {
	hint, ok := p.Hints[id]
	if !ok {
		return Hint{}, fmt.Errorf("hint %q not found", id)
	}
	return hint, nil
}

func (p Projection) requireReference(ref Reference) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	switch ref.Kind {
	case ReferenceFact:
		_, err := p.requireFact(ref.ID)
		return err
	case ReferenceIntent:
		_, err := p.requireIntent(ref.ID)
		return err
	default:
		return fmt.Errorf("unknown reference kind %q", ref.Kind)
	}
}

func requireSealedReason(reason SealedText) error {
	if reason.IsZero() || strings.TrimSpace(reason.String()) == "" {
		return errors.New("sealed reason is required")
	}
	return nil
}

func timePtr(value time.Time) *time.Time {
	value = value.UTC().Round(0)
	return &value
}

func hasReference(refs []Reference, want Reference) bool {
	for _, ref := range refs {
		if ref == want {
			return true
		}
	}
	return false
}

func hasDuplicateStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	l := append([]string(nil), left...)
	r := append([]string(nil), right...)
	sort.Strings(l)
	sort.Strings(r)
	for i := range l {
		if l[i] != r[i] {
			return false
		}
	}
	return true
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
