"""Run lifecycle: Phase/Outcome, State, Transition and verdict validation."""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from .errors import HarnessError, TerminalRun
from .util import _blank, _utc

__all__ = [
    "Phase",
    "Outcome",
    "RunPhase",
    "VerdictAuthority",
    "VerificationLevel",
    "TransitionKind",
    "Usage",
    "ClaimVerdict",
    "Verdict",
    "validate_success_verdict",
    "validate_success_verdict_with_policy",
    "State",
    "Transition",
    "advance",
    "validate_run_state",
    "validate_run_transition",
]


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
    """Only a verifier or the exploration graph may declare success.

    The type checks are part of the authority, not input hygiene. A verifier is
    an external process; ``{"success": "false"}`` is a truthy string, and a
    verdict carrying ``complete: false`` describes an objective that is only
    partly done. Neither may be recorded as a success, so this is the one place
    both a graph verdict and a verifier verdict have to pass.
    """
    if verdict is None or not verdict.success:
        raise HarnessError("success requires a successful verdict")
    if not isinstance(verdict.success, bool):
        raise HarnessError(
            f"success must be a boolean, have {type(verdict.success).__name__}"
        )
    if verdict.complete is not None and not isinstance(verdict.complete, bool):
        raise HarnessError(
            f"complete must be a boolean, have {type(verdict.complete).__name__}"
        )
    if verdict.complete is False:
        raise HarnessError(
            "the objective is not complete; a partial verdict is not success"
        )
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
    if isinstance(verdict.level, bool) or not isinstance(verdict.level, int):
        raise HarnessError(
            f"verdict level must be an integer, have {type(verdict.level).__name__}"
        )
    if not VerificationLevel.valid(verdict.level):
        raise HarnessError(f"verdict level {verdict.level} is invalid")
    if isinstance(verdict.score, bool) or not isinstance(verdict.score, (int, float)):
        raise HarnessError(
            f"verdict score must be a number, have {type(verdict.score).__name__}"
        )
    if not math.isfinite(verdict.score):
        raise HarnessError("verdict score must be finite")
    seen: set[str] = set()
    for index, claim in enumerate(verdict.claims):
        if not claim.claim_id:
            raise HarnessError(f"verdict claim {index} has no claim id")
        if claim.claim_id in seen:
            raise HarnessError(f"verdict claim {claim.claim_id!r} is duplicated")
        seen.add(claim.claim_id)
        if isinstance(claim.level, bool) or not isinstance(claim.level, int):
            raise HarnessError(
                f"verdict claim {claim.claim_id!r} level must be an integer"
            )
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
