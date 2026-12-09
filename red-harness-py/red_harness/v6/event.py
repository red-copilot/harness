"""Per-project append-only event chain, ported from ``core/v6/event.go``."""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from ..core import sha256_hex
from .errors import ChainError, SchemaVersionError, ValidationError
from .sealed import (
    SealedText,
    canonical_json,
    is_zero_time,
    rfc3339nano,
    _utc,
    from_json,
)
from .state import ValidateEventPayloadCompatibility
from .types import (
    Fact,
    Hint,
    Intent,
    Project,
    SchemaVersion,
)


EventProjectCreated = "project.created"
EventProjectCompleted = "project.completed"
EventProjectReopened = "project.reopened"
EventProjectStopped = "project.stopped"
EventProjectResumed = "project.resumed"
EventProjectStagnated = "project.stagnated"
EventFactCreated = "fact.created"
EventIntentCreated = "intent.created"
EventIntentClaimed = "intent.claimed"
EventIntentReleased = "intent.released"
EventIntentConcluded = "intent.concluded"
EventIntentSuperseded = "intent.superseded"
EventHintCreated = "hint.created"
EventHintWithdrawn = "hint.withdrawn"
EventWorkerRegistered = "worker.registered"


def EventTypes() -> list[str]:  # noqa: N802 - mirrors the Go function
    """The complete v6 event vocabulary in deterministic order."""
    return [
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
    ]


def KnownEventType(typ: str) -> bool:  # noqa: N802
    return typ in EventTypes()


# --- payloads -----------------------------------------------------------------


@dataclass
class ProjectCreatedPayload:
    project: Project = field(default_factory=Project)
    origin_fact: Fact = field(default_factory=Fact)
    goal_fact: Fact = field(default_factory=Fact)


@dataclass
class FactCreatedPayload:
    fact: Fact = field(default_factory=Fact)


@dataclass
class IntentCreatedPayload:
    intent: Intent = field(default_factory=Intent)
    rationale: str = field(default="", metadata={"omitempty": True})


@dataclass
class IntentClaimedPayload:
    intent_id: str = ""
    worker_id: str = ""
    lease_token: str = ""
    fence: int = 0
    claimed_at: Optional[datetime] = None
    expires_at: Optional[datetime] = None


@dataclass
class IntentReleasedPayload:
    intent_id: str = ""
    target: str = ""
    worker_id: str = field(default="", metadata={"omitempty": True})
    lease_token: str = field(default="", metadata={"omitempty": True})
    fence: int = field(default=0, metadata={"omitempty": True})
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None
    system: bool = field(default=False, metadata={"omitempty": True})


@dataclass
class IntentConcludedPayload:
    intent_id: str = ""
    worker_id: str = ""
    lease_token: str = ""
    fence: int = 0
    conclusion_facts: list[Fact] = field(default_factory=list)
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class IntentSupersededPayload:
    intent_id: str = ""
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class ProjectCompletedPayload:
    completion_intent_id: str = ""
    cited_facts: list[str] = field(default_factory=list)
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class ProjectReopenedPayload:
    feedback_fact: str = ""
    superseded_completion_intent: str = ""
    correction_intent: str = ""
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class ProjectStatusPayload:
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class HintCreatedPayload:
    hint: Hint = field(default_factory=Hint)


@dataclass
class HintWithdrawnPayload:
    hint_id: str = ""
    reason: SealedText = field(default_factory=SealedText)
    at: Optional[datetime] = None


@dataclass
class WorkerRegisteredPayload:
    worker_id: str = ""
    kind: str = ""
    capabilities: list[str] = field(default_factory=list, metadata={"omitempty": True})


# --- event --------------------------------------------------------------------


@dataclass
class Event:
    project_id: str = ""
    seq: int = 0
    type: str = ""
    schema_version: int = SchemaVersion
    at: Optional[datetime] = None
    command_id: str = ""
    actor: str = ""
    payload: bytes = b""
    prev_hash: str = ""
    hash: str = ""

    def Validate(self) -> None:  # noqa: N802 - mirrors the Go method
        if _blank(self.project_id) or self.seq < 1:
            raise ValidationError("event project_id and seq are required")
        ValidateEventPayloadCompatibility(self.type)
        if self.schema_version != SchemaVersion:
            raise SchemaVersionError(
                f"event schema_version {self.schema_version} is unsupported (want {SchemaVersion})"
            )
        if is_zero_time(self.at) or _blank(self.command_id) or _blank(self.actor):
            raise ValidationError("event time, command_id and actor are required")
        if not _json_valid(self.payload):
            raise ChainError("event payload is not valid JSON")
        if not ValidChainHash(self.prev_hash) or not ValidChainHash(self.hash):
            raise ChainError("event hashes must be sha256 values")


@dataclass
class EventHashInput:
    project_id: str = ""
    seq: int = 0
    type: str = ""
    schema_version: int = 0
    at: str = ""
    command_id: str = ""
    actor: str = ""
    payload: bytes = b""
    prev_hash: str = ""


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


def _json_valid(value: bytes) -> bool:
    if not value:
        return False
    try:
        json.loads(value)
    except (json.JSONDecodeError, UnicodeError):
        return False
    return True


def NewEvent(  # noqa: N802 - mirrors the Go constructor
    project_id: str,
    seq: int,
    typ: str,
    at: Optional[datetime],
    command_id: str,
    actor: str,
    payload: Any,
    prev_hash: str,
) -> Event:
    if _blank(project_id):
        raise ValidationError("event project_id is required")
    if seq < 1:
        raise ValidationError("event seq must be at least 1")
    ValidateEventPayloadCompatibility(typ)
    if is_zero_time(at):
        raise ValidationError("event time is required")
    if _blank(command_id) or _blank(actor):
        raise ValidationError("event command_id and actor are required")
    if not ValidChainHash(prev_hash):
        raise ValidationError(f"event prev_hash {prev_hash!r} is not a sha256 hash")
    try:
        data = canonical_json(payload)
    except (ValidationError, ValueError) as err:
        raise ValidationError(f"encode event payload: {err}") from err
    if not _json_valid(data):
        raise ValidationError("event payload is not valid JSON")
    event = Event(
        project_id=project_id.strip(),
        seq=seq,
        type=typ,
        schema_version=SchemaVersion,
        at=_utc(at),
        command_id=command_id.strip(),
        actor=actor.strip(),
        payload=data,
        prev_hash=prev_hash,
    )
    event.hash = ComputeEventHash(event)
    return event


def ComputeEventHash(event: Event) -> str:  # noqa: N802
    """SHA-256 of the canonical envelope, excluding the stored hash."""
    if not ValidChainHash(event.prev_hash):
        raise ChainError(f"event prev_hash {event.prev_hash!r} is not a sha256 hash")
    if not _json_valid(event.payload):
        raise ChainError("event payload is not valid JSON")
    if is_zero_time(event.at):
        # Go's zero time formats as the RFC3339 zero instant rather than erroring.
        at_text = "0001-01-01T00:00:00Z"
    else:
        at_text = rfc3339nano(event.at)
    payload = EventHashInput(
        project_id=event.project_id,
        seq=event.seq,
        type=event.type,
        schema_version=event.schema_version,
        at=at_text,
        command_id=event.command_id,
        actor=event.actor,
        payload=event.payload,
        prev_hash=event.prev_hash,
    )
    return "sha256:" + sha256_hex(canonical_json(payload))


def VerifyEventChain(genesis_hash: str, events: list[Event]) -> None:  # noqa: N802
    if not ValidChainHash(genesis_hash):
        raise ChainError(f"genesis hash {genesis_hash!r} is invalid")
    prev = genesis_hash
    for index, event in enumerate(events):
        try:
            event.Validate()
        except ValidationError as err:
            raise ChainError(f"event seq {event.seq}: {err}") from err
        want_seq = index + 1
        if event.seq != want_seq:
            raise ChainError(f"event {index} has seq {event.seq}, want {want_seq}")
        if event.prev_hash != prev:
            raise ChainError(
                f"event seq {event.seq} prev_hash {event.prev_hash} does not match {prev}"
            )
        computed = ComputeEventHash(event)
        if event.hash != computed:
            raise ChainError(
                f"event seq {event.seq} hash {event.hash} does not match recomputed {computed}"
            )
        prev = event.hash


def VerifyProjectChain(events: list[Event]) -> None:  # noqa: N802
    if len(events) == 0:
        raise ChainError("project event chain is empty")
    if events[0].type != EventProjectCreated:
        raise ChainError(
            f"project chain starts with {events[0].type!r}, want {EventProjectCreated!r}"
        )
    try:
        created = from_json(ProjectCreatedPayload, json.loads(events[0].payload))
    except (json.JSONDecodeError, ValidationError) as err:
        raise ChainError(f"decode project.created payload: {err}") from err
    try:
        created.project.pack.Validate()
    except ValidationError as err:
        raise ChainError(f"project.created pack: {err}") from err
    if created.project.pack.digest != events[0].prev_hash:
        raise ChainError(
            f"project.created prev_hash {events[0].prev_hash} does not match pack digest "
            f"{created.project.pack.digest}"
        )
    VerifyEventChain(created.project.pack.digest, events)


_SHA256_CHARS = set("0123456789abcdef")


def ValidChainHash(value: str) -> bool:  # noqa: N802
    prefix = "sha256:"
    if not value.startswith(prefix):
        return False
    raw = value[len(prefix) :]
    if len(raw) != 64:
        return False
    return all(ch in _SHA256_CHARS for ch in raw)
