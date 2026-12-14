"""Canonical payload encoding.

``omitempty`` follows Go: empty strings, ``0``/``0.0``, ``False``, empty
slices/maps and ``None`` are dropped only when the field is tagged
``omitempty``. Empty list *elements* are kept.

Encoding is deliberately documented as a deviation from Go byte output:
``core.canonical_json`` sorts object keys, whereas Go encodes structs in
declaration order. Records written here are self-consistent but not
byte-identical to a Go-written chain. Do not mix the two.
"""

from __future__ import annotations

import json
from dataclasses import MISSING, field, fields, is_dataclass
from datetime import datetime
from typing import Any

from ..core import (
    Artifact,
    Claim,
    ClaimVerdict,
    Edge,
    Fact,
    GoalCandidate,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentProposal,
    Node,
    Observation,
    TargetBinding,
    TargetRuntime,
    Usage,
    _utc,
    canonical_json,
)

__all__ = [
    "encode_payload",
    "payload_dict",
]


# --- encoding helpers ---------------------------------------------------------


_SKIP = object()


def _om(default: Any = MISSING) -> Any:
    """A field tagged Go ``omitempty``."""

    metadata = {"omitempty": True}
    if default is MISSING:
        return field(default=None, metadata=metadata)
    return field(default=default, metadata=metadata)


def _om_list() -> Any:
    return field(default_factory=list, metadata={"omitempty": True})


def _om_dict() -> Any:
    return field(default_factory=dict, metadata={"omitempty": True})


# Core dataclasses do not carry our ``omitempty`` metadata, so their Go JSON
# tags are mirrored here.
_CORE_OMITEMPTY: dict[type, frozenset[str]] = {
    Usage: frozenset(
        {
            "input_tokens",
            "output_tokens",
            "total_tokens",
            "model_calls",
            "tool_calls",
            "cost_usd",
        }
    ),
    Claim: frozenset({"source_intent_id", "observation_ids", "artifact_ids"}),
    ClaimVerdict: frozenset({"note"}),
    Fact: frozenset({"confidence", "taint", "observation_id", "artifact_ids"}),
    Intent: frozenset(
        {
            "class_",
            "target",
            "executor_id",
            "attempt_ids",
            "result_claim_id",
            "claimed_at",
            "concluded_at",
            "error",
        }
    ),
    IntentAttempt: frozenset({"conclusion", "error"}),
    Artifact: frozenset({"redacted"}),
    Observation: frozenset({"evidence", "facts"}),
    Node: frozenset({"priority", "payload", "source_intent_id", "reason"}),
    TargetBinding: frozenset({"addresses", "runtime"}),
    TargetRuntime: frozenset(
        {
            "container_name",
            "network",
            "egress_proxy",
            "compose_project",
            "compose_file",
            "compose_override",
        }
    ),
    Edge: frozenset(),
    # Event-only entities.
    GoalCandidate: frozenset(),
    IntentProposal: frozenset({"class_", "target"}),
}

# Field names whose JSON key is not the Python field name.
_JSON_KEYS: dict[tuple[type, str], str] = {
    (Edge, "from_id"): "from",
    (GoalCandidate, "from_ids"): "from",
    (IntentProposal, "from_ids"): "from",
}


def _json_key(cls: type, name: str) -> str:
    mapped = _JSON_KEYS.get((cls, name))
    if mapped is not None:
        return mapped
    if name.endswith("_") and name not in ("_",):
        return name[:-1]
    return name


def _is_omitted(cls: type, f: Any, value: Any) -> bool:
    omitempty = bool(f.metadata.get("omitempty"))
    if not omitempty and cls in _CORE_OMITEMPTY:
        omitempty = f.name in _CORE_OMITEMPTY[cls]
    if not omitempty:
        return False
    if value is None:
        return True
    if isinstance(value, bool):
        return value is False
    if isinstance(value, (int, float)):
        return value == 0
    if isinstance(value, (str, bytes, bytearray, list, tuple, dict)):
        return len(value) == 0
    # A dataclass is a Go struct: omitempty never drops it.
    return False


def _rfc3339(value: datetime) -> str:
    return _utc(value).isoformat().replace("+00:00", "Z")


def _encode_value(value: Any, cls: type, f: Any, path: str) -> Any:
    if _is_omitted(cls, f, value):
        return _SKIP
    if value is None:
        return None
    if is_dataclass(value) and not isinstance(value, type):
        return _encode_dataclass(value)
    if isinstance(value, datetime):
        return _rfc3339(value)
    if isinstance(value, (bytes, bytearray)):
        if not value:
            return None
        try:
            return json.loads(bytes(value).decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise HarnessError(f"{path} is not valid raw JSON: {err}") from err
    if isinstance(value, (list, tuple)):
        return [
            _encode_value(item, cls, _NO_FIELD, f"{path}[{index}]")
            for index, item in enumerate(value)
        ]
    if isinstance(value, dict):
        return {
            str(key): _encode_value(item, cls, _NO_FIELD, f"{path}.{key}")
            for key, item in value.items()
        }
    return value


class _NoField:
    name = ""
    metadata: dict[str, Any] = {}


_NO_FIELD = _NoField()


def _encode_dataclass(value: Any) -> dict[str, Any]:
    cls = type(value)
    out: dict[str, Any] = {}
    for f in fields(value):
        converted = _encode_value(getattr(value, f.name), cls, f, f"{cls.__name__}.{f.name}")
        if converted is _SKIP:
            continue
        out[_json_key(cls, f.name)] = converted
    return out


def encode_payload(payload: Any) -> bytes:
    """Canonical payload bytes for a dataclass payload (Go ``json.Marshal``)."""

    if not is_dataclass(payload) or isinstance(payload, type):
        raise HarnessError(f"payload type {type(payload).__name__} is not a record payload")
    return canonical_json(_encode_dataclass(payload))


def payload_dict(payload: Any) -> dict[str, Any]:
    """The JSON object a payload encodes to, as a plain dict."""

    if not is_dataclass(payload) or isinstance(payload, type):
        raise HarnessError(f"payload type {type(payload).__name__} is not a record payload")
    return _encode_dataclass(payload)
