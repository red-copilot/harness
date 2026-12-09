"""Identifier rules shared by adapters that hand names to Docker and Pi RPC.

Python port of ``internal/naming/naming.go``. The rule is deliberately
byte-for-byte compatible with the Go implementation because both the Docker
backend and the Pi RPC session derive names from it: ASCII letters, digits,
``-`` and ``_`` are kept, every other code point becomes ``_``, and an input
that yields nothing falls back to the caller's default.
"""

from __future__ import annotations

__all__ = ["identifier"]


def identifier(value: str, fallback: str) -> str:
    """Map an arbitrary value onto the Docker/Pi-safe character set.

    Every rune outside ``[A-Za-z0-9_-]`` becomes ``_``. An empty result
    (including an empty input) returns ``fallback``.
    """

    out: list[str] = []
    for char in value:
        if (
            "a" <= char <= "z"
            or "A" <= char <= "Z"
            or "0" <= char <= "9"
            or char == "-"
            or char == "_"
        ):
            out.append(char)
        else:
            out.append("_")
    if not out:
        return fallback
    return "".join(out)
