"""Minimal ``.env`` loader (port of ``internal/cli/dotenv.go``).

It supplements the process environment without overriding values the caller
already supplied. ``.env`` stays gitignored and must never be committed.
"""

from __future__ import annotations

import os
import re
from pathlib import Path

from .core import HarnessError

_ENV_NAME = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


def load_env_file(path: str | Path = ".env") -> None:
    candidate = Path(path)
    if not candidate.exists():
        return
    try:
        text = candidate.read_text(encoding="utf-8")
    except OSError as err:
        raise HarnessError(f"open env file: {err}") from err
    assignments: list[tuple[str, str]] = []
    for number, line in enumerate(text.splitlines(), start=1):
        try:
            parsed = parse_env_line(line)
        except ValueError as err:
            raise HarnessError(f"parse env file line {number}: {err}") from err
        if parsed is not None:
            assignments.append(parsed)
    for key, value in assignments:
        if key in os.environ:
            continue
        os.environ[key] = value


def parse_env_line(line: str) -> tuple[str, str] | None:
    """Return one assignment, or None for blanks/comments."""
    line = line.strip()
    if not line or line.startswith("#"):
        return None
    if line.startswith("export "):
        line = line[len("export ") :].strip()
    key, sep, value = line.partition("=")
    if not sep:
        raise ValueError("missing '='")
    key = key.strip()
    if not _ENV_NAME.match(key):
        raise ValueError("invalid variable name")
    value = value.strip()
    if len(value) >= 2 and value[0] == "'" and value[-1] == "'":
        value = value[1:-1]
    elif len(value) >= 2 and value[0] == '"' and value[-1] == '"':
        value = _unquote_double(value[1:-1])
    return key, value


_ESCAPES = {"n": "\n", "t": "\t", "r": "\r", '"': '"', "\\": "\\", "0": "\0"}


def _unquote_double(inner: str) -> str:
    """Unescape a double-quoted value (Go ``strconv.Unquote`` subset)."""
    out: list[str] = []
    index = 0
    while index < len(inner):
        char = inner[index]
        if char == "\\":
            if index + 1 >= len(inner):
                raise ValueError("invalid quoted value")
            escaped = inner[index + 1]
            if escaped not in _ESCAPES:
                raise ValueError("invalid quoted value")
            out.append(_ESCAPES[escaped])
            index += 2
            continue
        out.append(char)
        index += 1
    return "".join(out)
