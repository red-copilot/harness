"""Immutable terminal run snapshot.

Python port of ``core/result.go``. ``RunResult`` is derived from the persisted
state and board, never from uncommitted work; ``result_from`` projects them the
way Go ``ResultFrom`` does.

``Board`` lives in :mod:`red_harness.journal` in this port (the Go core package
holds it); it is imported only for type checking so this module stays free of a
runtime import cycle.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import TYPE_CHECKING, Optional

from .core import (
    Artifact,
    Claim,
    Intent,
    IntentAttempt,
    Observation,
    Usage,
    Verdict,
)

if TYPE_CHECKING:  # pragma: no cover - typing only
    from .core import State
    from .journal import Board

__all__ = ["RunResult", "result_from"]


@dataclass
class RunResult:
    """The immutable terminal snapshot the kernel returns."""

    run_id: str = ""
    phase: str = ""
    outcome: str = ""
    verdict: Optional[Verdict] = None
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    usage: Usage = field(default_factory=Usage)
    error: str = ""
    started_at: Optional[datetime] = None
    finished_at: Optional[datetime] = None


def result_from(state: "State", board: "Board", verdict: Optional[Verdict]) -> RunResult:
    """Project a terminal state and board into a ``RunResult``.

    Like Go, the board slices are referenced directly; the caller owns them and
    treats the result as read-only.
    """
    return RunResult(
        run_id=state.run_id,
        phase=state.phase,
        outcome=state.outcome,
        verdict=verdict,
        claims=board.claims,
        intents=board.intents,
        attempts=board.attempts,
        observations=board.observations,
        artifacts=board.artifacts,
        usage=state.usage,
        error=state.error,
        started_at=state.started_at,
        finished_at=state.finished_at,
    )
