"""Convert a panic at a thread/goroutine root into an error.

Python port of ``engine/kernel/safego.go``. A recovered panic (any unexpected
``BaseException``) is fatal: the Run must fail closed instead of leaving a
half-open journal. Unlike Go there is no ``recover``; :func:`run_safely`
catches the exception and re-raises it as :class:`PanicError`.

``KeyboardInterrupt`` and ``SystemExit`` are re-raised unchanged: they are
control signals of the host process, not a Run panic.
"""

from __future__ import annotations

import traceback
from typing import Any, Callable, TypeVar

__all__ = ["PanicError", "capture_panic", "is_panic", "run_safely"]

T = TypeVar("T")


class PanicError(Exception):
    """Marks a recovered panic; unlike a turn failure it is fatal."""

    def __init__(self, detail: str) -> None:
        self.detail = detail
        super().__init__("panic: " + detail)


def is_panic(error: BaseException) -> bool:
    return isinstance(error, PanicError)


def capture_panic(error: BaseException) -> PanicError:
    """Wrap a raised exception (and its stack) as a :class:`PanicError`."""
    detail = "".join(
        traceback.format_exception(type(error), error, error.__traceback__)
    )
    return PanicError(detail)


def run_safely(fn: Callable[[], T]) -> T:
    """Run ``fn``, converting any panic into a :class:`PanicError`.

    Never swallows: the exception is always converted and raised. Host control
    signals (``KeyboardInterrupt``/``SystemExit``) propagate untouched.
    """
    try:
        return fn()
    except (KeyboardInterrupt, SystemExit):
        raise
    except BaseException as error:  # noqa: BLE001 - panic boundary by design
        raise capture_panic(error) from error
