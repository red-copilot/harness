package protocol

import (
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
)

// Event is the v6 wire event envelope. Its payload is an event-specific DTO;
// consumers must decode it according to Type and SchemaVersion.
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

// Validate checks the event envelope.
func (e Event) Validate() error {
	if err := ValidateComponent("event.project_id", e.ProjectID); err != nil {
		return err
	}
	if e.Seq == 0 {
		return fmt.Errorf("event.seq must be positive")
	}
	if !e.Type.Valid() {
		return fmt.Errorf("unknown event type %q", e.Type)
	}
	if e.SchemaVersion != SchemaVersion {
		return fmt.Errorf("event schema_version %d is unsupported (want %d)", e.SchemaVersion, SchemaVersion)
	}
	if e.At.IsZero() {
		return fmt.Errorf("event.at is required")
	}
	if err := ValidateComponent("event.command_id", e.CommandID); err != nil {
		return err
	}
	if err := ValidateComponent("event.actor", e.Actor); err != nil {
		return err
	}
	if len(e.Payload) == 0 || !json.Valid(e.Payload) {
		return fmt.Errorf("event.payload must be valid JSON")
	}
	if !domain.ValidChainHash(e.PrevHash) || !domain.ValidChainHash(e.Hash) {
		return fmt.Errorf("event hashes must be sha256 values")
	}
	return nil
}

// ToDomain converts a wire event to the canonical core value.
func (e Event) ToDomain() (domain.Event, error) {
	if err := e.Validate(); err != nil {
		return domain.Event{}, err
	}
	typ, ok := e.Type.domain()
	if !ok {
		return domain.Event{}, fmt.Errorf("event type %q has no core mapping", e.Type)
	}
	event := domain.Event{
		ProjectID: e.ProjectID, Seq: e.Seq, Type: typ,
		SchemaVersion: e.SchemaVersion, At: e.At.UTC().Round(0),
		CommandID: e.CommandID, Actor: e.Actor,
		Payload:  append(json.RawMessage(nil), e.Payload...),
		PrevHash: e.PrevHash, Hash: e.Hash,
	}
	if err := event.Validate(); err != nil {
		return domain.Event{}, err
	}
	return event, nil
}

// EventFromDomain converts a core event to its wire representation.
func EventFromDomain(event domain.Event) (Event, error) {
	if err := event.Validate(); err != nil {
		return Event{}, err
	}
	typ, ok := eventTypeFromDomain(event.Type)
	if !ok {
		return Event{}, fmt.Errorf("core event type %q has no protocol mapping", event.Type)
	}
	return Event{
		ProjectID: event.ProjectID, Seq: event.Seq, Type: typ,
		SchemaVersion: event.SchemaVersion, At: event.At.UTC().Round(0),
		CommandID: event.CommandID, Actor: event.Actor,
		Payload:  append(json.RawMessage(nil), event.Payload...),
		PrevHash: event.PrevHash, Hash: event.Hash,
	}, nil
}

// EventPage is an event-list cursor response.
type EventPage struct {
	Events    []Event `json:"events"`
	NextAfter uint64  `json:"next_after,omitempty"`
}

// Validate checks event page continuity of carried events.
func (p EventPage) Validate() error {
	for i, event := range p.Events {
		if err := event.Validate(); err != nil {
			return fmt.Errorf("events[%d]: %w", i, err)
		}
		if i > 0 && event.Seq != p.Events[i-1].Seq+1 {
			return fmt.Errorf("events[%d] seq %d does not follow %d", i, event.Seq, p.Events[i-1].Seq)
		}
	}
	return nil
}

func (t EventType) domain() (domain.EventType, bool) {
	switch t {
	case EventProjectCreated:
		return domain.EventProjectCreated, true
	case EventProjectCompleted:
		return domain.EventProjectCompleted, true
	case EventProjectReopened:
		return domain.EventProjectReopened, true
	case EventProjectStopped:
		return domain.EventProjectStopped, true
	case EventProjectResumed:
		return domain.EventProjectResumed, true
	case EventProjectStagnated:
		return domain.EventProjectStagnated, true
	case EventFactCreated:
		return domain.EventFactCreated, true
	case EventIntentCreated:
		return domain.EventIntentCreated, true
	case EventIntentClaimed:
		return domain.EventIntentClaimed, true
	case EventIntentReleased:
		return domain.EventIntentReleased, true
	case EventIntentConcluded:
		return domain.EventIntentConcluded, true
	case EventIntentSuperseded:
		return domain.EventIntentSuperseded, true
	case EventHintCreated:
		return domain.EventHintCreated, true
	case EventHintWithdrawn:
		return domain.EventHintWithdrawn, true
	case EventWorkerRegistered:
		return domain.EventWorkerRegistered, true
	default:
		return "", false
	}
}

func eventTypeFromDomain(t domain.EventType) (EventType, bool) {
	for _, candidate := range EventTypes() {
		if mapped, ok := candidate.domain(); ok && mapped == t {
			return candidate, true
		}
	}
	return "", false
}
