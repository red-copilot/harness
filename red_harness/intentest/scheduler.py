"""Intentest task scheduling policy.

The paper's scheduler runs three task kinds on a fixed tick:

``bootstrap``
    Initial state only: broad scanning before any fact exists.
``explore``
    The regular unit of work; highest priority.
``reason``
    Global planning, woken only when no unclaimed Explore task exists and new
    information (a fact or an operator prompt) arrived.

The Python kernel already has the executor slots and the atomically written
frontier, so this module carries the *policy* rather than a separate queue:
:func:`reason_allowed` is the exact gate the controller loop applies, and
:func:`pick_open_intent` is the deterministic Explore ordering (oldest open
Intent, then id). The paper's multi-node load balancer is deliberately not
modelled: a Run here has a fixed number of local Executor sessions with
capacity one, so there is no node pool to score. A failure count is not a
sort key either; the paper does not publish one, and retry limits stay on
``max_attempts_per_intent``.

``Lease`` is the heartbeat model behind claimed Intents. A claim that is not
renewed before ``expires_at`` returns the Intent to the frontier; the kernel's
attempt timeout and resume normalisation are the two places that enforce it.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Iterable, Optional

from ..core import IntentState


class TaskKind:
    BOOTSTRAP = "bootstrap"
    EXPLORE = "explore"
    REASON = "reason"


# Explore is the regular priority. Bootstrap exists only before facts do, and
# Reason is the lowest priority because it is the most expensive turn.
_PRIORITY = {
    TaskKind.EXPLORE: 0,
    TaskKind.BOOTSTRAP: 1,
    TaskKind.REASON: 2,
}


@dataclass(frozen=True)
class Task:
    """One schedulable unit. ``created_at`` is seconds; order is stable."""

    kind: str
    intent_id: str = ""
    created_at: float = 0.0

    def __post_init__(self) -> None:
        if self.kind not in _PRIORITY:
            raise ValueError(f"unknown task kind {self.kind!r}")


def order_tasks(tasks: Iterable[Task]) -> list[Task]:
    """Explore first, then bootstrap, then reason; ties in arrival order."""
    return sorted(tasks, key=lambda task: (_PRIORITY[task.kind], task.created_at))


def reason_allowed(*, frontier_open: bool, in_flight: bool, new_input: bool) -> bool:
    """The Reason gate: no unclaimed Explore work, no turn in flight, new state.

    A Reason turn while an Intent is open duplicates work: the frontier already
    names the next action. A Reason turn without new information re-plans the
    same board and burns budget. ``planner_heartbeat`` supplies ``new_input``
    when the situation signature is unchanged for too long.
    """
    return not in_flight and not frontier_open and new_input


def choose_task(
    tasks: Iterable[Task],
    *,
    frontier_open: bool = False,
    reason_in_flight: bool = False,
    new_input: bool = False,
) -> Optional[Task]:
    """Return the highest-priority admissible task, or ``None``.

    Explore tasks are always admissible. A bootstrap task is only admissible
    when nothing else is pending. Reason is filtered by :func:`reason_allowed`.
    """
    ordered = order_tasks(tasks)
    for task in ordered:
        if task.kind == TaskKind.EXPLORE:
            return task
        if task.kind == TaskKind.BOOTSTRAP:
            return task
        if task.kind == TaskKind.REASON and reason_allowed(
            frontier_open=frontier_open,
            in_flight=reason_in_flight,
            new_input=new_input,
        ):
            return task
    return None


def pick_open_intent(intents: Iterable[object]) -> Optional[object]:
    """Oldest open Intent first; ``id`` breaks ties deterministically.

    Board order is insertion order today, which is already stable. Sorting by
    ``created_at`` keeps that guarantee if a future record inserts out of
    order, and makes the frontier order independent of dict/set iteration.
    Failed attempts do not reorder the frontier: Intentest does not publish a
    failure penalty, and ``max_attempts_per_intent`` is what abandons an Intent.
    """
    open_intents = [intent for intent in intents if getattr(intent, "state", "") == IntentState.OPEN]
    if not open_intents:
        return None
    return min(
        open_intents,
        key=lambda intent: (
            getattr(intent, "created_at", None) is None,
            getattr(intent, "created_at", None) or 0,
            getattr(intent, "id", ""),
        ),
    )


@dataclass
class Lease:
    """A heartbeat lease on a claimed Intent.

    ``expiry`` is a monotonic timestamp. The writer that holds the lease
    renews it with :meth:`heartbeat`; a different worker may reclaim the
    Intent once :meth:`expired` is true.
    """

    intent_id: str
    worker_id: str
    expires_at: float
    ttl: float

    def heartbeat(self, now: float) -> None:
        self.expires_at = now + self.ttl

    def expired(self, now: float) -> bool:
        return now >= self.expires_at

    def reclaim(self, worker_id: str, now: float) -> None:
        self.worker_id = worker_id
        self.heartbeat(now)
