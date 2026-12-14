"""Strict decoding helpers shared by the run configuration schema."""

from __future__ import annotations

import re
from datetime import datetime, timezone
from typing import Any

from ..core import HarnessError


def _reject_unknown(data: dict, allowed: set[str], where: str) -> None:
    unknown = sorted(set(data) - allowed)
    if unknown:
        raise HarnessError(f"decode config: unknown field {unknown[0]!r} in {where}")


def _config_string_list(data: dict, key: str) -> list[str]:
    raw = data.get(key) or []
    if not isinstance(raw, list) or not all(isinstance(item, str) for item in raw):
        raise HarnessError(f"decode config: {key} must be a list of strings")
    return list(raw)


def _duration_seconds(value: Any) -> float:
    """Decode a Go ``time.Duration``: integer nanoseconds or a unit string."""
    if value is None:
        return 0.0
    if isinstance(value, bool):
        raise HarnessError("duration must be a number or a unit string")
    if isinstance(value, (int, float)):
        return float(value) / 1e9
    if isinstance(value, str):
        text = value.strip()
        if not text:
            return 0.0
        # Go duration syntax: sequence of decimal numbers with unit suffixes.
        units = {
            "ns": 1e-9,
            "us": 1e-6,
            "\u00b5s": 1e-6,
            "ms": 1e-3,
            "s": 1.0,
            "m": 60.0,
            "h": 3600.0,
        }
        total = 0.0
        pos = 0
        pattern = re.compile(r"([0-9]*\.?[0-9]+)(ns|us|\u00b5s|ms|s|m|h)")
        for match in pattern.finditer(text):
            if match.start() != pos:
                raise HarnessError(f"invalid duration {value!r}")
            total += float(match.group(1)) * units[match.group(2)]
            pos = match.end()
        if pos != len(text):
            raise HarnessError(f"invalid duration {value!r}")
        return total
    raise HarnessError(f"invalid duration {value!r}")


def _parse_rfc3339(value: str) -> datetime:
    text = value.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        parsed = datetime.fromisoformat(text)
    except ValueError as err:
        raise HarnessError(f"invalid RFC3339 time {value!r}") from err
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)
