package protocol

import (
	"fmt"
	"strings"

	domain "github.com/red-copilot/harness/core/v6"
)

// SchemaVersion is the additive wire/event schema generation exposed by /v1.
const SchemaVersion = domain.SchemaVersion

// Role is the authenticated deployment role. Roles are intentionally separate:
// an admin is not an implicit worker and a worker can never complete a Project.
type Role string

const (
	RoleRead     Role = "read"
	RoleWorker   Role = "worker"
	RolePlanner  Role = "planner"
	RoleConsumer Role = "consumer"
	RoleAdmin    Role = "admin"
)

// Valid reports whether role is known.
func (r Role) Valid() bool {
	switch r {
	case RoleRead, RoleWorker, RolePlanner, RoleConsumer, RoleAdmin:
		return true
	default:
		return false
	}
}

// CommandType is the complete v6 command vocabulary.
type CommandType string

const (
	CommandProjectCreate   CommandType = "projects.create"
	CommandProjectStop     CommandType = "projects.stop"
	CommandProjectResume   CommandType = "projects.resume"
	CommandProjectComplete CommandType = "projects.complete"
	CommandProjectReopen   CommandType = "projects.reopen"
	CommandProjectStagnate CommandType = "projects.stagnate"
	CommandFactCreate      CommandType = "facts.create"
	CommandHintCreate      CommandType = "hints.create"
	CommandIntentAbandon   CommandType = "intents.abandon"
	CommandIntentCreate    CommandType = "intents.create"
	CommandIntentPropose   CommandType = "intents.propose"
	CommandIntentClaim     CommandType = "intents.claim"
	CommandIntentHeartbeat CommandType = "intents.heartbeat"
	CommandIntentRelease   CommandType = "intents.release"
	CommandIntentConclude  CommandType = "intents.conclude"
	CommandIntentReap      CommandType = "intents.reap"
	CommandWorkerRegister  CommandType = "workers.register"
	CommandVerify          CommandType = "verify"
	CommandExport          CommandType = "export"
	CommandSnapshot        CommandType = "snapshot"
)

// CommandTypes returns the command vocabulary in deterministic order.
func CommandTypes() []CommandType {
	return []CommandType{
		CommandExport,
		CommandFactCreate,
		CommandHintCreate,
		CommandIntentAbandon,
		CommandIntentClaim,
		CommandIntentConclude,
		CommandIntentCreate,
		CommandIntentHeartbeat,
		CommandIntentPropose,
		CommandIntentReap,
		CommandIntentRelease,
		CommandProjectComplete,
		CommandProjectCreate,
		CommandProjectReopen,
		CommandProjectResume,
		CommandProjectStagnate,
		CommandProjectStop,
		CommandSnapshot,
		CommandVerify,
		CommandWorkerRegister,
	}
}

// Valid reports whether typ is known.
func (t CommandType) Valid() bool {
	for _, candidate := range CommandTypes() {
		if candidate == t {
			return true
		}
	}
	return false
}

// EventType is the wire event vocabulary. It mirrors core/v6 without exposing
// storage or projection internals.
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

// EventTypes returns the wire event vocabulary in deterministic order.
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

// Valid reports whether typ is known.
func (t EventType) Valid() bool {
	for _, candidate := range EventTypes() {
		if candidate == t {
			return true
		}
	}
	return false
}

// ErrorCode is the stable wire error vocabulary.
type ErrorCode string

const (
	ErrorInvalidArgument  ErrorCode = "invalid_argument"
	ErrorForbidden        ErrorCode = "forbidden"
	ErrorNotFound         ErrorCode = "not_found"
	ErrorConflict         ErrorCode = "conflict"
	ErrorStaleFence       ErrorCode = "stale_fence"
	ErrorStaleRevision    ErrorCode = "stale_revision"
	ErrorIdempotentReplay ErrorCode = "idempotent_replay"
	ErrorChainInvalid     ErrorCode = "chain_invalid"
	ErrorInternal         ErrorCode = "internal"
)

// ErrorCodes returns the error vocabulary in deterministic order.
func ErrorCodes() []ErrorCode {
	return []ErrorCode{
		ErrorChainInvalid,
		ErrorConflict,
		ErrorForbidden,
		ErrorIdempotentReplay,
		ErrorInternal,
		ErrorInvalidArgument,
		ErrorNotFound,
		ErrorStaleFence,
		ErrorStaleRevision,
	}
}

// Valid reports whether code is known.
func (c ErrorCode) Valid() bool {
	for _, candidate := range ErrorCodes() {
		if candidate == c {
			return true
		}
	}
	return false
}

// ValidateComponent checks a non-empty protocol identifier/string.
func ValidateComponent(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return nil
}
