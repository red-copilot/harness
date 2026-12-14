"""Typed RPC protocol errors.

Each detectable transport failure has its own type, so callers can tell a
malformed frame from a closed process without matching message strings."""

from __future__ import annotations

from ...core import HarnessError

__all__ = [
    "RPCError",
    "RPCProtocolError",
    "RPCFrameTooLargeError",
    "RPCCommandError",
    "RPCTimeoutError",
    "RPCClosedError",
]

class RPCError(HarnessError):
    """Base class for Pi RPC failures (typed, fail-closed)."""


class RPCProtocolError(RPCError):
    """Malformed framing, invalid configuration or an unexpected record."""


class RPCFrameTooLargeError(RPCProtocolError):
    """A single RPC frame exceeded the configured byte bound."""

    def __init__(self, limit: int) -> None:
        self.limit = limit
        super().__init__(f"rpc frame exceeds {limit} bytes")


class RPCCommandError(RPCError):
    """Pi answered a command with ``success: false``."""

    def __init__(self, message: str) -> None:
        self.message = message
        super().__init__(message)


class RPCTimeoutError(RPCError):
    """A command did not answer before the caller's timeout."""


class RPCClosedError(RPCError):
    """The session/process closed before the operation could complete."""
