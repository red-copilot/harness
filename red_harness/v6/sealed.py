"""Sealed payloads, redaction and the canonical JSON encoding used by v6.

This is the Python port of ``core/v6/sealed.go``. Go's ``canonicalJSON`` is not
``encoding/json`` with sorted keys: struct fields are emitted in declaration
order and only map keys are sorted. ``SealedText`` marshals as a JSON string and
``SealedJSON``/``json.RawMessage`` embed raw JSON. The encoder below reproduces
that so event hashes and projection digests are deterministic.
"""

from __future__ import annotations

import dataclasses
import json
import re
import types
import typing
from dataclasses import fields
from datetime import datetime, timedelta, timezone

from ..core import HarnessError
from .errors import ValidationError

RedactedValue = "[REDACTED]"


class Redactor:
    """Removes only explicitly registered secret values, never shapes."""

    def __init__(self, *values: str) -> None:
        seen: set[str] = set()
        unique: list[str] = []
        for value in values:
            if value == "" or value in seen:
                continue
            seen.add(value)
            unique.append(value)
        # Longest first; ties break lexicographically, matching Go's sort.Slice.
        unique.sort(key=lambda item: (-len(item), item))
        self.values = unique

    def Redact(self, value: str) -> str:  # noqa: N802 - mirrors the Go method
        for secret in self.values:
            value = value.replace(secret, RedactedValue)
        return value

    def RedactJSON(self, value: bytes) -> bytes:  # noqa: N802
        if not value:
            raise ValidationError("json payload is empty")
        try:
            decoded = json.loads(value)
        except (json.JSONDecodeError, UnicodeError) as err:
            raise ValidationError(f"decode json payload: {err}") from err
        redacted = _redact_json_value(self, decoded)
        return _encode(redacted).encode("utf-8")


def _redact_json_value(redactor: Redactor, value: typing.Any) -> typing.Any:
    if isinstance(value, str):
        return redactor.Redact(value)
    if isinstance(value, list):
        return [_redact_json_value(redactor, item) for item in value]
    if isinstance(value, dict):
        out: dict[str, typing.Any] = {}
        for original in sorted(value):
            key = redactor.Redact(original)
            candidate = key
            suffix = 2
            while candidate in out:
                candidate = f"{key}#{suffix}"
                suffix += 1
            out[candidate] = _redact_json_value(redactor, value[original])
        return out
    return value


class SealedText:
    """Text that has passed through a Redactor. The zero value is invalid."""

    __slots__ = ("value", "sealed")

    def __init__(self, value: str = "", sealed: bool = False) -> None:
        self.value = value
        self.sealed = sealed

    def String(self) -> str:  # noqa: N802 - mirrors the Go method
        return self.value

    def IsZero(self) -> bool:  # noqa: N802
        return not self.sealed

    def MarshalJSON(self) -> str:  # noqa: N802
        if not self.sealed:
            raise ValidationError("unsealed text cannot be marshaled")
        return json.dumps(self.value, ensure_ascii=False)

    def UnmarshalJSON(self, data: typing.Union[bytes, str, typing.Any]) -> None:  # noqa: N802
        if isinstance(data, (bytes, bytearray)):
            try:
                data = json.loads(data)
            except (json.JSONDecodeError, UnicodeError) as err:
                raise ValidationError(f"decode sealed text: {err}") from err
        if not isinstance(data, str):
            raise ValidationError("decode sealed text: expected a JSON string")
        self.value = data
        self.sealed = True

    def __str__(self) -> str:
        return self.value

    def __eq__(self, other: object) -> bool:
        if not isinstance(other, SealedText):
            return NotImplemented
        return self.value == other.value and self.sealed == other.sealed

    def __hash__(self) -> int:
        return hash((self.value, self.sealed))

    def __repr__(self) -> str:
        return f"SealedText({self.value!r}, sealed={self.sealed!r})"


class SealedJSON:
    """Canonical JSON that has passed through a Redactor. Zero value is invalid."""

    __slots__ = ("value", "sealed")

    def __init__(self, value: bytes = b"", sealed: bool = False) -> None:
        self.value = bytes(value)
        self.sealed = sealed

    def Bytes(self) -> bytes:  # noqa: N802 - mirrors the Go method
        return bytes(self.value)

    def IsZero(self) -> bool:  # noqa: N802
        return not self.sealed

    def MarshalJSON(self) -> bytes:  # noqa: N802
        if not self.sealed:
            raise ValidationError("unsealed json cannot be marshaled")
        if not _json_valid(self.value):
            raise ValidationError("sealed json is invalid")
        return bytes(self.value)

    def UnmarshalJSON(self, data: typing.Union[bytes, str, typing.Any]) -> None:  # noqa: N802
        if isinstance(data, str):
            raw = data.encode("utf-8")
        elif isinstance(data, (bytes, bytearray)):
            raw = bytes(data)
        else:
            raw = _encode(data).encode("utf-8")
        if not _json_valid(raw):
            raise ValidationError("sealed json is invalid")
        self.value = _compact(raw)
        self.sealed = True

    def Validate(self) -> None:  # noqa: N802
        if not self.sealed:
            raise ValidationError("json payload is not sealed")
        if not _json_valid(self.value):
            raise ValidationError("sealed json is invalid")

    def __eq__(self, other: object) -> bool:
        if not isinstance(other, SealedJSON):
            return NotImplemented
        return self.value == other.value and self.sealed == other.sealed

    def __hash__(self) -> int:
        return hash((self.value, self.sealed))

    def __repr__(self) -> str:
        return f"SealedJSON({self.value!r}, sealed={self.sealed!r})"


def NewRedactor(*values: str) -> Redactor:  # noqa: N802 - mirrors the Go constructor
    return Redactor(*values)


def SealText(redactor: Redactor, value: str) -> SealedText:  # noqa: N802
    return SealedText(redactor.Redact(value), True)


def SealJSON(redactor: Redactor, value: bytes) -> SealedJSON:  # noqa: N802
    redacted = redactor.RedactJSON(value)
    return SealedJSON(redacted, True)


# --- canonical JSON -----------------------------------------------------------


def _is_go_empty(value: typing.Any) -> bool:
    """Go ``omitempty`` emptiness for scalars, slices and maps.

    Structs are never empty under ``encoding/json``, so dataclasses return
    False unless they are None.
    """
    if value is None:
        return True
    if isinstance(value, bool):
        return not value
    if isinstance(value, str):
        return value == ""
    if isinstance(value, int):
        return value == 0
    if isinstance(value, (list, tuple, dict)):
        return len(value) == 0
    return False


def _json_valid(value: bytes) -> bool:
    if not value:
        return False
    try:
        json.loads(value)
    except (json.JSONDecodeError, UnicodeError):
        return False
    return True


def _compact(value: bytes) -> bytes:
    decoded = json.loads(value)
    return json.dumps(decoded, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


def _json_key(name: str) -> str:
    # ``from_`` is the Python spelling of the Go JSON key ``from``.
    return name[:-1] if name.endswith("_") else name


def _encode(value: typing.Any) -> str:
    if value is None:
        return "null"
    if isinstance(value, SealedText):
        if not value.sealed:
            raise ValidationError("unsealed text cannot be marshaled")
        return json.dumps(value.value, ensure_ascii=False)
    if isinstance(value, SealedJSON):
        if not value.sealed:
            raise ValidationError("unsealed json cannot be marshaled")
        if not _json_valid(value.value):
            raise ValidationError("sealed json is invalid")
        return value.value.decode("utf-8")
    if isinstance(value, (bytes, bytearray)):
        # json.RawMessage: emit the already-encoded payload verbatim.
        return bytes(value).decode("utf-8")
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        if value != value or value in (float("inf"), float("-inf")):
            raise HarnessError("cannot encode non-finite float")
        return json.dumps(value, allow_nan=False)
    if isinstance(value, str):
        return json.dumps(value, ensure_ascii=False)
    if isinstance(value, datetime):
        return json.dumps(_rfc3339nano(value), ensure_ascii=False)
    if dataclasses.is_dataclass(value) and not isinstance(value, type):
        parts: list[str] = []
        for f in fields(value):
            item = getattr(value, f.name)
            if f.metadata.get("omitempty") and _is_go_empty(item):
                continue
            key = f.metadata.get("json", _json_key(f.name))
            parts.append(f"{json.dumps(key, ensure_ascii=False)}:{_encode(item)}")
        return "{" + ",".join(parts) + "}"
    if isinstance(value, dict):
        parts = []
        for key in sorted(value):
            parts.append(f"{json.dumps(str(key), ensure_ascii=False)}:{_encode(value[key])}")
        return "{" + ",".join(parts) + "}"
    if isinstance(value, (list, tuple)):
        return "[" + ",".join(_encode(item) for item in value) + "]"
    raise HarnessError(f"cannot encode value of type {type(value).__name__}")


def canonical_json(value: typing.Any) -> bytes:
    """Go ``canonicalJSON``: compact, struct order, sorted map keys."""
    return _encode(value).encode("utf-8")


# --- time helpers -------------------------------------------------------------


def _utc(value: datetime) -> datetime:
    if value.tzinfo is None:
        return value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)


def is_zero_time(value: typing.Optional[datetime]) -> bool:
    if value is None:
        return True
    return value.year <= 1 and value.month <= 1 and value.day <= 1 and value.hour == 0 and value.minute == 0 and value.second == 0 and value.microsecond == 0


def rfc3339nano(value: datetime) -> str:
    return _rfc3339nano(value)


def _rfc3339nano(value: datetime) -> str:
    value = _utc(value)
    base = value.strftime("%Y-%m-%dT%H:%M:%S")
    if value.microsecond:
        base += "." + f"{value.microsecond:06d}".rstrip("0")
    return base + "Z"


_TIME_RE = re.compile(
    r"^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$"
)


def parse_time(value: typing.Any) -> datetime:
    if isinstance(value, datetime):
        return _utc(value)
    if not isinstance(value, str):
        raise ValidationError("time value is not a string")
    match = _TIME_RE.match(value)
    if not match:
        raise ValidationError(f"time value {value!r} is not RFC3339")
    year, month, day, hour, minute, second = (int(match.group(i)) for i in range(1, 7))
    fraction = match.group(7) or ""
    micro = int((fraction + "000000")[:6]) if fraction else 0
    zone = match.group(8)
    if zone == "Z":
        tz = timezone.utc
    else:
        sign = 1 if zone[0] == "+" else -1
        offset = sign * (int(zone[1:3]) * 60 + int(zone[4:6]))
        tz = timezone(timedelta(minutes=offset))
    try:
        return datetime(year, month, day, hour, minute, second, micro, tzinfo=tz).astimezone(timezone.utc)
    except ValueError as err:
        raise ValidationError(f"time value {value!r} is invalid: {err}") from err


# --- generic decoding ---------------------------------------------------------


def _type_hints(cls: type) -> dict[str, typing.Any]:
    try:
        return typing.get_type_hints(cls)
    except Exception:  # pragma: no cover - defensive
        return {}


def _is_optional(hint: typing.Any) -> tuple[bool, typing.Any]:
    origin = typing.get_origin(hint)
    if origin is typing.Union or origin is types.UnionType:
        args = [arg for arg in typing.get_args(hint) if arg is not type(None)]
        if len(args) == 1:
            return True, args[0]
    return False, hint


def decode_value(hint: typing.Any, value: typing.Any) -> typing.Any:
    """Decode a JSON value into ``hint``, mirroring ``json.Unmarshal``."""
    optional, hint = _is_optional(hint)
    if value is None:
        if optional or hint is typing.Any:
            return None
        raise ValidationError("unexpected null JSON value")
    if hint is typing.Any:
        return value
    if hint is str:
        if not isinstance(value, str):
            raise ValidationError("expected a JSON string")
        return value
    if hint is bool:
        if not isinstance(value, bool):
            raise ValidationError("expected a JSON boolean")
        return value
    if hint is int:
        if isinstance(value, bool) or not isinstance(value, int):
            raise ValidationError("expected a JSON integer")
        return value
    if hint is float:
        if isinstance(value, bool) or not isinstance(value, (int, float)):
            raise ValidationError("expected a JSON number")
        return float(value)
    if hint is datetime:
        return parse_time(value)
    if hint is SealedText:
        sealed = SealedText()
        sealed.UnmarshalJSON(value)
        return sealed
    if hint is SealedJSON:
        sealed = SealedJSON()
        sealed.UnmarshalJSON(value)
        return sealed
    origin = typing.get_origin(hint)
    if origin in (list, tuple):
        if not isinstance(value, list):
            raise ValidationError("expected a JSON array")
        (item_hint,) = typing.get_args(hint) or (typing.Any,)
        return [decode_value(item_hint, item) for item in value]
    if origin is dict:
        if not isinstance(value, dict):
            raise ValidationError("expected a JSON object")
        args = typing.get_args(hint)
        value_hint = args[1] if len(args) == 2 else typing.Any
        return {key: decode_value(value_hint, item) for key, item in value.items()}
    if isinstance(hint, type) and dataclasses.is_dataclass(hint):
        return from_json(hint, value)
    raise ValidationError(f"cannot decode value into {hint!r}")


def from_json(cls: type, value: typing.Any) -> typing.Any:
    """Decode a JSON object into a dataclass like ``json.Unmarshal``.

    Unknown keys are ignored; absent keys keep their zero/default value.
    """
    if value is None:
        raise ValidationError("expected a JSON object, got null")
    if not isinstance(value, dict):
        raise ValidationError("expected a JSON object")
    hints = _type_hints(cls)
    kwargs: dict[str, typing.Any] = {}
    known = {f.metadata.get("json", _json_key(f.name)): f for f in fields(cls)}
    for key, item in value.items():
        f = known.get(key)
        if f is None:
            continue
        kwargs[f.name] = decode_value(hints.get(f.name, typing.Any), item)
    return cls(**kwargs)
