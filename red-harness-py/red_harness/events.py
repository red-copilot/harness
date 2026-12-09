"""Typed canonical audit events.

This is the Python port of ``core/events.go``: the event vocabulary, the
envelope, the per-type payload dataclasses, the version registry and
``NewEvent``. It reuses the canonical encoder from :mod:`red_harness.records`,
so payload bytes follow the same documented rules (sorted keys, no HTML
escaping, Go ``omitempty`` semantics).

``json.RawMessage`` fields (``Event.data``/``Event.raw`` and
``AgentEventPayload.data``) are held as canonical JSON ``bytes`` or ``None``
when nil. The original byte spelling is not preserved.
"""

from __future__ import annotations

from dataclasses import dataclass, is_dataclass
from datetime import datetime
from typing import Any, Optional

from .core import (
    Artifact,
    Claim,
    GoalCandidate,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentProposal,
    Observation,
    TargetBinding,
    _utc,
)
from .records import (
    _om,
    _om_dict,
    _om_list,
    decode_payload,
    encode_payload,
)


class EventType:
    """The canonical, versioned audit vocabulary (Go ``EventType``)."""

    RUN_CREATED = "run.created"
    RUN_PHASE = "run.phase"
    RUN_PROVISIONED = "run.provisioned"
    RUN_RESUMED = "run.resumed"
    RUN_FINALIZED = "run.finalized"
    AGENT_SESSION_STARTED = "agent.session.started"
    AGENT = "agent.event"
    CONTEXT_TRUNCATED = "context.truncated"
    ARTIFACT_STORED = "artifact.stored"
    OBSERVATION_CREATED = "observation.created"
    AUTHORITY_PROGRESS = "authority.progress"
    AUTHORITY_COMPLETED = "authority.completed"
    AUTHORITY_OBSERVE_ERROR = "authority.observe_error"
    CLAIM_CREATED = "claim.created"
    REASON_STARTED = "reason.started"
    REASON_COMPLETED = "reason.completed"
    REASON_REJECTED = "reason.rejected"
    INTENT_CREATED = "intent.created"
    INTENT_CLAIMED = "intent.claimed"
    INTENT_RELEASED = "intent.released"
    INTENT_CONCLUDED = "intent.concluded"
    INTENT_ABANDONED = "intent.abandoned"
    INTENT_REJECTED = "intent.rejected"
    ATTEMPT_STARTED = "attempt.started"
    ATTEMPT_CONCLUDED = "attempt.concluded"
    ATTEMPT_FAILED = "attempt.failed"


class AgentRole:
    """Fixed capability role a runtime enforces (Go ``AgentRole``)."""

    REASONER = "reasoner"
    EXECUTOR = "executor"

    @staticmethod
    def valid(role: str) -> bool:
        return role in (AgentRole.REASONER, AgentRole.EXECUTOR)


@dataclass
class Completion:
    """Authoritative progress signal returned by a backend (Go ``Completion``)."""

    done: bool = _om(False)
    success: bool = _om(False)
    progress: int = _om(0)
    total: int = _om(0)
    score: float = _om(0.0)
    message: str = _om("")
    metadata: dict[str, str] = _om_dict()


# --- payload dataclasses ------------------------------------------------------


@dataclass
class RunCreatedPayload:
    task_id: str = ""
    target_id: str = ""


@dataclass
class RunPhasePayload:
    phase: str = ""


@dataclass
class RunProvisionedPayload:
    target: Optional[TargetBinding] = None


@dataclass
class RunResumedPayload:
    board_revision: int = 0


@dataclass
class AgentSessionStartedPayload:
    session_id: str = ""
    role: str = ""


@dataclass
class AgentEventPayload:
    native_type: str = ""
    data: Optional[bytes] = _om()


@dataclass
class ContextTruncatedPayload:
    context: str = ""
    attempt_id: str = _om("")
    candidates: int = _om(0)
    kept: int = _om(0)
    dropped: int = 0


@dataclass
class ArtifactStoredPayload:
    artifact: Optional[Artifact] = None


@dataclass
class ObservationCreatedPayload:
    observation: Optional[Observation] = None


@dataclass
class AuthorityProgressPayload:
    completion: Optional[Completion] = None


@dataclass
class AuthorityErrorPayload:
    error: str = ""


@dataclass
class ClaimCreatedPayload:
    claim: Optional[Claim] = None


@dataclass
class IntentPayload:
    intent: Optional[Intent] = None


@dataclass
class IntentAttemptPayload:
    attempt: Optional[IntentAttempt] = None


@dataclass
class ReasonPayload:
    board_revision: int = 0
    can_create_intent: bool = _om(False)
    intents: list[IntentProposal] = _om_list()
    goal_candidate: Optional[GoalCandidate] = _om()
    error: str = _om("")


@dataclass
class IntentRejectedPayload:
    board_revision: int = 0
    intents: list[IntentProposal] = _om_list()
    goal_candidate: Optional[GoalCandidate] = _om()
    reason: str = ""


@dataclass
class RunFinalizedPayload:
    outcome: str = ""
    error: str = _om("")


@dataclass(frozen=True)
class EventContract:
    version: int
    payload: type


EVENT_CONTRACTS: dict[str, EventContract] = {
    EventType.RUN_CREATED: EventContract(1, RunCreatedPayload),
    EventType.RUN_PHASE: EventContract(1, RunPhasePayload),
    EventType.RUN_PROVISIONED: EventContract(2, RunProvisionedPayload),
    EventType.RUN_RESUMED: EventContract(1, RunResumedPayload),
    EventType.RUN_FINALIZED: EventContract(1, RunFinalizedPayload),
    EventType.AGENT_SESSION_STARTED: EventContract(1, AgentSessionStartedPayload),
    EventType.AGENT: EventContract(2, AgentEventPayload),
    EventType.CONTEXT_TRUNCATED: EventContract(1, ContextTruncatedPayload),
    EventType.ARTIFACT_STORED: EventContract(1, ArtifactStoredPayload),
    EventType.OBSERVATION_CREATED: EventContract(1, ObservationCreatedPayload),
    EventType.AUTHORITY_PROGRESS: EventContract(1, AuthorityProgressPayload),
    EventType.AUTHORITY_COMPLETED: EventContract(1, AuthorityProgressPayload),
    EventType.AUTHORITY_OBSERVE_ERROR: EventContract(1, AuthorityErrorPayload),
    EventType.CLAIM_CREATED: EventContract(1, ClaimCreatedPayload),
    EventType.REASON_STARTED: EventContract(2, ReasonPayload),
    EventType.REASON_COMPLETED: EventContract(2, ReasonPayload),
    EventType.REASON_REJECTED: EventContract(2, ReasonPayload),
    EventType.INTENT_CREATED: EventContract(2, IntentPayload),
    EventType.INTENT_CLAIMED: EventContract(2, IntentPayload),
    EventType.INTENT_RELEASED: EventContract(2, IntentPayload),
    EventType.INTENT_CONCLUDED: EventContract(2, IntentPayload),
    EventType.INTENT_ABANDONED: EventContract(2, IntentPayload),
    EventType.INTENT_REJECTED: EventContract(2, IntentRejectedPayload),
    EventType.ATTEMPT_STARTED: EventContract(2, IntentAttemptPayload),
    EventType.ATTEMPT_CONCLUDED: EventContract(2, IntentAttemptPayload),
    EventType.ATTEMPT_FAILED: EventContract(2, IntentAttemptPayload),
}


def event_types() -> list[str]:
    """The canonical event vocabulary in deterministic (sorted) order."""

    return sorted(EVENT_CONTRACTS)


def event_schema_version(typ: str) -> tuple[int, bool]:
    """``(version, ok)`` for an event type; ``(0, False)`` when unknown."""

    contract = EVENT_CONTRACTS.get(typ)
    if contract is None:
        return 0, False
    return contract.version, True


# --- event envelope -----------------------------------------------------------


@dataclass
class Event:
    """One canonical append-only audit event (Go ``Event``).

    ``data`` and ``raw`` hold canonical JSON bytes, mirroring ``json.RawMessage``.
    """

    seq: int = 0
    schema_version: int = 0
    run_id: str = ""
    session_id: str = ""
    source: str = ""
    type: str = ""
    time: Optional[datetime] = None
    data: Optional[bytes] = None
    raw: Optional[bytes] = None

    def _raw_value(self, value: Optional[bytes]) -> Any:
        if value is None or len(value) == 0:
            return None
        try:
            import json

            return json.loads(bytes(value).decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise HarnessError(f"event {self.type!r} raw message is not valid JSON: {err}") from err

    def to_dict(self) -> dict[str, Any]:
        payload: dict[str, Any] = {
            "seq": self.seq,
            "schema_version": self.schema_version,
            "run_id": self.run_id,
            "source": self.source,
            "type": self.type,
            "time": _utc(self.time).isoformat().replace("+00:00", "Z") if self.time else None,
        }
        if self.session_id:
            payload["session_id"] = self.session_id
        data = self._raw_value(self.data)
        if data is not None:
            payload["data"] = data
        raw = self._raw_value(self.raw)
        if raw is not None:
            payload["raw"] = raw
        return payload


def new_event(run_id: str, typ: str, at: Optional[datetime], payload: Any) -> Event:
    """Build a typed, versioned canonical event at the supplied time."""

    if at is None:
        raise HarnessError("event time is required")
    contract = EVENT_CONTRACTS.get(typ)
    if contract is None:
        raise HarnessError(f"unknown event type {typ!r}")
    if not is_dataclass(payload) or isinstance(payload, type) or type(payload) is not contract.payload:
        raise HarnessError(
            f"event {typ!r} payload type {type(payload).__name__} "
            f"does not match {contract.payload.__name__}"
        )
    try:
        data = encode_payload(payload)
    except HarnessError as err:
        raise HarnessError(f"marshal event {typ!r}: {err}") from err
    return Event(
        schema_version=contract.version,
        run_id=run_id,
        type=typ,
        time=_utc(at),
        data=data,
    )


def decode_event(event: Event) -> Any:
    """Return the typed payload for an event (Python counterpart of DecodeRecord).

    Go does not expose this helper, but decoding an envelope is exactly as
    fail-closed here: an unknown type, a mismatched schema version or a
    malformed payload raises :class:`HarnessError`.
    """

    contract = EVENT_CONTRACTS.get(event.type)
    if contract is None:
        raise HarnessError(f"unknown event type {event.type!r}")
    if event.schema_version != contract.version:
        raise HarnessError(
            f"event {event.type!r} schema version {event.schema_version} "
            f"is not supported (want {contract.version})"
        )
    return decode_payload(contract.payload, event.data, f"decode event {event.type!r}")
