"""Dispatch rate limiting for ``scope.max_rate_per_minute``.

The scope manifest used to carry this number without an execution point. It
now has one: before an Intent is claimed, the controller asks this limiter
whether the Run may dispatch another attempt inside the trailing minute. The
limiter owns no clock and no I/O; the controller passes its own ``now`` so the
behaviour is testable with a fake clock.

A refusal is not an abandonment: the Intent stays open, the controller records
``scope.rate_limited`` once per Intent per window, and the loop retries on a
later tick.
"""

from __future__ import annotations

from collections import deque
from datetime import datetime, timedelta
from typing import Deque, Iterable

__all__ = ["DispatchRateLimiter", "RATE_WINDOW"]

#: One minute, matching the manifest field's name. Not configurable: a tick or
#: window not stated by the manifest would be a parameter the operator cannot
#: see.
RATE_WINDOW = timedelta(minutes=1)


class DispatchRateLimiter:
    """Sliding-window limiter over dispatch timestamps.

    ``limit <= 0`` means the manifest did not cap the rate, so every dispatch
    is allowed. ``allow`` only records a timestamp when it returns ``True``; a
    refused dispatch consumes nothing.
    """

    def __init__(self, limit: int) -> None:
        self._limit = max(int(limit), 0)
        self._marks: Deque[datetime] = deque()

    @property
    def limit(self) -> int:
        return self._limit

    def seed(self, timestamps: Iterable[datetime]) -> None:
        """Adopt dispatches recorded before a restart (resume).

        ``allow`` expects the deque in time order; sorting here keeps the
        prune correct when the journaled marks arrive out of order.
        """
        if self._limit <= 0:
            return
        self._marks = deque(sorted(timestamps))

    def window_index(self, now: datetime) -> int:
        """Coarse bucket used to record a refusal once per window."""
        return int(now.timestamp() // RATE_WINDOW.total_seconds())

    def would_allow(self, now: datetime) -> bool:
        """Answer without recording a dispatch, for a pre-dispatch fast path."""
        if self._limit <= 0:
            return True
        self._prune(now)
        return len(self._marks) < self._limit

    def allow(self, now: datetime) -> bool:
        if not self.would_allow(now):
            return False
        if self._limit <= 0:
            return True
        self._marks.append(now)
        return True

    def retry_after(self, now: datetime) -> float:
        """Seconds until the oldest mark leaves the window (0 when unblocked)."""
        if self._limit <= 0:
            return 0.0
        self._prune(now)
        if len(self._marks) < self._limit:
            return 0.0
        remaining = (self._marks[0] + RATE_WINDOW - now).total_seconds()
        return max(remaining, 0.0)

    def _prune(self, now: datetime) -> None:
        cutoff = now - RATE_WINDOW
        while self._marks and self._marks[0] <= cutoff:
            self._marks.popleft()
