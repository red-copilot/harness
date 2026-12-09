"""Typed fail-closed errors for the v6 domain.

Go returns plain ``error`` values from this package. The Python port keeps the
same fail-closed behaviour but tags each rejection so callers can distinguish a
corrupt chain from a bad argument. Every class derives from
``red_harness.core.HarnessError``.
"""

from __future__ import annotations

from ..core import HarnessError


class V6Error(HarnessError):
    """Base error for every v6 rejection."""


class ValidationError(V6Error):
    """A domain value or transition is malformed or illegal."""


class ChainError(V6Error):
    """The event chain is corrupt, discontinuous or tampered with."""


class UnknownEventType(V6Error):
    """The event type is not part of the v6 vocabulary."""


class SchemaVersionError(V6Error):
    """The event schema version is not supported."""


class ProjectionError(V6Error):
    """An event cannot be applied to the projection."""


class IdempotencyError(V6Error):
    """A command record is invalid or the index was used incorrectly."""


class ScopeDenial(V6Error):
    """A non-leaking scope decision.

    ``reason`` is one of the stable ``ScopeReason*`` constants and is also the
    string form of the error, matching Go's ``(*ScopeDenial).Error``.
    """

    def __init__(self, reason: str = "") -> None:
        self.reason = reason or ""
        super().__init__(self._message())

    def _message(self) -> str:
        if not self.reason.strip():
            return "scope_target_denied"
        return self.reason

    @property
    def Reason(self) -> str:  # noqa: N802 - mirrors the Go field name
        return self.reason

    def Error(self) -> str:  # noqa: N802 - mirrors the Go method name
        return self._message()

    def __str__(self) -> str:
        return self._message()
