package v6

import (
	"fmt"
	"strings"
)

// ValidateProjectTransition checks transitions without their cause. The
// cause-aware validator below must be used at event application boundaries.
func ValidateProjectTransition(from, to ProjectStatus) error {
	if from != "" && !validProjectStatus(from) {
		return fmt.Errorf("unknown project state %q", from)
	}
	if !validProjectStatus(to) {
		return fmt.Errorf("unknown project state %q", to)
	}
	switch from {
	case "":
		if to == ProjectActive {
			return nil
		}
	case ProjectActive:
		if to == ProjectCompleted || to == ProjectStopped {
			return nil
		}
	case ProjectCompleted:
		if to == ProjectActive || to == ProjectStopped {
			return nil
		}
	case ProjectStopped:
		if to == ProjectActive {
			return nil
		}
	}
	return fmt.Errorf("invalid project transition %q -> %q", from, to)
}

// ValidateProjectEventTransition checks a status transition together with the
// event that causes it. In particular, completed -> active is only legal for
// project.reopened, never for project.resumed.
func ValidateProjectEventTransition(from, to ProjectStatus, typ EventType) error {
	if err := ValidateProjectTransition(from, to); err != nil {
		return err
	}
	switch typ {
	case EventProjectCreated:
		if from != "" || to != ProjectActive {
			return fmt.Errorf("project.created must create active state, got %q -> %q", from, to)
		}
	case EventProjectCompleted:
		if from != ProjectActive || to != ProjectCompleted {
			return fmt.Errorf("project.completed requires active -> completed, got %q -> %q", from, to)
		}
	case EventProjectStopped:
		if (from != ProjectActive && from != ProjectCompleted) || to != ProjectStopped {
			return fmt.Errorf("project.stopped requires active|completed -> stopped, got %q -> %q", from, to)
		}
	case EventProjectResumed:
		if from != ProjectStopped || to != ProjectActive {
			return fmt.Errorf("project.resumed requires stopped -> active, got %q -> %q", from, to)
		}
	case EventProjectReopened:
		if from != ProjectCompleted || to != ProjectActive {
			return fmt.Errorf("project.reopened requires completed -> active, got %q -> %q", from, to)
		}
	default:
		return fmt.Errorf("event %q is not a project status transition", typ)
	}
	return nil
}

// ValidateIntentTransition enforces the claim/release/abandon/conclude/
// supersede lifecycle. An empty from-state means creation.
func ValidateIntentTransition(from, to IntentState) error {
	if from != "" && !validIntentState(from) {
		return fmt.Errorf("unknown intent state %q", from)
	}
	if !validIntentState(to) {
		return fmt.Errorf("unknown intent state %q", to)
	}
	switch from {
	case "":
		if to == IntentOpen {
			return nil
		}
	case IntentOpen:
		if to == IntentClaimed || to == IntentReleased {
			return nil
		}
	case IntentClaimed:
		if to == IntentOpen || to == IntentConcluded || to == IntentReleased {
			return nil
		}
	case IntentConcluded:
		if to == IntentSuperseded {
			return nil
		}
	case IntentReleased, IntentSuperseded:
		return fmt.Errorf("intent state %q is terminal", from)
	}
	return fmt.Errorf("invalid intent transition %q -> %q", from, to)
}

// ValidateHintTransition enforces hint creation and withdrawal.
func ValidateHintTransition(from, to HintState) error {
	if from != "" && !validHintState(from) {
		return fmt.Errorf("unknown hint state %q", from)
	}
	if !validHintState(to) {
		return fmt.Errorf("unknown hint state %q", to)
	}
	switch from {
	case "":
		if to == HintActive {
			return nil
		}
	case HintActive:
		if to == HintWithdrawn {
			return nil
		}
	case HintWithdrawn:
		return fmt.Errorf("hint state %q is terminal", from)
	}
	return fmt.Errorf("invalid hint transition %q -> %q", from, to)
}

// IsTerminalIntent reports whether the intent direction cannot be acted on
// again. Superseded history remains immutable.
func IsTerminalIntent(state IntentState) bool {
	return state == IntentReleased || state == IntentSuperseded
}

// ValidateEventPayloadCompatibility validates the status-independent fields of
// a sealed event type. Full payload validation is performed by Projection.Apply.
func ValidateEventPayloadCompatibility(typ EventType) error {
	if strings.TrimSpace(string(typ)) == "" {
		return fmt.Errorf("event type is required")
	}
	if !KnownEventType(typ) {
		return fmt.Errorf("unknown event type %q", typ)
	}
	return nil
}
