"""Typed journal record contracts.

This is the Python port of ``core/record.go``: the record vocabulary, the
envelope, the per-type payload dataclasses and the encode/decode/verify
functions. It is pure and fail-closed: an unknown record type, a wrong schema
version or a malformed payload raises :class:`HarnessError` (or a subclass);
nothing here returns ``None`` to signal failure.

Encoding notes (deliberate, documented deviations from Go byte output):

* ``core.canonical_json`` sorts object keys, whereas Go encodes structs in
  declaration order. Records written here are therefore self-consistent but not
  byte-identical to a Go-written chain. Do not mix the two.
* ``omitempty`` follows Go: empty strings, ``0``/``0.0``, ``False``, empty
  slices/maps and ``None`` are dropped only when the field is tagged
  ``omitempty``. Empty list *elements* are kept. A dataclass value is never
  considered empty (Go structs are not omitted by ``omitempty``).
* Timestamps are RFC3339 UTC with a ``Z`` suffix. Python datetimes carry
  microseconds, so fractional digits may differ from Go's RFC3339Nano.
* ``json.RawMessage`` fields are held as canonical JSON ``bytes`` (or ``None``
  when nil). Decoding re-encodes the embedded value canonically; the original
  byte spelling is not preserved.
* A missing nested entity decodes to, and an unset one encodes as, ``None``
  rather than a Go zero struct. Required scalar fields still default to their
  zero value and are emitted because they carry no ``omitempty`` tag.
"""

from __future__ import annotations

import json
import types
from dataclasses import MISSING, dataclass, field, fields, is_dataclass
from datetime import datetime, timezone
from typing import Any, Optional, Union, get_args, get_origin, get_type_hints

from .core import (
    Artifact,
    Claim,
    ClaimVerdict,
    CorruptJournal,
    Edge,
    Fact,
    GoalCandidate,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentProposal,
    Node,
    Observation,
    TargetBinding,
    TargetRuntime,
    Usage,
    _blank,
    _utc,
    canonical_json,
    sha256_hex,
)

# --- record vocabulary --------------------------------------------------------


class RecordType:
    """The journal record vocabulary (Go ``RecordType``)."""

    RUN_CREATED = "run.created"
    RUN_PHASE = "run.phase"
    RUN_STATE = "run.state"
    RUN_GOAL_CANDIDATE = "run.goal_candidate"
    RUN_RESUMED = "run.resumed"
    RUN_INTERRUPTED = "run.interrupted"
    RUN_FINALIZED = "run.finalized"
    TARGET_PROVISIONED = "target.provisioned"
    TARGET_CLOSED = "target.closed"
    REASON_STARTED = "reason.started"
    REASON_COMPLETED = "reason.completed"
    REASON_REJECTED = "reason.rejected"
    INTENT_PROPOSED = "intent.proposed"
    INTENT_DENIED = "intent.denied"
    INTENT_PINNED = "intent.pinned"
    SCOPE_RATE_LIMITED = "scope.rate_limited"
    INTENT_CLAIMED = "intent.claimed"
    INTENT_CONCLUDED = "intent.concluded"
    INTENT_COMPLETED = "intent.completed"
    INTENT_ABANDONED = "intent.abandoned"
    INTENT_REOPENED = "intent.reopened"
    ATTEMPT_STARTED = "attempt.started"
    ATTEMPT_CONCLUDED = "attempt.concluded"
    ATTEMPT_FAILED = "attempt.failed"
    ATTEMPT_CANCELLED = "attempt.cancelled"
    ATTEMPT_TIMED_OUT = "attempt.timed_out"
    CLAIM_CREATED = "claim.created"
    OBSERVATION_CREATED = "observation.created"
    FACT_REJECTED = "fact.rejected"
    CLEANUP_FAILED = "run.cleanup_failed"
    OBJECTIVE_PARTIAL = "objective.partial"
    ARTIFACT_STORED = "artifact.stored"
    NODE_CREATED = "graph.node.created"
    NODE_STATE_CHANGED = "graph.node.state_changed"
    EDGE_CREATED = "graph.edge.created"
    GOAL_MET = "graph.goal.met"
    CONTEXT_TRUNCATED = "context.truncated"
    AGENT_EVENT = "agent.event"
    VERIFIER_STARTED = "verifier.started"
    VERIFIER_COMPLETED = "verifier.completed"
    CONTROL_ERROR = "control.error"
    BUDGET_EXCEEDED = "budget.exceeded"
    BUDGET_REFUSED = "budget.refused"


# Resume normalizations: a resumed Run has no executor attempt in flight, so
# running attempts become interrupted and claimed intents return to open.
NORMALIZE_ATTEMPTS_INTERRUPTED = "attempts.interrupted"
NORMALIZE_INTENTS_REOPENED = "intents.reopened"
RESUME_NORMALIZATIONS = [NORMALIZE_ATTEMPTS_INTERRUPTED, NORMALIZE_INTENTS_REOPENED]


# --- encoding helpers ---------------------------------------------------------


_SKIP = object()


def _om(default: Any = MISSING) -> Any:
    """A field tagged Go ``omitempty``."""

    metadata = {"omitempty": True}
    if default is MISSING:
        return field(default=None, metadata=metadata)
    return field(default=default, metadata=metadata)


def _om_list() -> Any:
    return field(default_factory=list, metadata={"omitempty": True})


def _om_dict() -> Any:
    return field(default_factory=dict, metadata={"omitempty": True})


# Core dataclasses do not carry our ``omitempty`` metadata, so their Go JSON
# tags are mirrored here.
_CORE_OMITEMPTY: dict[type, frozenset[str]] = {
    Usage: frozenset(
        {
            "input_tokens",
            "output_tokens",
            "total_tokens",
            "model_calls",
            "tool_calls",
            "cost_usd",
        }
    ),
    Claim: frozenset({"source_intent_id", "observation_ids", "artifact_ids"}),
    ClaimVerdict: frozenset({"note"}),
    Fact: frozenset({"confidence", "taint", "observation_id", "artifact_ids"}),
    Intent: frozenset(
        {
            "class_",
            "target",
            "executor_id",
            "attempt_ids",
            "result_claim_id",
            "claimed_at",
            "concluded_at",
            "error",
        }
    ),
    IntentAttempt: frozenset({"conclusion", "error"}),
    Artifact: frozenset({"redacted"}),
    Observation: frozenset({"evidence", "facts"}),
    Node: frozenset({"priority", "payload", "source_intent_id", "reason"}),
    TargetBinding: frozenset({"addresses", "runtime"}),
    TargetRuntime: frozenset(
        {
            "container_name",
            "network",
            "egress_proxy",
            "compose_project",
            "compose_file",
            "compose_override",
        }
    ),
    Edge: frozenset(),
    # Event-only entities.
    GoalCandidate: frozenset(),
    IntentProposal: frozenset({"class_", "target"}),
}

# Field names whose JSON key is not the Python field name.
_JSON_KEYS: dict[tuple[type, str], str] = {
    (Edge, "from_id"): "from",
    (GoalCandidate, "from_ids"): "from",
    (IntentProposal, "from_ids"): "from",
}


def _json_key(cls: type, name: str) -> str:
    mapped = _JSON_KEYS.get((cls, name))
    if mapped is not None:
        return mapped
    if name.endswith("_") and name not in ("_",):
        return name[:-1]
    return name


def _is_omitted(cls: type, f: Any, value: Any) -> bool:
    omitempty = bool(f.metadata.get("omitempty"))
    if not omitempty and cls in _CORE_OMITEMPTY:
        omitempty = f.name in _CORE_OMITEMPTY[cls]
    if not omitempty:
        return False
    if value is None:
        return True
    if isinstance(value, bool):
        return value is False
    if isinstance(value, (int, float)):
        return value == 0
    if isinstance(value, (str, bytes, bytearray, list, tuple, dict)):
        return len(value) == 0
    # A dataclass is a Go struct: omitempty never drops it.
    return False


def _rfc3339(value: datetime) -> str:
    return _utc(value).isoformat().replace("+00:00", "Z")


def _encode_value(value: Any, cls: type, f: Any, path: str) -> Any:
    if _is_omitted(cls, f, value):
        return _SKIP
    if value is None:
        return None
    if is_dataclass(value) and not isinstance(value, type):
        return _encode_dataclass(value)
    if isinstance(value, datetime):
        return _rfc3339(value)
    if isinstance(value, (bytes, bytearray)):
        if not value:
            return None
        try:
            return json.loads(bytes(value).decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise HarnessError(f"{path} is not valid raw JSON: {err}") from err
    if isinstance(value, (list, tuple)):
        return [
            _encode_value(item, cls, _NO_FIELD, f"{path}[{index}]")
            for index, item in enumerate(value)
        ]
    if isinstance(value, dict):
        return {
            str(key): _encode_value(item, cls, _NO_FIELD, f"{path}.{key}")
            for key, item in value.items()
        }
    return value


class _NoField:
    name = ""
    metadata: dict[str, Any] = {}


_NO_FIELD = _NoField()


def _encode_dataclass(value: Any) -> dict[str, Any]:
    cls = type(value)
    out: dict[str, Any] = {}
    for f in fields(value):
        converted = _encode_value(getattr(value, f.name), cls, f, f"{cls.__name__}.{f.name}")
        if converted is _SKIP:
            continue
        out[_json_key(cls, f.name)] = converted
    return out


def encode_payload(payload: Any) -> bytes:
    """Canonical payload bytes for a dataclass payload (Go ``json.Marshal``)."""

    if not is_dataclass(payload) or isinstance(payload, type):
        raise HarnessError(f"payload type {type(payload).__name__} is not a record payload")
    return canonical_json(_encode_dataclass(payload))


def payload_dict(payload: Any) -> dict[str, Any]:
    """The JSON object a payload encodes to, as a plain dict."""

    if not is_dataclass(payload) or isinstance(payload, type):
        raise HarnessError(f"payload type {type(payload).__name__} is not a record payload")
    return _encode_dataclass(payload)


# --- payload dataclasses ------------------------------------------------------


@dataclass
class RunCreatedRecord:
    task_id: str = ""
    target_id: str = ""
    manifest_digest: str = ""
    scope_digest: str = _om("")
    reasoner_id: str = ""
    executor_id: str = ""
    policy_digest: str = ""
    scope_enforcement: dict[str, str] = _om_dict()


@dataclass
class RunPhaseRecord:
    from_: str = ""
    to: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunStateRecord:
    usage: Usage = field(default_factory=Usage)
    goal_candidate: bool = _om(False)
    non_growth_rounds: int = _om(0)
    reason_failures: int = _om(0)
    stagnated: bool = _om(False)


@dataclass
class RunGoalCandidateRecord:
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunResumedRecord:
    head_seq: int = 0
    normalizations: list[str] = _om_list()


@dataclass
class RunInterruptedRecord:
    reason: str = ""
    operator: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunFinalizedRecord:
    outcome: str = ""
    verdict_sha256: str = _om("")
    error: str = _om("")
    usage: Usage = field(default_factory=Usage)
    verification_level: int = _om(0)
    verdict_claims: list[ClaimVerdict] = _om_list()
    verdict: Optional[dict[str, Any]] = _om(None)
    at: Optional[datetime] = None


@dataclass
class TargetProvisionedRecord:
    binding: Optional[TargetBinding] = None
    runtime_digest: str = _om("")


@dataclass
class TargetClosedRecord:
    error: str = _om("")


@dataclass
class ReasonStartedRecord:
    board_revision: int = 0
    can_create_intent: bool = False
    task_kind: str = _om("")


@dataclass
class ReasonCompletedRecord:
    intent_ids: list[str] = _om_list()
    goal_candidate: bool = _om(False)


@dataclass
class ReasonRejectedRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentProposedRecord:
    intent: Optional[Intent] = None


@dataclass
class IntentDeniedRecord:
    intent_id: str = _om("")
    description: str = _om("")
    class_: str = _om("")
    target: str = _om("")
    reason: str = ""
    scope_digest: str = _om("")
    at: Optional[datetime] = None


@dataclass
class IntentClaimedRecord:
    intent_id: str = ""
    executor_id: str = ""
    at: Optional[datetime] = None
    task_kind: str = _om("")


@dataclass
class IntentConcludedRecord:
    intent_id: str = ""
    result_claim_id: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentCompletedRecord:
    """Goal-driven terminal transition; unfinished Intents stop scheduling."""

    intent_id: str = ""
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentAbandonedRecord:
    intent_id: str = ""
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentReopenedRecord:
    intent_id: str = ""
    at: Optional[datetime] = None


@dataclass
class AttemptStartedRecord:
    attempt: Optional[IntentAttempt] = None


@dataclass
class AttemptConcludedRecord:
    attempt_id: str = ""
    conclusion: str = _om("")
    at: Optional[datetime] = None


@dataclass
class AttemptFailedRecord:
    attempt_id: str = ""
    error: str = _om("")
    at: Optional[datetime] = None


@dataclass
class AttemptCancelledRecord:
    attempt_id: str = ""
    at: Optional[datetime] = None


@dataclass
class AttemptTimedOutRecord:
    attempt_id: str = ""
    at: Optional[datetime] = None


@dataclass
class ClaimCreatedRecord:
    claim: Optional[Claim] = None


@dataclass
class ObservationCreatedRecord:
    observation: Optional[Observation] = None


@dataclass
class ObjectivePartialRecord:
    accepted: int = 0
    total: int = 0
    rounds: int = 0
    at: Optional[datetime] = None


@dataclass
class CleanupFailedRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class FactRejectedRecord:
    attempt_id: str = ""
    observation: str = _om("")
    index: int = 0
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class ArtifactStoredRecord:
    artifact: Optional[Artifact] = None


@dataclass
class NodeCreatedRecord:
    node: Optional[Node] = None


@dataclass
class NodeStateChangedRecord:
    node_id: str = ""
    from_: str = ""
    to: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class EdgeCreatedRecord:
    edge: Optional[Edge] = None


@dataclass
class GoalMetRecord:
    goal_id: str = ""
    evidence_id: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class ContextTruncatedRecord:
    context: str = ""
    candidates: int = 0
    kept: int = 0
    dropped: int = 0


@dataclass
class AgentEventRecord:
    native_type: str = ""
    data: Optional[bytes] = _om()


@dataclass
class VerifierStartedRecord:
    evidence_digest: str = _om("")


@dataclass
class VerifierCompletedRecord:
    verdict_sha256: str = _om("")
    duration_ms: int = _om(0)
    verdict: Optional[dict[str, Any]] = _om(None)


@dataclass
class ControlErrorRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class BudgetExceededRecord:
    dimension: str = ""
    limit: int = 0
    at: Optional[datetime] = None


@dataclass
class IntentPinnedRecord:
    intent_id: str = ""
    targets: list[dict] = _om_list()


@dataclass
class ScopeRateLimitedRecord:
    intent_id: str = ""
    limit: int = 0
    retry_after: float = 0.0
    at: Optional[datetime] = None


@dataclass
class BudgetRefusedRecord:
    error: str = ""
    at: Optional[datetime] = None


# NodeStateChangedRecord now exists; register its ``from_`` key.
_JSON_KEYS[(NodeStateChangedRecord, "from_")] = "from"


@dataclass(frozen=True)
class RecordContract:
    """One registered record type: schema version and payload class."""

    version: int
    payload: type


RECORD_CONTRACTS: dict[str, RecordContract] = {
    RecordType.RUN_CREATED: RecordContract(1, RunCreatedRecord),
    RecordType.RUN_PHASE: RecordContract(1, RunPhaseRecord),
    RecordType.RUN_STATE: RecordContract(1, RunStateRecord),
    RecordType.RUN_GOAL_CANDIDATE: RecordContract(1, RunGoalCandidateRecord),
    RecordType.RUN_RESUMED: RecordContract(1, RunResumedRecord),
    RecordType.RUN_INTERRUPTED: RecordContract(1, RunInterruptedRecord),
    RecordType.RUN_FINALIZED: RecordContract(1, RunFinalizedRecord),
    RecordType.TARGET_PROVISIONED: RecordContract(1, TargetProvisionedRecord),
    RecordType.TARGET_CLOSED: RecordContract(1, TargetClosedRecord),
    RecordType.REASON_STARTED: RecordContract(1, ReasonStartedRecord),
    RecordType.REASON_COMPLETED: RecordContract(1, ReasonCompletedRecord),
    RecordType.REASON_REJECTED: RecordContract(1, ReasonRejectedRecord),
    RecordType.INTENT_PROPOSED: RecordContract(1, IntentProposedRecord),
    RecordType.INTENT_DENIED: RecordContract(1, IntentDeniedRecord),
    RecordType.INTENT_PINNED: RecordContract(1, IntentPinnedRecord),
    RecordType.SCOPE_RATE_LIMITED: RecordContract(1, ScopeRateLimitedRecord),
    RecordType.INTENT_CLAIMED: RecordContract(1, IntentClaimedRecord),
    RecordType.INTENT_CONCLUDED: RecordContract(1, IntentConcludedRecord),
    RecordType.INTENT_COMPLETED: RecordContract(1, IntentCompletedRecord),
    RecordType.INTENT_ABANDONED: RecordContract(1, IntentAbandonedRecord),
    RecordType.INTENT_REOPENED: RecordContract(1, IntentReopenedRecord),
    RecordType.ATTEMPT_STARTED: RecordContract(1, AttemptStartedRecord),
    RecordType.ATTEMPT_CONCLUDED: RecordContract(1, AttemptConcludedRecord),
    RecordType.ATTEMPT_FAILED: RecordContract(1, AttemptFailedRecord),
    RecordType.ATTEMPT_CANCELLED: RecordContract(1, AttemptCancelledRecord),
    RecordType.ATTEMPT_TIMED_OUT: RecordContract(1, AttemptTimedOutRecord),
    RecordType.CLAIM_CREATED: RecordContract(1, ClaimCreatedRecord),
    RecordType.OBSERVATION_CREATED: RecordContract(1, ObservationCreatedRecord),
    RecordType.FACT_REJECTED: RecordContract(1, FactRejectedRecord),
    RecordType.CLEANUP_FAILED: RecordContract(1, CleanupFailedRecord),
    RecordType.OBJECTIVE_PARTIAL: RecordContract(1, ObjectivePartialRecord),
    RecordType.ARTIFACT_STORED: RecordContract(1, ArtifactStoredRecord),
    RecordType.NODE_CREATED: RecordContract(1, NodeCreatedRecord),
    RecordType.NODE_STATE_CHANGED: RecordContract(1, NodeStateChangedRecord),
    RecordType.EDGE_CREATED: RecordContract(1, EdgeCreatedRecord),
    RecordType.GOAL_MET: RecordContract(1, GoalMetRecord),
    RecordType.CONTEXT_TRUNCATED: RecordContract(1, ContextTruncatedRecord),
    RecordType.AGENT_EVENT: RecordContract(1, AgentEventRecord),
    RecordType.VERIFIER_STARTED: RecordContract(1, VerifierStartedRecord),
    RecordType.VERIFIER_COMPLETED: RecordContract(1, VerifierCompletedRecord),
    RecordType.CONTROL_ERROR: RecordContract(1, ControlErrorRecord),
    RecordType.BUDGET_EXCEEDED: RecordContract(1, BudgetExceededRecord),
    RecordType.BUDGET_REFUSED: RecordContract(1, BudgetRefusedRecord),
}


def record_types() -> list[str]:
    """The registered vocabulary in deterministic (sorted) order."""

    return sorted(RECORD_CONTRACTS)


def record_schema_version(typ: str) -> tuple[int, bool]:
    """``(version, ok)`` for a record type; ``(0, False)`` when unknown."""

    contract = RECORD_CONTRACTS.get(typ)
    if contract is None:
        return 0, False
    return contract.version, True


# --- decoding -----------------------------------------------------------------


_HINTS_CACHE: dict[type, dict[str, Any]] = {}


def _hints(cls: type) -> dict[str, Any]:
    cached = _HINTS_CACHE.get(cls)
    if cached is None:
        try:
            cached = get_type_hints(cls)
        except Exception:  # pragma: no cover - defensive, annotations are local
            cached = {}
        _HINTS_CACHE[cls] = cached
    return cached


def _fail(prefix: str, message: str) -> HarnessError:
    return HarnessError(f"{prefix}: {message}")


def _coerce(annotation: Any, value: Any, prefix: str, path: str) -> Any:
    if annotation is Any or annotation is None:
        return value
    if value is None:
        return None
    origin = get_origin(annotation)
    if origin is Union or origin is types.UnionType:
        options = [arg for arg in get_args(annotation) if arg is not type(None)]
        if not options:
            return value
        last_error: Optional[HarnessError] = None
        for option in options:
            try:
                return _coerce(option, value, prefix, path)
            except HarnessError as err:  # try the next union arm
                last_error = err
        assert last_error is not None
        raise last_error
    if origin is list:
        if not isinstance(value, list):
            raise _fail(prefix, f"field {path} must be a list")
        (item,) = get_args(annotation) or (Any,)
        return [
            _coerce(item, item_value, prefix, f"{path}[{index}]")
            for index, item_value in enumerate(value)
        ]
    if origin is dict:
        if not isinstance(value, dict):
            raise _fail(prefix, f"field {path} must be an object")
        args = get_args(annotation)
        value_type = args[1] if len(args) == 2 else Any
        return {
            str(key): _coerce(value_type, item, prefix, f"{path}.{key}")
            for key, item in value.items()
        }
    if isinstance(annotation, type) and is_dataclass(annotation):
        return _decode_dataclass(annotation, value, prefix, path)
    if annotation is datetime:
        if isinstance(value, datetime):
            return _utc(value)
        if not isinstance(value, str):
            raise _fail(prefix, f"field {path} must be an RFC3339 string")
        try:
            text = value[:-1] + "+00:00" if value.endswith("Z") else value
            parsed = datetime.fromisoformat(text)
        except ValueError as err:
            raise _fail(prefix, f"field {path} is not an RFC3339 timestamp: {err}") from err
        return _utc(parsed)
    if annotation is bool:
        if not isinstance(value, bool):
            raise _fail(prefix, f"field {path} must be a boolean")
        return value
    if annotation is int:
        if isinstance(value, bool) or not isinstance(value, int):
            raise _fail(prefix, f"field {path} must be an integer")
        return value
    if annotation is float:
        if isinstance(value, bool) or not isinstance(value, (int, float)):
            raise _fail(prefix, f"field {path} must be a number")
        return float(value)
    if annotation is str:
        if not isinstance(value, str):
            raise _fail(prefix, f"field {path} must be a string")
        return value
    if annotation is bytes:
        return canonical_json(value)
    return value


def _decode_dataclass(cls: type, data: Any, prefix: str, path: str) -> Any:
    if data is None:
        data = {}
    if not isinstance(data, dict):
        raise _fail(prefix, f"field {path} must be an object")
    hints = _hints(cls)
    kwargs: dict[str, Any] = {}
    for f in fields(cls):
        key = _json_key(cls, f.name)
        if key not in data:
            continue
        kwargs[f.name] = _coerce(
            hints.get(f.name, Any), data[key], prefix, f"{path}.{key}" if path else key
        )
    try:
        return cls(**kwargs)
    except TypeError as err:
        raise _fail(prefix, f"cannot build {cls.__name__}: {err}") from err


def _load_payload(data: Any, prefix: str) -> Any:
    if data is None:
        return {}
    if isinstance(data, (bytes, bytearray)):
        try:
            data = bytes(data).decode("utf-8")
        except UnicodeError as err:
            raise _fail(prefix, f"payload is not UTF-8: {err}") from err
    if isinstance(data, str):
        if not data.strip():
            raise _fail(prefix, "payload is not valid JSON: unexpected end of JSON input")
        try:
            return json.loads(data)
        except ValueError as err:
            raise _fail(prefix, f"payload is not valid JSON: {err}") from err
    return data


def decode_payload(cls: type, data: Any, prefix: str = "decode payload") -> Any:
    """Decode canonical JSON bytes into the payload dataclass ``cls``."""

    value = _load_payload(data, prefix)
    if value is None:
        value = {}
    if not isinstance(value, dict):
        raise _fail(prefix, "payload is not a JSON object")
    return _decode_dataclass(cls, value, prefix, "")


# --- record envelope ----------------------------------------------------------


@dataclass
class Record:
    """One canonical journal entry (Go ``Record``).

    ``payload`` holds canonical JSON bytes, mirroring ``json.RawMessage``.
    """

    run_id: str
    seq: int
    type: str
    schema_version: int
    at: datetime
    payload: bytes
    prev_hash: str
    hash: str = ""

    def payload_value(self) -> Any:
        value = _load_payload(self.payload, f"record {self.type!r}")
        if value is None:
            return {}
        return value

    def to_dict(self) -> dict[str, Any]:
        return {
            "run_id": self.run_id,
            "seq": self.seq,
            "type": self.type,
            "schema_version": self.schema_version,
            "at": _rfc3339(self.at),
            "payload": self.payload_value(),
            "prev_hash": self.prev_hash,
            "hash": self.hash,
        }


def _unix_nano(value: datetime) -> int:
    epoch = datetime(1970, 1, 1, tzinfo=timezone.utc)
    delta = _utc(value) - epoch
    return (delta.days * 86400 + delta.seconds) * 1_000_000_000 + delta.microseconds * 1000


def chain_hash(prev: str, record: Record) -> str:
    """Hash a record: ``sha256(prev + "\\n" + canonical_json(hash input))``."""

    if len(prev) != 64:
        raise HarnessError("previous hash must be 64 hex characters")
    input_bytes = canonical_json(
        {
            "run_id": record.run_id,
            "seq": record.seq,
            "type": record.type,
            "schema_version": record.schema_version,
            "at_unix_nano": _unix_nano(record.at),
            "payload": record.payload_value(),
        }
    )
    return sha256_hex(prev.encode("utf-8") + b"\n" + input_bytes)


def encode_record(
    run_id: str,
    seq: int,
    typ: str,
    at: datetime,
    payload: Any,
    prev_hash: str,
) -> Record:
    """Validate, canonicalize and seal a record (Go ``NewRecord``)."""

    if _blank(run_id):
        raise HarnessError("record run_id is required")
    if seq < 1:
        raise HarnessError("record seq must be at least 1")
    if at is None:
        raise HarnessError("record time is required")
    contract = RECORD_CONTRACTS.get(typ)
    if contract is None:
        raise HarnessError(f"unknown record type {typ!r}")
    if type(payload) is not contract.payload:
        raise HarnessError(
            f"record {typ!r} payload type {type(payload).__name__} "
            f"does not match {contract.payload.__name__}"
        )
    try:
        data = encode_payload(payload)
    except HarnessError as err:
        raise HarnessError(f"marshal record {typ!r}: {err}") from err
    record = Record(
        run_id=run_id,
        seq=seq,
        type=typ,
        schema_version=contract.version,
        at=_utc(at),
        payload=data,
        prev_hash=prev_hash,
    )
    record.hash = chain_hash(prev_hash, record)
    return record


# The Go name is ``NewRecord``; keep an alias for ported call sites.
new_record = encode_record


def decode_record(record: Record) -> Any:
    """Return the typed payload for a record (Go ``DecodeRecord``)."""

    contract = RECORD_CONTRACTS.get(record.type)
    if contract is None:
        raise HarnessError(f"unknown record type {record.type!r}")
    if record.schema_version != contract.version:
        raise HarnessError(
            f"record {record.type!r} schema version {record.schema_version} "
            f"is not supported (want {contract.version})"
        )
    return decode_payload(contract.payload, record.payload, f"decode record {record.type!r}")


def verify_record_chain(manifest_digest: str, records: list[Record]) -> None:
    """Check sequence continuity, previous-hash linkage, payloads and hashes."""

    if len(manifest_digest) != 64:
        raise HarnessError("manifest digest must be 64 hex characters")
    if records:
        run_id = records[0].run_id
        if not run_id:
            raise HarnessError("records require a run_id")
        for record in records:
            if record.run_id != run_id:
                raise HarnessError(
                    f"record run_id {record.run_id!r} does not match {run_id!r}"
                )
    prev = manifest_digest
    for index, record in enumerate(records):
        if record.seq != index + 1:
            raise CorruptJournal(f"record {index} has seq {record.seq}, want {index + 1}")
        if record.prev_hash != prev:
            raise CorruptJournal(
                f"record seq {record.seq} prev_hash {record.prev_hash} does not match {prev}"
            )
        decode_record(record)
        recomputed = chain_hash(prev, record)
        if recomputed != record.hash:
            raise CorruptJournal(
                f"record seq {record.seq} hash {record.hash} does not match recomputed {recomputed}"
            )
        prev = record.hash
