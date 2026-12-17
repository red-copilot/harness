"""Objective completion checks for the Run controller.

Python port of ``engine/kernel/objective.go``. A proven goal is a candidate,
not the end: an arena with several flags keeps going until the verifier says
the objective is complete. This module asks the verifier how much is done and
decides whether the Run should close or the planner should keep working.

It is a set of functions over the controller (the Go methods live on
``activeRun``) so the controller module stays about the loop.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Optional

from ..core import HarnessError, Verdict
from ..core.blackboard import ObjectiveStatus
from ..journal import RecordType
from .entries import Entry

__all__ = [
    "ObjectiveState",
    "check_objective",
    "incomplete_message",
    "judge_on_timeout",
    "objective_progress",
    "objective_status",
    "restore_objective_state",
    "verdict_progress",
]

# defaultMaxPartialRounds bounds how many times a partial verdict may send the
# Run back to work. Without it a verifier that never reports completion turns
# the loop into an expensive treadmill.
DEFAULT_MAX_PARTIAL_ROUNDS = 2


@dataclass
class ObjectiveState:
    """The verified completion state (Go ``objectiveState``)."""

    checked: bool = False
    complete: bool = False
    accepted: int = 0
    total: int = 0
    rounds: int = 0
    since_rev: int = 0


def check_objective(controller: Any) -> bool:
    """Ask the verifier how much of the objective is done.

    Returns ``True`` when the Run should end (complete, unjudgeable, refused,
    or out of rounds) and ``False`` when the verdict was partial and the
    planner should keep working. Raises on a verifier error, which the caller
    treats as a control error.
    """
    state: ObjectiveState = controller.objective
    board = controller.writer.board_snapshot()
    if not board.goals_met():
        # A goal_candidate is a request to verify, not proof. Do not spend a
        # verifier call or publish a result until the required graph evidence
        # is present; finalization will fail this Run closed.
        state.complete = True
        return True
    if controller.spec.verifier is None:
        state.complete = True
        return True
    if state.rounds >= DEFAULT_MAX_PARTIAL_ROUNDS:
        state.complete = True
        return True
    board = controller.writer.board_snapshot()
    if state.checked and board.revision <= state.since_rev:
        # Nothing new since the last partial verdict. The candidate is cleared
        # so the same evidence is not re-submitted, but the Run must still make
        # progress. Waiting on a situation change is not enough: with
        # ``planner_heartbeat`` disabled the signature never changes and the
        # loop would idle forever.
        controller.goal_candidate = False
        controller.planned_situation = ""
        state.rounds += 1
        controller.writer.clear_goal_candidate(controller.now())
        if state.rounds >= DEFAULT_MAX_PARTIAL_ROUNDS:
            # The verifier has now seen the same evidence twice and still calls
            # the objective partial. There is nothing more to submit, so the
            # honest outcome is stagnation rather than an open loop.
            state.complete = True
            controller._stagnate(
                "the verifier reported a partial objective and no new evidence arrived"
            )
            return True
        return False

    ok, verdict, _message, err = controller.run_optional_verifier()
    if err is not None:
        raise err
    if verdict is None or not ok or not verdict.success:
        state.complete = True
        controller.cached_verdict = verdict
        return True

    accepted, total, complete = verdict_progress(verdict)
    state.accepted, state.total = accepted, total
    if complete:
        state.complete = True
        controller.cached_verdict = verdict
        return True

    state.checked = True
    state.rounds += 1
    state.since_rev = board.revision
    controller.goal_candidate = False
    # The objective is only partly done, so the planner owes new work. Clearing
    # the planned marker is what wakes it: the situation signature does not
    # change when a goal candidate is rejected, so without this the loop would
    # wait for an observation that the next Intent has not produced yet.
    controller.planned_situation = ""
    now = controller.now()
    controller.writer.clear_goal_candidate(
        now,
        Entry(
            RecordType.OBJECTIVE_PARTIAL,
            {
                "accepted": accepted,
                "total": total,
                "rounds": state.rounds,
                "at": now,
            },
        ),
    )
    if state.rounds >= DEFAULT_MAX_PARTIAL_ROUNDS:
        # The last submission already arrived; there is no round left to spend
        # on new work, so close honestly instead of asking for more.
        state.complete = True
        controller._stagnate(
            f"partial {accepted}/{total}: the verifier never confirmed completion"
        )
        return True
    return False


def objective_progress(verdict: Optional[Verdict]) -> tuple[int, int]:
    """Read ``accepted/total`` from the verdict.

    A partial verdict without a progress string is treated as one of two: the
    Run continues, but the report never claims a number the verifier did not
    give.
    """
    progress = str(getattr(verdict, "progress", "") or "").strip()
    if progress:
        left, separator, right = progress.partition("/")
        if separator:
            try:
                accepted = int(left.strip())
                total = int(right.strip())
            except ValueError:
                return 1, 2
            if total > 0:
                return accepted, total
    return 1, 2


def incomplete_message(verdict: Optional[Verdict]) -> str:
    """Why a verifier verdict cannot confirm the objective, or ``""``.

    ``success`` means "what I saw was accepted"; ``complete`` means "the whole
    objective is done". A multi-flag verifier sets the first as soon as one flag
    lands and the second only when the last one does, so a graph proof still
    needs this check before it can be called a success. Kept as a function so
    the finish phase and its tests share one spelling of the rule.
    """
    if verdict is None or not verdict.success:
        return ""
    accepted, total, complete = verdict_progress(verdict)
    if complete:
        return ""
    return (
        f"partial {accepted}/{total}: the verifier has not confirmed "
        "the whole objective"
    )


def verdict_progress(verdict: Optional[Verdict]) -> tuple[int, int, bool]:
    """Read accepted/total and decide whether the objective is complete.

    A verdict without a total is complete: the verifier already said so, and
    the fallback count never overrides that.
    """
    accepted, total = objective_progress(verdict)
    complete_flag = getattr(verdict, "complete", None)
    if complete_flag is not None:
        return accepted, total, bool(complete_flag)
    # An explicit ``complete`` wins; without it, an accepted/total progress
    # string that reports fewer accepted than total is partial, never complete.
    progress = str(getattr(verdict, "progress", "") or "").strip()
    if progress:
        left, separator, right = progress.partition("/")
        if separator:
            try:
                parsed_accepted = int(left.strip())
                parsed_total = int(right.strip())
            except ValueError:
                parsed_accepted = parsed_total = 0
            if parsed_total > 0:
                return parsed_accepted, parsed_total, parsed_accepted >= parsed_total
    # No parseable progress string: the fallback counts never override an
    # otherwise successful verdict.
    return accepted, total, True


def objective_status(controller: Any) -> Optional[ObjectiveStatus]:
    state: ObjectiveState = controller.objective
    if not state.checked and not state.complete:
        return None
    accepted, total = state.accepted, state.total
    if total == 0:
        if state.complete:
            return ObjectiveStatus(accepted=1, total=1, complete=True)
        return None
    return ObjectiveStatus(accepted=accepted, total=total, complete=state.complete)


def restore_objective_state(records: Any) -> ObjectiveState:
    """Rebuild the partial-objective ledger from ``objective.partial`` records.

    ``ObjectiveState`` lives in process memory. Without this restore a crashed
    Run comes back with ``rounds = 0`` and a verifier that keeps answering
    "partial" gets a fresh allowance on every restart — a budget the Run was
    never granted. The journal already stores the round count, so the restore
    reads it back rather than adding a field.

    A record that cannot be decoded fails closed: dropping it would make the
    next partial verdict look like the first one.
    """
    state = ObjectiveState()
    for record in records:
        if getattr(record, "type", "") != RecordType.OBJECTIVE_PARTIAL:
            continue
        payload = getattr(record, "payload", None)
        if not isinstance(payload, dict):
            raise HarnessError("objective.partial payload is not an object")
        accepted, total, rounds = (
            payload.get("accepted"),
            payload.get("total"),
            payload.get("rounds"),
        )
        if not all(isinstance(value, int) and value >= 0 for value in (accepted, total, rounds)):
            raise HarnessError("objective.partial payload is malformed")
        # The last record wins: it is the most recent partial verdict, so its
        # counters are the ones a restart must continue from.
        state.checked = True
        state.accepted = accepted
        state.total = total
        state.rounds = rounds
    return state


def judge_on_timeout(controller: Any) -> Optional[tuple[str, Optional[Verdict], str]]:
    """Give the verifier one last look after the wall clock expired.

    Returns ``None`` when there is nothing to judge, so the caller keeps the
    plain timeout outcome. Note: the Python Runner does not impose a run wall
    time, so this hook is not on the live path (kept for parity; documented in
    the controller module).
    """
    if controller.spec.verifier is None or controller.cached_verdict is not None:
        return None
    board = controller.writer.board_snapshot()
    if not board.goals_met() or not board.artifacts:
        return None
    ok, verdict, _message, err = controller.run_optional_verifier()
    if err is not None or verdict is None or not ok or not verdict.success:
        return None
    controller.cached_verdict = verdict
    accepted, total, complete = verdict_progress(verdict)
    controller.objective.accepted, controller.objective.total = accepted, total
    if complete:
        controller.objective.complete = True
        return "succeeded", verdict, ""
    controller.objective.checked = True
    return (
        "failed",
        verdict,
        f"partial {accepted}/{total}: run wall time exceeded",
    )
