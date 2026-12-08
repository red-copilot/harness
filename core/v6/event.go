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

// EventType is the append-only audit vocabulary for a v6 Project.
type EventType string

const (
	EventProjectCreated   EventType = "project.created"
	EventProjectCompleted EventType = "project.completed"
	EventProjectReopened  EventType = "project.reopened"
	EventProjectStopped   EventType = "project.stopped"
	EventProjectResumed   EventType = "project.resumed"
	EventProjectStagnated EventType = "project.stagnated"
	EventFactCreated      EventType = "fact.created"
	EventIntentCreated    EventType = "intent.created"
	EventIntentClaimed    EventType = "intent.claimed"
	EventIntentReleased   EventType = "intent.released"
	EventIntentConcluded  EventType = "intent.concluded"
	EventIntentSuperseded EventType = "intent.superseded"
	EventHintCreated      EventType = "hint.created"
	EventHintWithdrawn    EventType = "hint.withdrawn"
	EventWorkerRegistered EventType = "worker.registered"
)

// EventTypes returns the complete v6 event vocabulary in deterministic order.
func EventTypes() []EventType {
	return []EventType{
		EventFactCreated,
		EventHintCreated,
		EventHintWithdrawn,
		EventIntentClaimed,
		EventIntentConcluded,
		EventIntentCreated,
		EventIntentReleased,
		EventIntentSuperseded,
		EventProjectCompleted,
		EventProjectCreated,
		EventProjectReopened,
		EventProjectResumed,
		EventProjectStagnated,
		EventProjectStopped,
		EventWorkerRegistered,
	}
}

// KnownEventType reports whether typ is part of the v6 wire/audit vocabulary.
func KnownEventType(typ EventType) bool {
	for _, candidate := range EventTypes() {
		if candidate == typ {
			return true
		}
	}
	return false
}

// Event payloads. Payload values are sealed before an Event is constructed.
type (
	ProjectCreatedPayload struct {
		Project    Project `json:"project"`
		OriginFact Fact    `json:"origin_fact"`
		GoalFact   Fact    `json:"goal_fact"`
	}
	FactCreatedPayload struct {
		Fact Fact `json:"fact"`
	}
	IntentCreatedPayload struct {
		Intent Intent `json:"intent"`
		// Rationale is the proposer's recorded justification. It is audit metadata,
		// not part of the projected Intent, so it cannot affect scheduling.
		Rationale string `json:"rationale,omitempty"`
	}
	IntentClaimedPayload struct {
		IntentID   string    `json:"intent_id"`
		WorkerID   string    `json:"worker_id"`
		LeaseToken string    `json:"lease_token"`
		Fence      uint64    `json:"fence"`
		ClaimedAt  time.Time `json:"claimed_at"`
		ExpiresAt  time.Time `json:"expires_at"`
	}
	IntentReleasedPayload struct {
		IntentID   string      `json:"intent_id"`
		Target     IntentState `json:"target"`
		WorkerID   string      `json:"worker_id,omitempty"`
		LeaseToken string      `json:"lease_token,omitempty"`
		Fence      uint64      `json:"fence,omitempty"`
		Reason     SealedText  `json:"reason"`
		At         time.Time   `json:"at"`
		// System marks an operational requeue (crash recovery) rather than a
		// failed attempt. Only failed attempts consume the P13 retry budget.
		System bool `json:"system,omitempty"`
	}
	IntentConcludedPayload struct {
		IntentID        string     `json:"intent_id"`
		WorkerID        string     `json:"worker_id"`
		LeaseToken      string     `json:"lease_token"`
		Fence           uint64     `json:"fence"`
		ConclusionFacts []Fact     `json:"conclusion_facts"`
		Reason          SealedText `json:"reason"`
		At              time.Time  `json:"at"`
	}
	IntentSupersededPayload struct {
		IntentID string     `json:"intent_id"`
		Reason   SealedText `json:"reason"`
		At       time.Time  `json:"at"`
	}
	ProjectCompletedPayload struct {
		CompletionIntentID string     `json:"completion_intent_id"`
		CitedFactIDs       []string   `json:"cited_facts"`
		Reason             SealedText `json:"reason"`
		At                 time.Time  `json:"at"`
	}
	ProjectReopenedPayload struct {
		FeedbackFactID               string     `json:"feedback_fact"`
		SupersededCompletionIntentID string     `json:"superseded_completion_intent"`
		CorrectionIntentID           string     `json:"correction_intent"`
		Reason                       SealedText `json:"reason"`
		At                           time.Time  `json:"at"`
	}
	ProjectStatusPayload struct {
		Reason SealedText `json:"reason"`
		At     time.Time  `json:"at"`
	}
	HintCreatedPayload struct {
		Hint Hint `json:"hint"`
	}
	HintWithdrawnPayload struct {
		HintID string     `json:"hint_id"`
		Reason SealedText `json:"reason"`
		At     time.Time  `json:"at"`
	}
	WorkerRegisteredPayload struct {
		WorkerID     string   `json:"worker_id"`
		Kind         string   `json:"kind"`
		Capabilities []string `json:"capabilities,omitempty"`
	}
)

// Event is one immutable per-project audit record.
type Event struct {
	ProjectID     string          `json:"project_id"`
	Seq           uint64          `json:"seq"`
	Type          EventType       `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	At            time.Time       `json:"at"`
	CommandID     string          `json:"command_id"`
	Actor         string          `json:"actor"`
	Payload       json.RawMessage `json:"payload"`
	PrevHash      string          `json:"prev_hash"`
	Hash          string          `json:"hash"`
}

type eventHashInput struct {
	ProjectID     string          `json:"project_id"`
	Seq           uint64          `json:"seq"`
	Type          EventType       `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	At            string          `json:"at"`
	CommandID     string          `json:"command_id"`
	Actor         string          `json:"actor"`
	Payload       json.RawMessage `json:"payload"`
	PrevHash      string          `json:"prev_hash"`
}

// NewEvent validates and canonicalizes a payload and seals its chain hash.
func NewEvent(projectID string, seq uint64, typ EventType, at time.Time, commandID, actor string, payload any, prevHash string) (Event, error) {
	if strings.TrimSpace(projectID) == "" {
		return Event{}, errors.New("event project_id is required")
	}
	if seq == 0 {
		return Event{}, errors.New("event seq must be at least 1")
	}
	if err := ValidateEventPayloadCompatibility(typ); err != nil {
		return Event{}, err
	}
	if at.IsZero() {
		return Event{}, errors.New("event time is required")
	}
	if strings.TrimSpace(commandID) == "" || strings.TrimSpace(actor) == "" {
		return Event{}, errors.New("event command_id and actor are required")
	}
	if !ValidChainHash(prevHash) {
		return Event{}, fmt.Errorf("event prev_hash %q is not a sha256 hash", prevHash)
	}
	data, err := canonicalJSON(payload)
	if err != nil {
		return Event{}, fmt.Errorf("encode event payload: %w", err)
	}
	if !json.Valid(data) {
		return Event{}, errors.New("event payload is not valid JSON")
	}
	event := Event{
		ProjectID: strings.TrimSpace(projectID), Seq: seq, Type: typ,
		SchemaVersion: SchemaVersion, At: at.UTC().Round(0), CommandID: strings.TrimSpace(commandID),
		Actor: strings.TrimSpace(actor), Payload: data, PrevHash: prevHash,
	}
	hash, err := ComputeEventHash(event)
	if err != nil {
		return Event{}, err
	}
	event.Hash = hash
	return event, nil
}

// ComputeEventHash computes the SHA-256 of the canonical event envelope,
// excluding the stored Hash field itself.
func ComputeEventHash(event Event) (string, error) {
	if !ValidChainHash(event.PrevHash) {
		return "", fmt.Errorf("event prev_hash %q is not a sha256 hash", event.PrevHash)
	}
	if !json.Valid(event.Payload) {
		return "", errors.New("event payload is not valid JSON")
	}
	input, err := canonicalJSON(eventHashInput{
		ProjectID: event.ProjectID, Seq: event.Seq, Type: event.Type,
		SchemaVersion: event.SchemaVersion, At: event.At.UTC().Format(time.RFC3339Nano),
		CommandID: event.CommandID, Actor: event.Actor, Payload: event.Payload,
		PrevHash: event.PrevHash,
	})
	if err != nil {
		return "", fmt.Errorf("encode event hash input: %w", err)
	}
	sum := sha256.Sum256(input)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Validate checks event shape without an expected chain predecessor.
func (e Event) Validate() error {
	if strings.TrimSpace(e.ProjectID) == "" || e.Seq == 0 {
		return errors.New("event project_id and seq are required")
	}
	if err := ValidateEventPayloadCompatibility(e.Type); err != nil {
		return err
	}
	if e.SchemaVersion != SchemaVersion {
		return fmt.Errorf("event schema_version %d is unsupported (want %d)", e.SchemaVersion, SchemaVersion)
	}
	if e.At.IsZero() || strings.TrimSpace(e.CommandID) == "" || strings.TrimSpace(e.Actor) == "" {
		return errors.New("event time, command_id and actor are required")
	}
	if !json.Valid(e.Payload) {
		return errors.New("event payload is not valid JSON")
	}
	if !ValidChainHash(e.PrevHash) || !ValidChainHash(e.Hash) {
		return errors.New("event hashes must be sha256 values")
	}
	return nil
}

// VerifyEventChain checks genesis, continuity, payload validity, and every
// recomputed hash. Any missing or modified event is fail-closed.
func VerifyEventChain(genesisHash string, events []Event) error {
	if !ValidChainHash(genesisHash) {
		return fmt.Errorf("genesis hash %q is invalid", genesisHash)
	}
	prev := genesisHash
	for i, event := range events {
		if err := event.Validate(); err != nil {
			return fmt.Errorf("event seq %d: %w", event.Seq, err)
		}
		wantSeq := uint64(i + 1)
		if event.Seq != wantSeq {
			return fmt.Errorf("event %d has seq %d, want %d", i, event.Seq, wantSeq)
		}
		if event.PrevHash != prev {
			return fmt.Errorf("event seq %d prev_hash %s does not match %s", event.Seq, event.PrevHash, prev)
		}
		hash, err := ComputeEventHash(event)
		if err != nil {
			return fmt.Errorf("event seq %d: %w", event.Seq, err)
		}
		if event.Hash != hash {
			return fmt.Errorf("event seq %d hash %s does not match recomputed %s", event.Seq, event.Hash, hash)
		}
		prev = event.Hash
	}
	return nil
}

// VerifyProjectChain derives the genesis hash from the project.created payload
// and verifies the complete per-project chain.
func VerifyProjectChain(events []Event) error {
	if len(events) == 0 {
		return errors.New("project event chain is empty")
	}
	if events[0].Type != EventProjectCreated {
		return fmt.Errorf("project chain starts with %q, want %q", events[0].Type, EventProjectCreated)
	}
	var created ProjectCreatedPayload
	if err := json.Unmarshal(events[0].Payload, &created); err != nil {
		return fmt.Errorf("decode project.created payload: %w", err)
	}
	if err := created.Project.Pack.Validate(); err != nil {
		return fmt.Errorf("project.created pack: %w", err)
	}
	if created.Project.Pack.Digest != events[0].PrevHash {
		return fmt.Errorf("project.created prev_hash %s does not match pack digest %s", events[0].PrevHash, created.Project.Pack.Digest)
	}
	return VerifyEventChain(created.Project.Pack.Digest, events)
}

// ValidChainHash reports whether value is a lowercase sha256-prefixed digest.
func ValidChainHash(value string) bool {
	const prefix = "sha256:"
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	raw := strings.TrimPrefix(value, prefix)
	if len(raw) != sha256.Size*2 {
		return false
	}
	for _, ch := range raw {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}
