"""Lifecycle transition validators, ported from ``core/v6/state.go``."""

from __future__ import annotations

from .errors import UnknownEventType, ValidationError
from .types import (
    HintActive,
    HintWithdrawn,
    IntentClaimed,
    IntentConcluded,
    IntentOpen,
    IntentReleased,
    IntentSuperseded,
    ProjectActive,
    ProjectCompleted,
    ProjectStopped,
    valid_hint_state,
    valid_intent_state,
    valid_project_status,
)


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


def ValidateProjectTransition(from_state: str, to_state: str) -> None:  # noqa: N802
    if from_state != "" and not valid_project_status(from_state):
        raise ValidationError(f"unknown project state {from_state!r}")
    if not valid_project_status(to_state):
        raise ValidationError(f"unknown project state {to_state!r}")
    if from_state == "":
        if to_state == ProjectActive:
            return
    elif from_state == ProjectActive:
        if to_state in (ProjectCompleted, ProjectStopped):
            return
    elif from_state == ProjectCompleted:
        if to_state in (ProjectActive, ProjectStopped):
            return
    elif from_state == ProjectStopped:
        if to_state == ProjectActive:
            return
    raise ValidationError(f"invalid project transition {from_state!r} -> {to_state!r}")


def ValidateProjectEventTransition(from_state: str, to_state: str, typ: str) -> None:  # noqa: N802
    from .event import (
        EventProjectCompleted,
        EventProjectCreated,
        EventProjectReopened,
        EventProjectResumed,
        EventProjectStopped,
    )

    ValidateProjectTransition(from_state, to_state)
    if typ == EventProjectCreated:
        if from_state != "" or to_state != ProjectActive:
            raise ValidationError(
                f"project.created must create active state, got {from_state!r} -> {to_state!r}"
            )
    elif typ == EventProjectCompleted:
        if from_state != ProjectActive or to_state != ProjectCompleted:
            raise ValidationError(
                f"project.completed requires active -> completed, got {from_state!r} -> {to_state!r}"
            )
    elif typ == EventProjectStopped:
        if (from_state not in (ProjectActive, ProjectCompleted)) or to_state != ProjectStopped:
            raise ValidationError(
                f"project.stopped requires active|completed -> stopped, got {from_state!r} -> {to_state!r}"
            )
    elif typ == EventProjectResumed:
        if from_state != ProjectStopped or to_state != ProjectActive:
            raise ValidationError(
                f"project.resumed requires stopped -> active, got {from_state!r} -> {to_state!r}"
            )
    elif typ == EventProjectReopened:
        if from_state != ProjectCompleted or to_state != ProjectActive:
            raise ValidationError(
                f"project.reopened requires completed -> active, got {from_state!r} -> {to_state!r}"
            )
    else:
        raise UnknownEventType(f"event {typ!r} is not a project status transition")


def ValidateIntentTransition(from_state: str, to_state: str) -> None:  # noqa: N802
    if from_state != "" and not valid_intent_state(from_state):
        raise ValidationError(f"unknown intent state {from_state!r}")
    if not valid_intent_state(to_state):
        raise ValidationError(f"unknown intent state {to_state!r}")
    if from_state == "":
        if to_state == IntentOpen:
            return
    elif from_state == IntentOpen:
        if to_state in (IntentClaimed, IntentReleased):
            return
    elif from_state == IntentClaimed:
        if to_state in (IntentOpen, IntentConcluded, IntentReleased):
            return
    elif from_state == IntentConcluded:
        if to_state == IntentSuperseded:
            return
    elif from_state in (IntentReleased, IntentSuperseded):
        raise ValidationError(f"intent state {from_state!r} is terminal")
    raise ValidationError(f"invalid intent transition {from_state!r} -> {to_state!r}")


def ValidateHintTransition(from_state: str, to_state: str) -> None:  # noqa: N802
    if from_state != "" and not valid_hint_state(from_state):
        raise ValidationError(f"unknown hint state {from_state!r}")
    if not valid_hint_state(to_state):
        raise ValidationError(f"unknown hint state {to_state!r}")
    if from_state == "":
        if to_state == HintActive:
            return
    elif from_state == HintActive:
        if to_state == HintWithdrawn:
            return
    elif from_state == HintWithdrawn:
        raise ValidationError(f"hint state {from_state!r} is terminal")
    raise ValidationError(f"invalid hint transition {from_state!r} -> {to_state!r}")


def IsTerminalIntent(state: str) -> bool:  # noqa: N802
    return state in (IntentReleased, IntentSuperseded)


def ValidateEventPayloadCompatibility(typ: str) -> None:  # noqa: N802
    from .event import KnownEventType

    if _blank(typ):
        raise ValidationError("event type is required")
    if not KnownEventType(typ):
        raise UnknownEventType(f"unknown event type {typ!r}")
