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

from ..core.blackboard import ObjectiveStatus
from ..core import Verdict
from ..journal import RecordType
from .entries import Entry

__all__ = [
    "ObjectiveState",
    "check_objective",
    "judge_on_timeout",
    "objective_progress",
    "objective_status",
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
    if controller.spec.verifier is None:
        # No verifier means the graph is the only authority; keep the old path.
        state.complete = True
        return True
    if state.rounds >= DEFAULT_MAX_PARTIAL_ROUNDS:
        state.complete = True
        return True
    board = controller.writer.board_snapshot()
    if state.checked and board.revision <= state.since_rev:
        # Nothing new since the last partial verdict. Keep the Run open so the
        # planner can propose the next step, but do not re-submit the same
        # evidence to the arena.
        controller.goal_candidate = False
        return False

    ok, verdict, _message, err = controller.run_optional_verifier()
    if err is not None:
        raise err
    if verdict is None or not ok or not verdict.success:
        state.complete = True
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
    now = controller.now()
    controller.writer.append(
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


def verdict_progress(verdict: Optional[Verdict]) -> tuple[int, int, bool]:
    """Read accepted/total and decide whether the objective is complete.

    A verdict without a total is complete: the verifier already said so, and
    the fallback count never overrides that.
    """
    accepted, total = objective_progress(verdict)
    complete_flag = getattr(verdict, "complete", None)
    complete = (
        complete_flag is None
        or bool(complete_flag)
        or total == 0
        or accepted >= total
    )
    return accepted, total, complete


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
    if not board.artifacts:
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
