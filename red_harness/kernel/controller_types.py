"""Shared result types and tuning constants for the Run controller mixins."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Optional

from ..core import HarnessError, Intent, IntentAttempt, Usage

# Native Pi events that are streaming presentation detail, not audit facts
# (Go ``eventSink`` filter).
_STREAMING_EVENTS = frozenset(
    ("message_update", "message_start", "tool_execution_update", "entry_appended")
)


_DEFAULT_POLL_INTERVAL = 0.020


_DEFAULT_SETTLE_GRACE = 20.0


_DEFAULT_DRAIN_TIMEOUT = 3.0


#: Upper bound on one session's abort during teardown. A settled pi process may
#: never acknowledge the abort command; without a bound, finalization waits
#: forever and the container is never released.
_DEFAULT_TEARDOWN_TIMEOUT = 5.0


_DEFAULT_STAGNATION_ROUNDS = 3


class ControllerError(HarnessError):
    """Raised when the controller cannot drive a Run and must fail closed."""


@dataclass
class AttemptResult:
    """One settled attempt handed back to the loop (Go ``attemptResult``)."""

    intent: Intent
    attempt: IntentAttempt
    report: Any
    conclusion: str
    usage: Usage
    err: Optional[BaseException] = None


@dataclass
class ReasonResult:
    """One settled planner turn handed back to the loop (Go ``reasonResult``)."""

    report: Any
    board_revision: int
    free_slots: int
    usage: Usage
    err: Optional[BaseException] = None


@dataclass
class ActiveSlot:
    """One occupied Executor slot (Go ``activeSlot``)."""

    intent: Intent
    attempt: IntentAttempt
    token: Any = None
    cancel_reason: str = ""
