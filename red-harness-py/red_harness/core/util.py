"""Canonical encoding, UTC and blank-value helpers."""

from __future__ import annotations

import hashlib
import json
from dataclasses import fields, is_dataclass
from datetime import datetime, timezone
from typing import Any, Optional

__all__ = [
    "dataclass_dict",
    "canonical_json",
    "sha256_hex",
]


def _blank(value: Optional[str]) -> bool:
    return value is None or str(value).strip() == ""

def _utc(value: datetime) -> datetime:
    if value.tzinfo is None:
        return value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)

def _is_empty(value: Any) -> bool:
    """Go ``omitempty`` / ``IsZero``: None, empty dict/list/str/bytes, and
    zero numbers and False all count as empty. A dataclass is empty only when
    every field is empty (it then encodes as ``{}``)."""
    if value is None or value is False:
        return True
    if isinstance(value, (int, float)):
        return value == 0
    if isinstance(value, (str, bytes, list, tuple, dict)):
        return len(value) == 0
    if is_dataclass(value) and not isinstance(value, type):
        return all(_is_empty(getattr(value, f.name)) for f in fields(value))
    return False

def dataclass_dict(value: Any) -> Any:
    """Convert dataclasses, datetimes and containers into JSON-ready values with
    Go ``omitempty`` semantics: empty fields are dropped from objects but empty
    elements are kept in lists (a list itself is dropped when empty)."""

    if is_dataclass(value) and not isinstance(value, type):
        out: dict[str, Any] = {}
        for f in fields(value):
            # An explicit metadata key wins; ``json: "-"`` hides the field (Go
            # ``json:"-"``). Otherwise a trailing underscore is dropped, e.g.
            # ``class_`` is the Python spelling of the Go JSON key ``class``.
            explicit = f.metadata.get("json") if f.metadata else None
            if explicit == "-":
                continue
            converted = dataclass_dict(getattr(value, f.name))
            if _is_empty(converted):
                continue
            key = explicit or (f.name[:-1] if f.name.endswith("_") else f.name)
            out[key] = converted
        return out
    if isinstance(value, datetime):
        return _utc(value).isoformat().replace("+00:00", "Z")
    if isinstance(value, dict):
        return {k: dataclass_dict(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [dataclass_dict(v) for v in value]
    return value

def canonical_json(value: Any) -> bytes:
    """Deterministic JSON: sorted keys, no HTML escaping, no trailing newline.

    Dataclasses encode through ``dataclass_dict`` with Go ``omitempty``
    semantics. Datetimes encode as RFC3339 with a ``Z`` suffix. Encoder
    behaviour matches Go (compact separators, no NaN); a non-finite float raises
    like ``json.Marshal`` does.
    """

    data = dataclass_dict(value)
    return json.dumps(
        data,
        sort_keys=True,
        separators=(",", ":"),
        ensure_ascii=False,
        allow_nan=False,
    ).encode("utf-8")

def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()
