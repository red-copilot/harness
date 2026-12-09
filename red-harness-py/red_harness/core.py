"""Pure domain contracts for the Red Harness Claim/Intent kernel.

This is the Python port of ``github.com/red-copilot/harness/core``. It stays
free of adapters: no process, clock, or store I/O. Durations are seconds
(floats), matching the Go ``time.Duration`` values divided by ``time.Second``.
"""

from __future__ import annotations

import hashlib
import ipaddress
import json
import re
from dataclasses import dataclass, field, fields, is_dataclass
from datetime import datetime, timezone
from typing import Any, Mapping, Optional, Sequence

REDACTED_VALUE = "[REDACTED]"
CURRENT_SCHEMA_VERSION = 4
CHECKPOINT_SCHEMA_VERSION = 1
MANIFEST_SCHEMA_VERSION = 5
MAX_FACT_VALUE_BYTES = 512
MAX_CONCURRENT_ATTEMPTS_CEILING = 8
MAX_PROPOSALS_CEILING = 32

SCOPE_REASON_NO_MANIFEST = "no_scope_manifest"
SCOPE_REASON_INVALID_TARGET = "invalid_target"
SCOPE_REASON_OUT_OF_SCOPE = "out_of_scope"
SCOPE_REASON_EXCLUDED = "excluded"
SCOPE_REASON_PORT_NOT_ALLOWED = "port_not_allowed"
SCOPE_REASON_CLASS_REQUIRED = "class_required"
SCOPE_REASON_CLASS_NOT_ALLOWED = "class_not_allowed"
SCOPE_REASON_OUTSIDE_WINDOW = "outside_window"
SCOPE_REASON_APPROVAL_UNSUPPORTED = "approval_unsupported"


class HarnessError(Exception):
    """Base error for domain rejections. Fail closed; never panic."""


class CorruptJournal(HarnessError):
    """Chain, checkpoint, or replay inconsistency. Never repaired automatically."""


class StaleHead(HarnessError):
    """Journal head moved under the writer."""


class TerminalRun(HarnessError):
    """The run is already terminal and cannot change."""


class NotFound(HarnessError):
    """Requested record does not exist."""


class FactProvenanceError(HarnessError):
    """A fact cannot be tied to archived evidence."""


def _blank(value: Optional[str]) -> bool:
    return value is None or str(value).strip() == ""


def _utc(value: datetime) -> datetime:
    if value.tzinfo is None:
        return value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)


def _is_empty(value: Any) -> bool:
    """Go ``omitempty`` / ``IsZero``: None, empty dict/list/str/bytes, and
    zero numbers and False all count as empty. A dataclass is empty only when
    every field is empty (it then encodes as ``{}``)."""
    if value is None or value is False:
        return True
    if isinstance(value, (int, float)):
        return value == 0
    if isinstance(value, (str, bytes, list, tuple, dict)):
        return len(value) == 0
    if is_dataclass(value) and not isinstance(value, type):
        return all(_is_empty(getattr(value, f.name)) for f in fields(value))
    return False


def dataclass_dict(value: Any) -> Any:
    """Convert dataclasses, datetimes and containers into JSON-ready values with
    Go ``omitempty`` semantics: empty fields are dropped from objects but empty
    elements are kept in lists (a list itself is dropped when empty)."""

    if is_dataclass(value) and not isinstance(value, type):
        out: dict[str, Any] = {}
        for f in fields(value):
            # An explicit metadata key wins; ``json: "-"`` hides the field (Go
            # ``json:"-"``). Otherwise a trailing underscore is dropped, e.g.
            # ``class_`` is the Python spelling of the Go JSON key ``class``.
            explicit = f.metadata.get("json") if f.metadata else None
            if explicit == "-":
                continue
            converted = dataclass_dict(getattr(value, f.name))
            if _is_empty(converted):
                continue
            key = explicit or (f.name[:-1] if f.name.endswith("_") else f.name)
            out[key] = converted
        return out
    if isinstance(value, datetime):
        return _utc(value).isoformat().replace("+00:00", "Z")
    if isinstance(value, dict):
        return {k: dataclass_dict(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [dataclass_dict(v) for v in value]
    return value


def canonical_json(value: Any) -> bytes:
    """Deterministic JSON: sorted keys, no HTML escaping, no trailing newline.

    Dataclasses encode through ``dataclass_dict`` with Go ``omitempty``
    semantics. Datetimes encode as RFC3339 with a ``Z`` suffix. Encoder
    behaviour matches Go (compact separators, no NaN); a non-finite float raises
    like ``json.Marshal`` does.
    """

    data = dataclass_dict(value)
    return json.dumps(
        data,
        sort_keys=True,
        separators=(",", ":"),
        ensure_ascii=False,
        allow_nan=False,
    ).encode("utf-8")


def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


# --- lifecycle ----------------------------------------------------------------


class Phase:
    QUEUED = "queued"
    PROVISIONING = "provisioning"
    RUNNING = "running"
    VERIFYING = "verifying"
    TERMINAL = "terminal"

    @staticmethod
    def valid(phase: str) -> bool:
        return phase in (
            Phase.QUEUED,
            Phase.PROVISIONING,
            Phase.RUNNING,
            Phase.VERIFYING,
            Phase.TERMINAL,
        )

    @staticmethod
    def terminal(phase: str) -> bool:
        return phase == Phase.TERMINAL


class Outcome:
    SUCCEEDED = "succeeded"
    FAILED = "failed"
    CANCELLED = "cancelled"
    TIMED_OUT = "timed_out"
    INTERRUPTED = "interrupted"
    STAGNATED = "stagnated"

    @staticmethod
    def valid(outcome: str) -> bool:
        return outcome in (
            Outcome.SUCCEEDED,
            Outcome.FAILED,
            Outcome.CANCELLED,
            Outcome.TIMED_OUT,
            Outcome.INTERRUPTED,
            Outcome.STAGNATED,
        )

    @staticmethod
    def success(outcome: str) -> bool:
        return outcome == Outcome.SUCCEEDED


class RunPhase:
    """v4 phase vocabulary, including the finalizing stage v5 collapsed."""

    QUEUED = "queued"
    PROVISIONING = "provisioning"
    RUNNING = "running"
    FINALIZING = "finalizing"
    VERIFYING = "verifying"
    TERMINAL = "terminal"


class VerdictAuthority:
    VERIFIER = "verifier"
    BACKEND = "backend"
    GRAPH = "graph"


class VerificationLevel:
    NONE = 0
    EXECUTED = 1
    OBSERVED = 2
    REPLAYED = 3
    DIFFERENTIAL = 4

    _NAMES = {
        0: "none",
        1: "executed",
        2: "observed",
        3: "replayed",
        4: "differential",
    }

    @staticmethod
    def valid(level: int) -> bool:
        return VerificationLevel.NONE <= level <= VerificationLevel.DIFFERENTIAL

    @staticmethod
    def name(level: int) -> str:
        return VerificationLevel._NAMES.get(level, f"unknown({level})")


class TransitionKind:
    START = "start"
    PROVISIONED = "provisioned"
    BOARD_ROUND = "board_round"
    GOAL_CANDIDATE = "goal_candidate"
    FINALIZE = "finalize"


@dataclass
class Usage:
    input_tokens: int = 0
    output_tokens: int = 0
    total_tokens: int = 0
    model_calls: int = 0
    tool_calls: int = 0
    cost_usd: float = 0.0

    def empty(self) -> bool:
        return (
            self.input_tokens == 0
            and self.output_tokens == 0
            and self.total_tokens == 0
            and self.model_calls == 0
            and self.tool_calls == 0
            and self.cost_usd == 0.0
        )

    def at_least(self, previous: "Usage") -> bool:
        return (
            self.input_tokens >= previous.input_tokens
            and self.output_tokens >= previous.output_tokens
            and self.total_tokens >= previous.total_tokens
            and self.model_calls >= previous.model_calls
            and self.tool_calls >= previous.tool_calls
            and self.cost_usd >= previous.cost_usd
        )

    def negative(self) -> bool:
        return (
            self.input_tokens < 0
            or self.output_tokens < 0
            or self.total_tokens < 0
            or self.model_calls < 0
            or self.tool_calls < 0
            or self.cost_usd < 0
        )


@dataclass
class ClaimVerdict:
    claim_id: str
    level: int = 0
    note: str = ""


@dataclass
class Verdict:
    authority: str = ""
    success: bool = False
    level: int = 0
    score: float = 0.0
    complete: Optional[bool] = None
    progress: str = ""
    message: str = ""
    claims: list[ClaimVerdict] = field(default_factory=list)
    evidence: Any = None


def validate_success_verdict(verdict: Optional[Verdict]) -> None:
    """Only a verifier or the exploration graph may declare success."""
    if verdict is None or not verdict.success:
        raise HarnessError("success requires a successful verdict")
    if verdict.authority in (VerdictAuthority.VERIFIER, VerdictAuthority.GRAPH):
        return
    if verdict.authority == VerdictAuthority.BACKEND:
        raise HarnessError("backend authority is not supported in v5")
    raise HarnessError(
        f"success requires a verifier or graph verdict, have {verdict.authority!r}"
    )


def validate_success_verdict_with_policy(verdict: Optional[Verdict], minimum: int) -> None:
    validate_success_verdict(verdict)
    assert verdict is not None
    if not VerificationLevel.valid(minimum):
        raise HarnessError(f"minimum verification level {minimum} is invalid")
    if not VerificationLevel.valid(verdict.level):
        raise HarnessError(f"verdict level {verdict.level} is invalid")
    seen: set[str] = set()
    for index, claim in enumerate(verdict.claims):
        if not claim.claim_id:
            raise HarnessError(f"verdict claim {index} has no claim id")
        if claim.claim_id in seen:
            raise HarnessError(f"verdict claim {claim.claim_id!r} is duplicated")
        seen.add(claim.claim_id)
        if not VerificationLevel.valid(claim.level):
            raise HarnessError(f"verdict claim {claim.claim_id!r} level {claim.level} is invalid")
        if claim.level > verdict.level:
            raise HarnessError(
                f"verdict claim {claim.claim_id!r} level {VerificationLevel.name(claim.level)} "
                f"exceeds the verdict level {VerificationLevel.name(verdict.level)}"
            )
    if minimum > VerificationLevel.NONE and verdict.level < minimum:
        raise HarnessError(
            f"verification level {VerificationLevel.name(verdict.level)} "
            f"is below the required {VerificationLevel.name(minimum)}"
        )


@dataclass
class State:
    run_id: str = ""
    phase: str = Phase.QUEUED
    outcome: str = ""
    head_seq: int = 0
    head_hash: str = ""
    board_revision: int = 0
    usage: Usage = field(default_factory=Usage)
    goal_candidate: bool = False
    non_growth_rounds: int = 0
    reason_failures: int = 0
    stagnated: bool = False
    started_at: Optional[datetime] = None
    finished_at: Optional[datetime] = None
    error: str = ""

    def validate(self) -> None:
        if _blank(self.run_id):
            raise HarnessError("state run_id is required")
        if not Phase.valid(self.phase):
            raise HarnessError(f"unknown phase {self.phase!r}")
        if self.phase == Phase.TERMINAL:
            if not Outcome.valid(self.outcome):
                raise HarnessError("terminal state requires a valid outcome")
            if self.finished_at is None:
                raise HarnessError("terminal state requires finished_at")
            if Outcome.success(self.outcome) and self.stagnated:
                raise HarnessError("a successful state cannot be stagnated")
        else:
            if self.outcome:
                raise HarnessError(
                    f"non-terminal state {self.phase!r} cannot have outcome {self.outcome!r}"
                )
            if self.finished_at is not None:
                raise HarnessError("non-terminal state cannot have finished_at")
        if self.head_seq < 1:
            raise HarnessError("state head_seq must be at least 1")
        if self.head_hash and len(self.head_hash) != 64:
            raise HarnessError("state head_hash must be 64 hex characters")
        if self.non_growth_rounds < 0 or self.reason_failures < 0:
            raise HarnessError("state counters must not be negative")
        if self.stagnated and self.goal_candidate:
            raise HarnessError("a stagnated state cannot also be a goal candidate")
        if self.usage.negative():
            raise HarnessError("usage values must not be negative")


@dataclass
class Transition:
    kind: str
    at: datetime
    head_seq: int = 0
    board_revision: int = 0
    usage: Usage = field(default_factory=Usage)
    non_growth_rounds: int = 0
    reason_failures: int = 0
    stagnated: bool = False
    outcome: str = ""
    verdict: Optional[Verdict] = None
    error: str = ""


def advance(state: State, transition: Transition) -> State:
    """Apply one lifecycle transition or reject it. Terminal is immutable."""
    try:
        state.validate()
    except HarnessError as err:
        raise HarnessError(f"invalid state: {err}") from err
    if Phase.terminal(state.phase):
        raise TerminalRun(f"run {state.run_id} is terminal")
    if transition.at is None:
        raise HarnessError("transition time is required")
    if transition.kind != TransitionKind.FINALIZE and (transition.outcome or transition.verdict is not None):
        raise HarnessError("only finalize may carry an outcome or verdict")

    next_state = State(
        run_id=state.run_id,
        phase=state.phase,
        outcome=state.outcome,
        head_seq=state.head_seq,
        head_hash=state.head_hash,
        board_revision=state.board_revision,
        usage=state.usage,
        goal_candidate=state.goal_candidate,
        non_growth_rounds=state.non_growth_rounds,
        reason_failures=state.reason_failures,
        stagnated=state.stagnated,
        started_at=state.started_at,
        finished_at=state.finished_at,
        error=state.error,
    )
    if transition.head_seq:
        if transition.head_seq <= state.head_seq:
            raise HarnessError(
                f"head_seq must advance: {state.head_seq} -> {transition.head_seq}"
            )
        next_state.head_seq = transition.head_seq
    if transition.board_revision:
        if transition.board_revision < state.board_revision:
            raise HarnessError(
                f"board revision must not decrease: {state.board_revision} -> {transition.board_revision}"
            )
        next_state.board_revision = transition.board_revision
    if not transition.usage.empty():
        if not transition.usage.at_least(state.usage):
            raise HarnessError("usage must not decrease")
        next_state.usage = transition.usage

    kind = transition.kind
    if kind == TransitionKind.START:
        if state.phase != Phase.QUEUED:
            raise HarnessError(f"run cannot start from phase {state.phase!r}")
        next_state.phase = Phase.PROVISIONING
        if next_state.started_at is None:
            next_state.started_at = _utc(transition.at)
    elif kind == TransitionKind.PROVISIONED:
        if state.phase != Phase.PROVISIONING:
            raise HarnessError(f"run cannot become provisioned from phase {state.phase!r}")
        next_state.phase = Phase.RUNNING
    elif kind == TransitionKind.BOARD_ROUND:
        if state.phase != Phase.RUNNING:
            raise HarnessError(f"board round requires running phase, have {state.phase!r}")
        next_state.non_growth_rounds = transition.non_growth_rounds
        next_state.reason_failures = transition.reason_failures
        next_state.stagnated = state.stagnated or transition.stagnated
    elif kind == TransitionKind.GOAL_CANDIDATE:
        if state.phase != Phase.RUNNING:
            raise HarnessError(f"goal candidate requires running phase, have {state.phase!r}")
        if state.stagnated:
            raise HarnessError("stagnated run cannot request verification")
        next_state.goal_candidate = True
        next_state.phase = Phase.VERIFYING
    elif kind == TransitionKind.FINALIZE:
        if not Outcome.valid(transition.outcome):
            raise HarnessError(f"finalize requires a valid outcome, have {transition.outcome!r}")
        if Outcome.success(transition.outcome):
            if state.phase != Phase.VERIFYING:
                raise HarnessError(f"success requires verifying phase, have {state.phase!r}")
            if not state.goal_candidate:
                raise HarnessError("success requires a goal candidate")
            validate_success_verdict(transition.verdict)
        next_state.phase = Phase.TERMINAL
        next_state.outcome = transition.outcome
        next_state.error = transition.error
        next_state.finished_at = _utc(transition.at)
    else:
        raise HarnessError(f"unknown transition kind {kind!r}")

    try:
        next_state.validate()
    except HarnessError as err:
        raise HarnessError(f"transition produced invalid state: {err}") from err
    return next_state


def validate_run_state(phase: str, outcome: str) -> None:
    if phase == RunPhase.TERMINAL:
        if outcome not in (
            Outcome.SUCCEEDED,
            Outcome.FAILED,
            Outcome.CANCELLED,
            Outcome.TIMED_OUT,
            Outcome.INTERRUPTED,
            Outcome.STAGNATED,
        ):
            raise HarnessError("terminal run requires a valid outcome")
        return
    if phase in (
        RunPhase.QUEUED,
        RunPhase.PROVISIONING,
        RunPhase.RUNNING,
        RunPhase.FINALIZING,
        RunPhase.VERIFYING,
    ):
        if outcome:
            raise HarnessError(f"non-terminal run {phase!r} cannot have outcome {outcome!r}")
        return
    raise HarnessError(f"unknown run phase {phase!r}")


_RUN_TRANSITIONS = {
    RunPhase.QUEUED: {RunPhase.PROVISIONING, RunPhase.FINALIZING, RunPhase.TERMINAL},
    RunPhase.PROVISIONING: {RunPhase.RUNNING, RunPhase.FINALIZING, RunPhase.TERMINAL},
    RunPhase.RUNNING: {RunPhase.FINALIZING, RunPhase.VERIFYING, RunPhase.TERMINAL},
    RunPhase.FINALIZING: {RunPhase.VERIFYING, RunPhase.TERMINAL},
    RunPhase.VERIFYING: {RunPhase.FINALIZING, RunPhase.TERMINAL},
    RunPhase.TERMINAL: set(),
}


def validate_run_transition(from_phase: str, to_phase: str) -> None:
    if from_phase == to_phase and from_phase != RunPhase.TERMINAL:
        return
    if to_phase in _RUN_TRANSITIONS.get(from_phase, set()):
        return
    raise HarnessError(f"invalid run phase transition {from_phase!r} -> {to_phase!r}")


# --- graph --------------------------------------------------------------------


class NodeKind:
    GOAL = "goal"
    INTENT = "intent"
    FACT = "fact"
    FINDING = "finding"
    HINT = "hint"


class NodeState:
    OPEN = "open"
    RUNNING = "running"
    DONE = "done"
    MET = "met"
    ABANDONED = "abandoned"
    CANDIDATE = "candidate"
    CONFIRMED = "confirmed"
    DISMISSED = "dismissed"
    ACTIVE = "active"
    CONSUMED = "consumed"


class EdgeRel:
    SPAWNS = "spawns"
    DERIVED_FROM = "derived_from"
    YIELDS = "yields"
    PROVES = "proves"


_NODE_STATES = {
    NodeKind.GOAL: (NodeState.OPEN, NodeState.MET, NodeState.ABANDONED),
    NodeKind.INTENT: (NodeState.OPEN, NodeState.RUNNING, NodeState.DONE, NodeState.ABANDONED),
    NodeKind.FACT: (NodeState.CANDIDATE, NodeState.CONFIRMED, NodeState.DISMISSED),
    NodeKind.FINDING: (NodeState.CANDIDATE, NodeState.CONFIRMED, NodeState.DISMISSED),
    NodeKind.HINT: (NodeState.ACTIVE, NodeState.CONSUMED),
}


def validate_node_kind(kind: str) -> None:
    if kind not in _NODE_STATES:
        raise HarnessError(f"unknown node kind {kind!r}")


def validate_edge_rel(rel: str) -> None:
    if rel not in (EdgeRel.SPAWNS, EdgeRel.DERIVED_FROM, EdgeRel.YIELDS, EdgeRel.PROVES):
        raise HarnessError(f"unknown edge relation {rel!r}")


def validate_node_transition(kind: str, from_state: str, to_state: str) -> None:
    """Empty ``from_state`` means the node is being created."""
    validate_node_kind(kind)
    allowed = _NODE_STATES[kind]
    if to_state not in allowed:
        raise HarnessError(f"node kind {kind!r} cannot be {to_state!r}")
    if not from_state:
        return
    if from_state not in allowed:
        raise HarnessError(f"node kind {kind!r} cannot be {from_state!r}")
    terminal = {
        NodeKind.GOAL: {NodeState.MET, NodeState.ABANDONED},
        NodeKind.INTENT: {NodeState.DONE, NodeState.ABANDONED},
        # A verified fact is immutable: it is the only state Intent triggers may
        # cite. Re-opening one would let a later turn rewrite the belief the
        # planner already reasoned from. Candidate facts remain dismissible.
        NodeKind.FACT: {NodeState.CONFIRMED, NodeState.DISMISSED},
        NodeKind.FINDING: {NodeState.CONFIRMED, NodeState.DISMISSED},
        NodeKind.HINT: {NodeState.CONSUMED},
    }
    if from_state in terminal[kind]:
        label = "goal" if kind == NodeKind.GOAL else "intent" if kind == NodeKind.INTENT else "hint" if kind == NodeKind.HINT else "node"
        if kind in (NodeKind.FACT, NodeKind.FINDING) and from_state == NodeState.CONFIRMED:
            verb = "is verified and immutable"
        else:
            verb = {
                NodeKind.GOAL: "is terminal",
                NodeKind.INTENT: "is terminal",
                NodeKind.HINT: "is consumed",
            }.get(kind, "is dismissed")
        raise HarnessError(f"{label} {from_state!r} {verb} and cannot become {to_state!r}")


@dataclass
class Node:
    id: str
    run_id: str
    kind: str
    state: str
    created_at: datetime
    updated_at: Optional[datetime] = None
    priority: int = 0
    payload: Any = None
    source_intent_id: str = ""
    reason: str = ""

    def validate(self) -> None:
        if _blank(self.id):
            raise HarnessError("node id is required")
        if _blank(self.run_id):
            raise HarnessError("node run_id is required")
        validate_node_kind(self.kind)
        if self.state not in _NODE_STATES[self.kind]:
            raise HarnessError(f"node {self.id!r} kind {self.kind!r} cannot be {self.state!r}")
        if self.payload not in (None, "", b""):
            raw = self.payload if isinstance(self.payload, (bytes, str)) else canonical_json(self.payload)
            if isinstance(raw, str):
                raw = raw.encode()
            try:
                json.loads(raw)
            except (json.JSONDecodeError, UnicodeError) as err:
                raise HarnessError(f"node {self.id!r} payload is not valid JSON") from err
        if self.created_at is None:
            raise HarnessError(f"node {self.id!r} has no created_at")


@dataclass
class Edge:
    run_id: str
    from_id: str = field(metadata={"json": "from"})
    rel: str
    to_id: str = field(metadata={"json": "to"})
    created_at: datetime

    def validate(self) -> None:
        if _blank(self.run_id):
            raise HarnessError("edge run_id is required")
        if _blank(self.from_id) or _blank(self.to_id):
            raise HarnessError("edge endpoints are required")
        if self.from_id == self.to_id:
            raise HarnessError(f"edge {self.from_id!r} cannot point at itself")
        validate_edge_rel(self.rel)
        if self.created_at is None:
            raise HarnessError("edge has no created_at")


# --- claims and intents -------------------------------------------------------


class ClaimKind:
    ORIGIN = "origin"
    GOAL = "goal"
    FINDING = "finding"
    NEGATIVE = "negative"

    @staticmethod
    def requires_evidence(kind: str) -> bool:
        return kind in (ClaimKind.FINDING, ClaimKind.NEGATIVE)


class IntentState:
    """Intent lifecycle (Intentest FSM: CREATED/CLAIMED/CONCLUDED/COMPLETED).

    ``open`` is CREATED, ``claimed`` is CLAIMED, ``concluded`` is CONCLUDED and
    ``completed`` is COMPLETED. Only ``completed`` is the goal-driven terminal
    state; ``abandoned`` stays the failure terminal.
    """

    OPEN = "open"
    CLAIMED = "claimed"
    CONCLUDED = "concluded"
    COMPLETED = "completed"
    ABANDONED = "abandoned"


class IntentAttemptPhase:
    RUNNING = "running"
    CONCLUDED = "concluded"
    FAILED = "failed"
    CANCELLED = "cancelled"
    TIMED_OUT = "timed_out"
    INTERRUPTED = "interrupted"


class IntentClass:
    INFO = "info"
    EXPLOIT = "exploit"
    DESTRUCTIVE = "destructive"

    @staticmethod
    def valid(value: str) -> bool:
        return value in (IntentClass.INFO, IntentClass.EXPLOIT, IntentClass.DESTRUCTIVE)


@dataclass
class Claim:
    id: str
    run_id: str
    task_id: str
    kind: str
    description: str
    source_intent_id: str = ""
    observation_ids: list[str] = field(default_factory=list)
    artifact_ids: list[str] = field(default_factory=list)
    created_at: Optional[datetime] = None


def validate_claim(claim: Claim) -> None:
    if _blank(claim.id):
        raise HarnessError("claim id is required")
    if _blank(claim.run_id):
        raise HarnessError("claim run_id is required")
    if _blank(claim.task_id):
        raise HarnessError("claim task_id is required")
    if _blank(claim.description):
        raise HarnessError("claim description is required")
    if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
        return
    if ClaimKind.requires_evidence(claim.kind):
        if not claim.observation_ids:
            raise HarnessError(f"{claim.kind} claim requires observations")
        return
    raise HarnessError(f"unknown claim kind {claim.kind!r}")


@dataclass
class IntentAttempt:
    id: str
    run_id: str
    intent_id: str
    session_id: str
    phase: str
    started_at: datetime
    conclusion: str = ""
    finished_at: Optional[datetime] = None
    error: str = ""

    def validate(self) -> None:
        if _blank(self.id) or _blank(self.run_id) or _blank(self.intent_id) or _blank(self.session_id):
            raise HarnessError("attempt id, run_id, intent_id and session_id are required")
        if self.phase not in (
            IntentAttemptPhase.RUNNING,
            IntentAttemptPhase.CONCLUDED,
            IntentAttemptPhase.FAILED,
            IntentAttemptPhase.CANCELLED,
            IntentAttemptPhase.TIMED_OUT,
            IntentAttemptPhase.INTERRUPTED,
        ):
            raise HarnessError(f"unknown attempt phase {self.phase!r}")


@dataclass
class Observation:
    id: str
    run_id: str
    intent_id: str
    attempt_id: str
    kind: str
    summary: str
    target: str
    evidence: list[Artifact]
    created_at: datetime
    facts: list[Fact] = field(default_factory=list)


def validate_observation(observation: Observation) -> None:
    if (
        _blank(observation.id)
        or _blank(observation.run_id)
        or _blank(observation.intent_id)
        or _blank(observation.attempt_id)
        or _blank(observation.kind)
        or _blank(observation.target)
    ):
        raise HarnessError(
            "observation id, run_id, intent_id, attempt_id, kind and target are required"
        )
    if not observation.evidence:
        raise HarnessError(f"observation {observation.id!r} requires evidence")


@dataclass
class Intent:
    id: str
    run_id: str
    from_claim_ids: list[str]
    description: str
    state: str
    class_: str = ""
    target: str = ""
    executor_id: str = ""
    attempt_ids: list[str] = field(default_factory=list)
    result_claim_id: str = ""
    created_at: Optional[datetime] = None
    claimed_at: Optional[datetime] = None
    concluded_at: Optional[datetime] = None
    error: str = ""


def validate_intent_transition(from_state: str, to_state: str) -> None:
    if from_state == "":
        if to_state == IntentState.OPEN:
            return
    elif from_state == IntentState.OPEN:
        if to_state in (IntentState.CLAIMED, IntentState.COMPLETED, IntentState.ABANDONED):
            return
    elif from_state == IntentState.CLAIMED:
        if to_state in (
            IntentState.OPEN,
            IntentState.CONCLUDED,
            IntentState.COMPLETED,
            IntentState.ABANDONED,
        ):
            return
    elif from_state == IntentState.CONCLUDED:
        # Goal hit: the Run stops scheduling and unfinished work is completed.
        if to_state == IntentState.COMPLETED:
            return
        raise HarnessError(f"intent state {from_state!r} is terminal")
    elif from_state in (IntentState.COMPLETED, IntentState.ABANDONED):
        raise HarnessError(f"intent state {from_state!r} is terminal")
    else:
        raise HarnessError(f"unknown intent state {from_state!r}")
    raise HarnessError(f"invalid intent transition {from_state!r} -> {to_state!r}")


def validate_intent(intent: Intent) -> None:
    if _blank(intent.id) or _blank(intent.run_id):
        raise HarnessError("intent id and run_id are required")
    if not intent.from_claim_ids or _blank(intent.description):
        raise HarnessError("intent requires source claims and description")
    if intent.class_ and not IntentClass.valid(intent.class_):
        raise HarnessError(
            f"intent class {intent.class_!r} is unknown; use info, exploit or destructive"
        )
    if intent.state not in (
        IntentState.OPEN,
        IntentState.CLAIMED,
        IntentState.CONCLUDED,
        IntentState.COMPLETED,
        IntentState.ABANDONED,
    ):
        raise HarnessError(f"unknown intent state {intent.state!r}")
    if intent.state == IntentState.CONCLUDED and _blank(intent.result_claim_id):
        raise HarnessError("concluded intent requires result claim")


@dataclass
class ClaimProposal:
    kind: str
    description: str
    observation_refs: list[str] = field(default_factory=list)


@dataclass
class ObservationProposal:
    local_id: str
    kind: str = ""
    summary: str = ""
    target: str = ""
    evidence_files: list[str] = field(default_factory=list)
    facts: list["FactProposal"] = field(default_factory=list)


@dataclass
class AttemptReport:
    intent_id: str
    phase: str
    claim: Optional[ClaimProposal] = None
    observations: list[ObservationProposal] = field(default_factory=list)
    error: str = ""


@dataclass
class IntentProposal:
    from_ids: list[str]
    description: str
    class_: str = ""
    target: str = ""


@dataclass
class GoalCandidate:
    from_ids: list[str]
    description: str


@dataclass
class GoalProof:
    goal_id: str
    evidence_id: str
    reason: str = ""


@dataclass
class ReasonReport:
    board_revision: int = 0
    intents: list[IntentProposal] = field(default_factory=list)
    proofs: list[GoalProof] = field(default_factory=list)
    goal_candidate: Optional[GoalCandidate] = None


def validate_reason_report(report: ReasonReport, can_create_intent: bool, free_slots: int) -> None:
    if free_slots < 0:
        raise HarnessError(f"free executor slots {free_slots} is invalid")
    if report.intents and not can_create_intent:
        raise HarnessError("reason proposed an intent while the slots are occupied")
    if len(report.intents) > free_slots:
        raise HarnessError(
            f"reason proposed {len(report.intents)} intents for {free_slots} free slots"
        )
    if report.intents and report.goal_candidate is not None:
        raise HarnessError("reason cannot propose intents and a goal candidate together")
    for index, intent in enumerate(report.intents):
        if not intent.from_ids or _blank(intent.description):
            raise HarnessError(f"intent {index} requires from claims and description")
    if report.goal_candidate is not None and (
        not report.goal_candidate.from_ids or _blank(report.goal_candidate.description)
    ):
        raise HarnessError("goal candidate requires from claims and description")
    if report.goal_candidate is not None and report.proofs:
        raise HarnessError("reason cannot prove goals and request a goal candidate together")
    for index, proof in enumerate(report.proofs):
        if _blank(proof.goal_id) or _blank(proof.evidence_id):
            raise HarnessError(f"proof {index} requires a goal id and an evidence id")


def validate_attempt_report(report: AttemptReport) -> None:
    if _blank(report.intent_id):
        raise HarnessError("explore report intent_id is required")
    if report.phase not in (IntentAttemptPhase.CONCLUDED, IntentAttemptPhase.FAILED):
        raise HarnessError(f"explore report phase {report.phase!r} is invalid")
    if report.claim is None:
        if report.phase == IntentAttemptPhase.FAILED or not _blank(report.error):
            return
        raise HarnessError("concluded explore report requires a claim")
    local_ids: set[str] = set()
    for index, observation in enumerate(report.observations):
        local_id = observation.local_id.strip()
        if not local_id:
            raise HarnessError(f"observation {index} local_id is required")
        if local_id in local_ids:
            raise HarnessError(f"observation local_id {local_id!r} is duplicated")
        local_ids.add(local_id)
    if ClaimKind.requires_evidence(report.claim.kind):
        if not report.claim.observation_refs:
            raise HarnessError(f"{report.claim.kind} claim requires observation refs")
        seen: set[str] = set()
        for ref in report.claim.observation_refs:
            if ref not in local_ids:
                raise HarnessError(f"{report.claim.kind} claim references unknown observation {ref!r}")
            if ref in seen:
                raise HarnessError(f"{report.claim.kind} claim observation ref {ref!r} is duplicated")
            seen.add(ref)
    else:
        raise HarnessError(f"explore claim kind {report.claim.kind!r} is not allowed")
    if _blank(report.claim.description):
        raise HarnessError("explore claim description is required")


# --- facts --------------------------------------------------------------------


class Taint:
    CLEAN = "clean"
    UNTRUSTED = "untrusted"

    @staticmethod
    def effective(value: str) -> str:
        return Taint.CLEAN if value == Taint.CLEAN else Taint.UNTRUSTED

    @staticmethod
    def valid(value: str) -> bool:
        return value in ("", Taint.CLEAN, Taint.UNTRUSTED)


class FactSource:
    OBSERVATION = "observation"


@dataclass
class Fact:
    kind: str
    subject: str
    predicate: str
    value: str
    source: str = ""
    confidence: float = 0.0
    taint: str = ""
    observation_id: str = ""
    artifact_ids: list[str] = field(default_factory=list)


@dataclass
class FactProposal:
    kind: str
    subject: str
    predicate: str
    value: str
    confidence: float = 0.0
    taint: str = ""
    evidence_files: list[str] = field(default_factory=list)


@dataclass
class FactRejection:
    observation: str
    index: int
    reason: str


@dataclass
class Artifact:
    id: str
    run_id: str = ""
    attempt_id: str = ""
    session_id: str = ""
    name: str = ""
    media_type: str = ""
    size: int = 0
    sha256: str = ""
    redacted: bool = False
    created_at: Optional[datetime] = None


def _validate_fact_fields(
    kind: str, subject: str, predicate: str, value: str, confidence: float, taint: str
) -> None:
    if _blank(kind) or _blank(subject) or _blank(predicate):
        raise HarnessError("fact requires kind, subject and predicate")
    if _blank(value):
        raise HarnessError("fact requires a value")
    if len(value) > MAX_FACT_VALUE_BYTES:
        raise HarnessError(f"fact value exceeds {MAX_FACT_VALUE_BYTES} characters")
    if confidence < 0 or confidence > 1:
        raise HarnessError(f"fact confidence {confidence} is outside [0,1]")
    if not Taint.valid(taint):
        raise HarnessError(f"fact taint {taint!r} is unknown")


def validate_fact(fact: Fact) -> None:
    _validate_fact_fields(fact.kind, fact.subject, fact.predicate, fact.value, fact.confidence, fact.taint)
    if fact.source != FactSource.OBSERVATION:
        raise FactProvenanceError(f"fact provenance is missing: fact source {fact.source!r} is not supported")
    if _blank(fact.observation_id):
        raise FactProvenanceError("fact provenance is missing: fact has no observation id")
    if not fact.artifact_ids:
        raise FactProvenanceError("fact provenance is missing: fact has no artifact ids")


def validate_fact_proposal(fact: FactProposal) -> None:
    _validate_fact_fields(fact.kind, fact.subject, fact.predicate, fact.value, fact.confidence, fact.taint)
    if not fact.evidence_files:
        raise FactProvenanceError("fact provenance is missing: fact has no evidence files")


def materialize_facts_lenient(
    proposals: Sequence[FactProposal],
    observation: str,
    observation_id: str,
    files: Sequence[str],
    artifacts: Sequence[Artifact],
) -> tuple[list[Fact], list[FactRejection]]:
    if not proposals:
        return [], []
    if _blank(observation_id):
        raise FactProvenanceError("fact provenance is missing: observation id is required")
    if len(files) != len(artifacts):
        raise FactProvenanceError(
            f"fact provenance is missing: {len(files)} files archived as {len(artifacts)} artifacts"
        )
    ids_by_file: dict[str, list[str]] = {}
    for file_name, artifact in zip(files, artifacts):
        clean = file_name.removeprefix("./")
        ids_by_file.setdefault(clean, []).append(artifact.id)
    accepted: list[Fact] = []
    rejected: list[FactRejection] = []
    for index, proposal in enumerate(proposals):
        try:
            validate_fact_proposal(proposal)
        except HarnessError as err:
            rejected.append(FactRejection(observation, index, str(err)))
            continue
        ids: list[str] = []
        missing = ""
        for file_name in proposal.evidence_files:
            clean = file_name.removeprefix("./")
            matched = ids_by_file.get(clean)
            if matched is None:
                missing = file_name
                break
            ids.extend(matched)
        if missing:
            rejected.append(
                FactRejection(
                    observation,
                    index,
                    f"cites {missing!r} which is not evidence of this observation",
                )
            )
            continue
        if not ids:
            rejected.append(FactRejection(observation, index, "cites no archived artifact"))
            continue
        accepted.append(
            Fact(
                kind=proposal.kind,
                subject=proposal.subject,
                predicate=proposal.predicate,
                value=proposal.value,
                confidence=proposal.confidence,
                taint=Taint.effective(proposal.taint),
                source=FactSource.OBSERVATION,
                observation_id=observation_id,
                artifact_ids=ids,
            )
        )
    return accepted, rejected


def materialize_facts(
    proposals: Sequence[FactProposal],
    observation_id: str,
    files: Sequence[str],
    artifacts: Sequence[Artifact],
) -> list[Fact]:
    facts, rejected = materialize_facts_lenient(proposals, observation_id, observation_id, files, artifacts)
    if rejected:
        first = rejected[0]
        raise FactProvenanceError(f"fact provenance is missing: fact {first.index} {first.reason}")
    return facts


# --- scope --------------------------------------------------------------------


@dataclass
class ScopeDecision:
    allow: bool
    reason: str = ""


SCOPE_ALLOW = ScopeDecision(True)


@dataclass
class ScopeManifest:
    id: str
    authorization_ref: str
    customer: str = ""
    engagement: str = ""
    cidrs: list[str] = field(default_factory=list)
    domains: list[str] = field(default_factory=list)
    ports: list[int] = field(default_factory=list)
    exclusions: list[str] = field(default_factory=list)
    not_before: Optional[datetime] = None
    not_after: Optional[datetime] = None
    max_rate_per_minute: int = 0
    allowed_classes: list[str] = field(default_factory=list)
    denied_techniques: list[str] = field(default_factory=list)
    data_handling: str = ""

    def validate(self) -> None:
        if _blank(self.id):
            raise HarnessError("scope id is required")
        if _blank(self.authorization_ref):
            raise HarnessError("scope authorization_ref is required")
        if not self.cidrs and not self.domains:
            raise HarnessError("scope requires at least one cidr or domain")
        for cidr in self.cidrs:
            try:
                # Go ``netip.ParsePrefix`` rejects a prefix with host bits set,
                # so validation is strict here too.
                ipaddress.ip_network(cidr.strip(), strict=True)
            except ValueError as err:
                raise HarnessError(f"scope cidr {cidr!r} is invalid: {err}") from err
        for domain in self.domains:
            _validate_scope_domain(domain)
        for exclusion in self.exclusions:
            _validate_scope_exclusion(exclusion)
        for port in self.ports:
            if port <= 0 or port > 65535:
                raise HarnessError(f"scope port {port} is out of range")
        if self.max_rate_per_minute < 0:
            raise HarnessError("scope max_rate_per_minute must not be negative")
        for class_ in self.allowed_classes:
            if not IntentClass.valid(class_):
                raise HarnessError(f"scope allowed class {class_!r} is unknown")
        if self.not_before and self.not_after and not (_utc(self.not_after) > _utc(self.not_before)):
            raise HarnessError("scope window ends before it starts")

    def check_window(self, now: datetime) -> None:
        now = _utc(now)
        if self.not_before and now < _utc(self.not_before):
            raise HarnessError(f"scope is not valid before {_utc(self.not_before).isoformat()}")
        if self.not_after and now > _utc(self.not_after):
            raise HarnessError(f"scope expired after {_utc(self.not_after).isoformat()}")

    def digest(self) -> str:
        return sha256_hex(canonical_json(self.to_dict()))

    def to_dict(self) -> dict[str, Any]:
        data: dict[str, Any] = {
            "id": self.id,
            "authorization_ref": self.authorization_ref,
        }
        for key, value in (
            ("customer", self.customer),
            ("engagement", self.engagement),
            ("cidrs", self.cidrs),
            ("domains", self.domains),
            ("ports", self.ports),
            ("exclusions", self.exclusions),
            ("max_rate_per_minute", self.max_rate_per_minute),
            ("allowed_classes", self.allowed_classes),
            ("denied_techniques", self.denied_techniques),
            ("data_handling", self.data_handling),
        ):
            if value:
                data[key] = value
        if self.not_before:
            data["not_before"] = _utc(self.not_before).isoformat().replace("+00:00", "Z")
        if self.not_after:
            data["not_after"] = _utc(self.not_after).isoformat().replace("+00:00", "Z")
        return data

    def check(self, target: str, class_: str, now: datetime) -> ScopeDecision:
        try:
            self.check_window(now)
        except HarnessError:
            return ScopeDecision(False, SCOPE_REASON_OUTSIDE_WINDOW)
        if class_ == IntentClass.DESTRUCTIVE:
            return ScopeDecision(False, SCOPE_REASON_APPROVAL_UNSUPPORTED)
        if class_ and not IntentClass.valid(class_):
            return ScopeDecision(False, SCOPE_REASON_CLASS_NOT_ALLOWED)
        if self.allowed_classes:
            if not class_:
                return ScopeDecision(False, SCOPE_REASON_CLASS_REQUIRED)
            if class_ not in self.allowed_classes:
                return ScopeDecision(False, SCOPE_REASON_CLASS_NOT_ALLOWED)
        return self.check_target(target)

    def check_target(self, target: str) -> ScopeDecision:
        try:
            host, port = parse_scope_target(target)
        except HarnessError:
            return ScopeDecision(False, SCOPE_REASON_INVALID_TARGET)
        if _matches_any(host, self.exclusions):
            return ScopeDecision(False, SCOPE_REASON_EXCLUDED)
        if not _matches_any(host, self.cidrs) and not _matches_any(host, self.domains):
            return ScopeDecision(False, SCOPE_REASON_OUT_OF_SCOPE)
        if port and self.ports and port not in self.ports:
            return ScopeDecision(False, SCOPE_REASON_PORT_NOT_ALLOWED)
        return SCOPE_ALLOW

    def targets_in_scope(self, targets: Sequence[str]) -> ScopeDecision:
        if not targets:
            return ScopeDecision(False, SCOPE_REASON_OUT_OF_SCOPE)
        for target in targets:
            decision = self.check_target(target)
            if not decision.allow:
                return decision
        return SCOPE_ALLOW


def scope_check(manifest: Optional[ScopeManifest], target: str, class_: str, now: datetime) -> ScopeDecision:
    if manifest is None:
        return ScopeDecision(False, SCOPE_REASON_NO_MANIFEST)
    return manifest.check(target, class_, now)


def _validate_scope_domain(domain: str) -> None:
    value = domain.strip().lower()
    if not value:
        raise HarnessError("scope domain must not be empty")
    if any(ch in value for ch in " /"):
        raise HarnessError(f"scope domain {domain!r} contains whitespace or a path")
    if value.startswith("."):
        raise HarnessError(f"scope domain {domain!r} must not start with a dot")


def _validate_scope_exclusion(exclusion: str) -> None:
    value = exclusion.strip()
    if not value:
        raise HarnessError("scope exclusion must not be empty")
    try:
        ipaddress.ip_network(value, strict=True)
        return
    except ValueError:
        _validate_scope_domain(value)


def parse_scope_target(target: str) -> tuple[str, int]:
    value = target.strip()
    if not value:
        raise HarnessError("target is empty")
    if "://" in value:
        value = value.split("://", 1)[1]
    for marker in "/?#":
        if marker in value:
            value = value.split(marker, 1)[0]
    port = 0
    host = value
    if value.startswith("["):
        end = value.find("]")
        if end < 0:
            raise HarnessError(f"target {target!r} has an unterminated ipv6 literal")
        host = value[1:end]
        rest = value[end + 1 :].removeprefix(":")
        if rest:
            try:
                port = int(rest)
            except ValueError as err:
                raise HarnessError(f"target {target!r} port is invalid") from err
    elif value.count(":") == 1:
        host, raw_port = value.rsplit(":", 1)
        try:
            port = int(raw_port)
        except ValueError as err:
            raise HarnessError(f"target {target!r} port is invalid") from err
    host = host.strip().lower().removesuffix(".")
    if not host:
        raise HarnessError(f"target {target!r} has no host")
    if port < 0 or port > 65535:
        raise HarnessError(f"target {target!r} port is out of range")
    if host == "localhost":
        host = "127.0.0.1"
    return host, port


def _scope_matches(host: str, pattern: str) -> bool:
    value = pattern.strip()
    if not value:
        return False
    try:
        network = ipaddress.ip_network(value, strict=True)
    except ValueError:
        network = None
    if network is not None:
        try:
            return ipaddress.ip_address(host) in network
        except ValueError:
            return False
    domain = value.lower().removesuffix(".")
    if not domain:
        return False
    return host == domain or host.endswith("." + domain)


def _matches_any(host: str, patterns: Sequence[str]) -> bool:
    return any(_scope_matches(host, pattern) for pattern in patterns)


# --- policy -------------------------------------------------------------------


@dataclass
class Budget:
    wall_time: float = 0.0
    max_tokens: int = 0
    max_model_calls: int = 0
    max_tool_calls: int = 0
    max_cost_usd: float = 0.0


@dataclass
class ExplorationPolicy:
    max_total_intents: int = 0
    max_attempts_per_intent: int = 0
    max_tool_calls_per_attempt: int = 0
    max_wall_time_per_attempt: float = 0.0
    max_concurrent_attempts: int = 0
    max_proposals: int = 0
    stop_signal_file: str = ""
    hint_file: str = ""
    conclude_timeout: float = 0.0
    stagnation_rounds: int = 0
    max_reasoner_tool_calls: int = 0
    max_reasoner_wall_time: float = 0.0
    max_reasoner_failures: int = 0
    planner_heartbeat: float = 0.0
    settle_grace: float = 0.0
    max_authority_observe_failures: int = 0
    engine_poll_interval: float = 0.0
    drain_timeout: float = 0.0
    abort_timeout: float = 0.0


@dataclass
class ContextPolicy:
    max_board_items: int = 0
    max_board_bytes: int = 0
    max_claim_bytes: int = 0
    max_intent_bytes: int = 0
    max_assistant_bytes: int = 0


@dataclass
class EvidencePolicy:
    max_report_bytes: int = 0
    max_evidence_files_per_attempt: int = 0
    max_artifact_bytes: int = 0
    max_attempt_artifact_bytes: int = 0


@dataclass
class ScopePolicy:
    required: bool = False


@dataclass
class VerificationPolicy:
    min_level_for_success: int = 0


@dataclass
class RunPolicy:
    budget: Budget = field(default_factory=Budget)
    exploration: ExplorationPolicy = field(default_factory=ExplorationPolicy)
    context: ContextPolicy = field(default_factory=ContextPolicy)
    evidence: EvidencePolicy = field(default_factory=EvidencePolicy)
    scope: Optional[ScopePolicy] = None
    verification: Optional[VerificationPolicy] = None

    def scope_required(self) -> bool:
        return self.scope is not None and self.scope.required

    def min_level_for_success(self) -> int:
        if self.verification is None:
            return VerificationLevel.NONE
        return self.verification.min_level_for_success


def default_run_policy() -> RunPolicy:
    return RunPolicy(
        exploration=ExplorationPolicy(
            max_total_intents=20,
            max_attempts_per_intent=3,
            max_tool_calls_per_attempt=20,
            max_wall_time_per_attempt=10 * 60,
            max_concurrent_attempts=1,
            conclude_timeout=90,
            stagnation_rounds=3,
            max_reasoner_tool_calls=4,
            max_reasoner_wall_time=2 * 60,
            max_reasoner_failures=3,
            max_authority_observe_failures=3,
            planner_heartbeat=90,
            settle_grace=20,
            engine_poll_interval=0.020,
            drain_timeout=3,
            abort_timeout=5,
        ),
        context=ContextPolicy(
            max_board_items=64,
            max_board_bytes=64 << 10,
            max_claim_bytes=2 << 10,
            max_intent_bytes=2 << 10,
            max_assistant_bytes=1 << 20,
        ),
        evidence=EvidencePolicy(
            max_report_bytes=1 << 20,
            max_evidence_files_per_attempt=16,
            max_artifact_bytes=10 << 20,
            max_attempt_artifact_bytes=50 << 20,
        ),
    )


def normalize_run_policy(policy: RunPolicy) -> RunPolicy:
    """Fill only zero values. Negatives stay visible so validation can reject them.

    ``max_proposals`` is the frontier off-switch, not an unset value, so it is
    never filled.
    """
    defaults = default_run_policy()
    exploration = policy.exploration
    default_exploration = defaults.exploration
    for name in (
        "max_total_intents",
        "max_attempts_per_intent",
        "max_tool_calls_per_attempt",
        "max_wall_time_per_attempt",
        "max_concurrent_attempts",
        "conclude_timeout",
        "stagnation_rounds",
        "max_reasoner_tool_calls",
        "max_reasoner_wall_time",
        "max_reasoner_failures",
        "max_authority_observe_failures",
        "planner_heartbeat",
        "settle_grace",
        "engine_poll_interval",
        "drain_timeout",
        "abort_timeout",
    ):
        if getattr(exploration, name) == 0:
            setattr(exploration, name, getattr(default_exploration, name))
    context = policy.context
    default_context = defaults.context
    for name in (
        "max_board_items",
        "max_board_bytes",
        "max_claim_bytes",
        "max_intent_bytes",
        "max_assistant_bytes",
    ):
        if getattr(context, name) == 0:
            setattr(context, name, getattr(default_context, name))
    evidence = policy.evidence
    default_evidence = defaults.evidence
    for name in (
        "max_report_bytes",
        "max_evidence_files_per_attempt",
        "max_artifact_bytes",
        "max_attempt_artifact_bytes",
    ):
        if getattr(evidence, name) == 0:
            setattr(evidence, name, getattr(default_evidence, name))
    return policy


def validate_run_policy(policy: RunPolicy) -> None:
    limits = {
        "max_total_intents": policy.exploration.max_total_intents,
        "max_attempts_per_intent": policy.exploration.max_attempts_per_intent,
        "max_tool_calls_per_attempt": policy.exploration.max_tool_calls_per_attempt,
        "stagnation_rounds": policy.exploration.stagnation_rounds,
        "max_reasoner_tool_calls": policy.exploration.max_reasoner_tool_calls,
        "max_reasoner_failures": policy.exploration.max_reasoner_failures,
        "max_authority_observe_failures": policy.exploration.max_authority_observe_failures,
        "max_concurrent_attempts": policy.exploration.max_concurrent_attempts,
        "max_proposals": policy.exploration.max_proposals,
        "max_board_items": policy.context.max_board_items,
        "max_board_bytes": policy.context.max_board_bytes,
        "max_claim_bytes": policy.context.max_claim_bytes,
        "max_intent_bytes": policy.context.max_intent_bytes,
        "max_assistant_bytes": policy.context.max_assistant_bytes,
        "max_report_bytes": policy.evidence.max_report_bytes,
        "max_evidence_files_per_attempt": policy.evidence.max_evidence_files_per_attempt,
        "max_artifact_bytes": policy.evidence.max_artifact_bytes,
        "max_attempt_artifact_bytes": policy.evidence.max_attempt_artifact_bytes,
        "max_tokens": policy.budget.max_tokens,
        "max_model_calls": policy.budget.max_model_calls,
        "max_tool_calls": policy.budget.max_tool_calls,
    }
    for name, value in limits.items():
        if value < 0:
            raise HarnessError(f"{name} must not be negative")
    if policy.exploration.max_concurrent_attempts > MAX_CONCURRENT_ATTEMPTS_CEILING:
        raise HarnessError(
            f"max_concurrent_attempts {policy.exploration.max_concurrent_attempts} "
            f"exceeds the ceiling of {MAX_CONCURRENT_ATTEMPTS_CEILING}"
        )
    if policy.exploration.max_proposals > MAX_PROPOSALS_CEILING:
        raise HarnessError(
            f"max_proposals {policy.exploration.max_proposals} exceeds the ceiling of {MAX_PROPOSALS_CEILING}"
        )
    if policy.exploration.max_concurrent_attempts == 0:
        raise HarnessError("max_concurrent_attempts must be at least 1")
    durations = (
        policy.exploration.max_wall_time_per_attempt,
        policy.exploration.max_reasoner_wall_time,
        policy.exploration.conclude_timeout,
        policy.budget.wall_time,
        policy.exploration.engine_poll_interval,
        policy.exploration.drain_timeout,
        policy.exploration.abort_timeout,
    )
    if any(value < 0 for value in durations):
        raise HarnessError("durations must not be negative")
    if policy.budget.max_cost_usd < 0:
        raise HarnessError("max_cost_usd must not be negative")
    if policy.verification is not None and not VerificationLevel.valid(
        policy.verification.min_level_for_success
    ):
        raise HarnessError(
            f"verification min_level_for_success {policy.verification.min_level_for_success} "
            "is invalid (want 0..4)"
        )


# --- completion and result (core/run.go) --------------------------------------


@dataclass
class Completion:
    """Authoritative progress signal returned by a Backend."""

    done: bool = False
    success: bool = False
    progress: int = 0
    total: int = 0
    score: float = 0.0
    message: str = ""
    metadata: dict[str, str] = field(default_factory=dict)


class SessionStatus:
    RUNNING = "running"
    SUCCEEDED = "succeeded"
    FAILED = "failed"
    CANCELLED = "cancelled"


@dataclass
class SessionResult:
    """Immutable terminal projection of one runtime session."""

    id: str
    status: str
    exit_code: int = 0
    usage: Usage = field(default_factory=Usage)
    error: str = ""


@dataclass
class ProvisionRequest:
    run_id: str
    task: Task
    target: TargetSpec
    metadata: dict[str, str] = field(default_factory=dict)


@dataclass
class RunDescriptor:
    """The serializable portion of a Run (Go ``RunDescriptor``)."""

    schema_version: int
    task: Task
    target: TargetSpec
    reasoner: AgentDescriptor
    executor: AgentDescriptor
    policy: RunPolicy = field(default_factory=RunPolicy)


def validate_descriptor(descriptor: RunDescriptor) -> None:
    """Reject descriptors from unknown schema generations (Go contract)."""
    if descriptor.schema_version != CURRENT_SCHEMA_VERSION:
        raise HarnessError(
            f"unsupported descriptor schema_version {descriptor.schema_version} "
            f"(want {CURRENT_SCHEMA_VERSION})"
        )
    if _blank(descriptor.task.id) or _blank(descriptor.task.objective):
        raise HarnessError("descriptor task id and objective are required")
    if _blank(descriptor.target.id):
        raise HarnessError("descriptor target id is required")
    if _blank(descriptor.reasoner.id):
        raise HarnessError("descriptor reasoner id is required")
    if _blank(descriptor.executor.id):
        raise HarnessError("descriptor executor id is required")
    validate_run_policy(normalize_run_policy(descriptor.policy))


@dataclass
class Result:
    """Immutable terminal snapshot returned after a Run terminates."""

    run_id: str
    phase: str
    outcome: str = ""
    verdict: Optional[Verdict] = None
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    intent_attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    sessions: list[SessionResult] = field(default_factory=list)
    usage: Usage = field(default_factory=Usage)
    error: str = ""
    started_at: Optional[datetime] = None
    finished_at: Optional[datetime] = None


@dataclass
class VerifyRequest:
    """Everything a verifier needs to judge one Run.

    ``claims`` is the board's claim set, so a verifier can return a per-claim
    level instead of one verdict-level number.
    """

    run_id: str
    task: Task
    target: TargetBinding
    evidence_dir: str
    claims: list[Claim] = field(default_factory=list)


@dataclass
class EvidenceArchiveRequest:
    """Bounded request to archive an attempt's evidence files."""

    now: datetime
    run_id: str
    intent_id: str
    attempt_id: str
    session_id: str
    workspace_dir: str
    target: TargetBinding
    observations: list[ObservationProposal]
    max_files: int
    max_file_bytes: int
    max_total_bytes: int


# --- manifest (core/manifest.go) ----------------------------------------------


@dataclass
class Manifest:
    """The immutable, redacted Run plan persisted at creation.

    Resume uses this, never a caller-supplied spec. The canonical encoding is
    the journal's genesis ``prev_hash``; new fields must stay optional so a
    stored manifest keeps its exact digest (Go compatibility rule).
    """

    schema_version: int
    run_id: str
    task: Task
    target: TargetSpec
    policy: RunPolicy
    reasoner: AgentDescriptor
    executor: AgentDescriptor
    verifier: VerifierDescriptor
    created_at: datetime
    # Nil means the Run predates scoping or the caller did not declare one.
    scope: Optional[ScopeManifest] = None

    def validate(self) -> None:
        if self.schema_version != MANIFEST_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported manifest schema_version {self.schema_version} "
                f"(want {MANIFEST_SCHEMA_VERSION})"
            )
        if _blank(self.run_id):
            raise HarnessError("manifest run_id is required")
        if _blank(self.task.id) or _blank(self.task.objective):
            raise HarnessError("manifest task id and objective are required")
        if _blank(self.target.id):
            raise HarnessError("manifest target id is required")
        isolation = self.target.isolation or IsolationMode.CALLER_MANAGED
        if isolation != IsolationMode.CALLER_MANAGED:
            raise HarnessError(f"manifest target isolation {isolation!r} is unsupported")
        if _blank(self.reasoner.id):
            raise HarnessError("manifest reasoner id is required")
        if _blank(self.executor.id):
            raise HarnessError("manifest executor id is required")
        if _blank(self.verifier.id):
            raise HarnessError("manifest verifier id is required")
        if self.created_at is None:
            raise HarnessError("manifest created_at is required")
        # The scope is validated structurally only. Its validity window is
        # checked at creation time, never at load time: an expired Run must
        # stay readable.
        if self.scope is not None:
            self.scope.validate()
        budget = self.policy.budget
        if (
            budget.wall_time < 0
            or budget.max_tokens < 0
            or budget.max_model_calls < 0
            or budget.max_tool_calls < 0
            or budget.max_cost_usd < 0
        ):
            raise HarnessError("manifest budget values must not be negative")
        validate_run_policy(normalize_run_policy(self.policy))

    def normalized(self) -> "Manifest":
        """Fill defaulted isolation, policy and UTC time so semantically equal
        manifests share one digest. The receiver is not mutated."""
        import copy

        clone = copy.deepcopy(self)
        if not clone.target.isolation:
            clone.target.isolation = IsolationMode.CALLER_MANAGED
        clone.policy = normalize_run_policy(clone.policy)
        clone.created_at = _utc(clone.created_at)
        return clone

    def canonical_dict(self) -> dict[str, Any]:
        manifest = self.normalized()
        data: dict[str, Any] = {
            "schema_version": manifest.schema_version,
            "run_id": manifest.run_id,
            "task": dataclass_dict(manifest.task),
            "target": dataclass_dict(manifest.target),
            "policy": dataclass_dict(manifest.policy),
            "reasoner": dataclass_dict(manifest.reasoner),
            "executor": dataclass_dict(manifest.executor),
            "verifier": dataclass_dict(manifest.verifier),
            "created_at": _utc(manifest.created_at).isoformat().replace("+00:00", "Z"),
        }
        if manifest.scope is not None:
            data["scope"] = manifest.scope.to_dict()
        return data

    def canonical_json(self) -> bytes:
        return canonical_json(self.canonical_dict())

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())


# --- checkpoint (core/checkpoint.go) ------------------------------------------


@dataclass
class Checkpoint:
    """A versioned board/state snapshot anchored to a journal head."""

    schema_version: int
    state: State
    board: Any

    def validate(self) -> None:
        if self.schema_version != CHECKPOINT_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported checkpoint schema_version {self.schema_version} "
                f"(want {CHECKPOINT_SCHEMA_VERSION})"
            )
        try:
            self.state.validate()
        except HarnessError as err:
            raise HarnessError(f"checkpoint state: {err}") from err
        validate_board = getattr(self.board, "validate", None)
        if validate_board is None:
            raise HarnessError("checkpoint board is required")
        try:
            validate_board()
        except HarnessError as err:
            raise HarnessError(f"checkpoint board: {err}") from err
        if self.board.run_id != self.state.run_id:
            raise HarnessError(
                f"checkpoint board run_id {self.board.run_id!r} does not match state {self.state.run_id!r}"
            )
        if len(self.state.head_hash) != 64:
            raise HarnessError("checkpoint state head_hash is required")

    def canonical_json(self) -> bytes:
        return canonical_json(
            {
                "schema_version": self.schema_version,
                "state": self.state,
                "board": self.board,
            }
        )

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())


# --- target -------------------------------------------------------------------


class IsolationMode:
    CALLER_MANAGED = "caller_managed"


@dataclass
class Mount:
    source: str
    destination: str
    read_only: bool = False


@dataclass
class Task:
    id: str
    objective: str
    accept_pattern: str = ""


@dataclass
class TargetRuntime:
    container_name: str = ""
    network: str = ""
    egress_proxy: str = ""
    compose_project: str = ""
    compose_file: str = ""
    compose_override: str = ""


@dataclass
class TargetSpec:
    id: str
    isolation: str
    addresses: list[str] = field(default_factory=list)


@dataclass
class TargetBinding:
    target_id: str
    isolation: str = ""
    addresses: list[str] = field(default_factory=list)
    runtime: Optional[TargetRuntime] = None


@dataclass
class ResourceSpec:
    cpus: str = ""
    memory: str = ""
    pids_limit: int = 0


@dataclass
class AgentDescriptor:
    """Runtime-independent portion of an agent (Go ``AgentDescriptor``).

    Command/env/cap lists live only when declared so the manifest digest omits
    empty ones the way Go ``omitempty`` does.
    """

    id: str
    image: str = ""
    command: list[str] = field(default_factory=list)
    env: dict[str, str] = field(default_factory=dict)
    env_from: list[str] = field(default_factory=list)
    mounts: list[Mount] = field(default_factory=list)
    network: str = ""
    cap_add: list[str] = field(default_factory=list)
    resources: ResourceSpec = field(default_factory=ResourceSpec)
    runtime: Any = None


@dataclass
class VerifierDescriptor:
    id: str
    config_digest: str = ""


def target_fingerprint(target: TargetSpec) -> str:
    return target.id.strip()


def validate_target_binding(spec: TargetSpec, binding: TargetBinding) -> None:
    identity = target_fingerprint(spec)
    if not identity:
        raise HarnessError("target.id is required")
    if binding.target_id.strip() != identity:
        raise HarnessError(
            f"target binding id {binding.target_id!r} does not match authorized target {identity!r}"
        )
    isolation = binding.isolation or spec.isolation
    if isolation != spec.isolation:
        raise HarnessError(
            f"target binding isolation {isolation!r} does not match authorized isolation {spec.isolation!r}"
        )


def _target_host(value: str) -> str:
    value = value.strip()
    if "://" in value:
        from urllib.parse import urlparse

        parsed = urlparse(value)
        if parsed.hostname:
            return parsed.hostname.lower()
    if ":" in value:
        from urllib.parse import urlparse

        parsed = urlparse("//" + value)
        if parsed.hostname:
            return parsed.hostname.lower()
    return value.lower()


def authorize_target(value: str, target: TargetBinding) -> bool:
    value = value.strip()
    if not value:
        return False
    if value.lower() == target.target_id.lower():
        return True
    value_host = _target_host(value)
    for address in target.addresses:
        if value.lower() == address.lower():
            return True
        if value_host and value_host.lower() == _target_host(address).lower():
            return True
    return False


# --- redaction ----------------------------------------------------------------

_SECRET_MARKERS = ("password=", "token=", "benchmark_token", "authorization: bearer")


class Redactor:
    """Redacts registered secret values, never a value's shape.

    A recovered flag is the deliverable, so ``flag{...}`` is not a secret.
    """

    def __init__(self, *values: str) -> None:
        seen: set[str] = set()
        unique: list[str] = []
        for value in values:
            if not value or value in seen:
                continue
            seen.add(value)
            unique.append(value)
        unique.sort(key=len, reverse=True)
        self.values = unique

    def redact(self, value: str) -> str:
        for secret in self.values:
            value = value.replace(secret, REDACTED_VALUE)
        return value

    def contains(self, value: str) -> bool:
        if any(secret in value for secret in self.values):
            return True
        lowered = value.lower()
        return any(marker in lowered for marker in _SECRET_MARKERS)

    def redact_json(self, value: bytes) -> bytes:
        if not value:
            return value
        try:
            decoded = json.loads(value)
        except json.JSONDecodeError:
            return self.redact(value.decode("utf-8", "replace")).encode()
        return json.dumps(self._redact_value(decoded), separators=(",", ":"), ensure_ascii=False).encode()

    def _redact_value(self, value: Any) -> Any:
        if isinstance(value, str):
            return self.redact(value)
        if isinstance(value, list):
            return [self._redact_value(item) for item in value]
        if isinstance(value, dict):
            redacted: dict[str, Any] = {}
            for original in sorted(value):
                key = self.redact(str(original))
                candidate = key
                suffix = 2
                while candidate in redacted:
                    candidate = f"{key}#{suffix}"
                    suffix += 1
                redacted[candidate] = self._redact_value(value[original])
            return redacted
        return value


def evidence_digest(evidence: Any) -> str:
    if evidence in (None, b"", ""):
        return ""
    if isinstance(evidence, (bytes, bytearray)):
        try:
            value = json.loads(evidence)
        except json.JSONDecodeError as err:
            raise HarnessError("evidence is not valid JSON") from err
    else:
        value = evidence
    return sha256_hex(canonical_json(value))
