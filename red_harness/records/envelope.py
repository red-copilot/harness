"""Record envelope, chain hashing and strict decoding.

One record is one canonical journal entry. ``chain_hash`` binds a record to its
predecessor (``sha256(prev + "\n" + canonical_json(hash input))``), so the
journal is a hash chain per Run whose genesis ``prev_hash`` is the manifest
digest. Every branch here raises on malformed input.
"""

from __future__ import annotations

import json
import types
from dataclasses import dataclass, fields, is_dataclass
from datetime import datetime, timezone
from typing import Any, Optional, Union, get_args, get_origin, get_type_hints

from ..core import CorruptJournal, HarnessError, _blank, _utc, canonical_json, sha256_hex
from .codec import _json_key, _rfc3339, encode_payload
from .payloads import RECORD_CONTRACTS

__all__ = [
    "Record",
    "chain_hash",
    "decode_record",
    "encode_record",
    "new_record",
    "verify_record_chain",
]


# --- decoding -----------------------------------------------------------------


_HINTS_CACHE: dict[type, dict[str, Any]] = {}


def _hints(cls: type) -> dict[str, Any]:
    cached = _HINTS_CACHE.get(cls)
    if cached is None:
        try:
            cached = get_type_hints(cls)
        except Exception:  # pragma: no cover - defensive, annotations are local
            cached = {}
        _HINTS_CACHE[cls] = cached
    return cached


def _fail(prefix: str, message: str) -> HarnessError:
    return HarnessError(f"{prefix}: {message}")


def _coerce(annotation: Any, value: Any, prefix: str, path: str) -> Any:
    if annotation is Any or annotation is None:
        return value
    if value is None:
        return None
    origin = get_origin(annotation)
    if origin is Union or origin is types.UnionType:
        options = [arg for arg in get_args(annotation) if arg is not type(None)]
        if not options:
            return value
        last_error: Optional[HarnessError] = None
        for option in options:
            try:
                return _coerce(option, value, prefix, path)
            except HarnessError as err:  # try the next union arm
                last_error = err
        assert last_error is not None
        raise last_error
    if origin is list:
        if not isinstance(value, list):
            raise _fail(prefix, f"field {path} must be a list")
        (item,) = get_args(annotation) or (Any,)
        return [
            _coerce(item, item_value, prefix, f"{path}[{index}]")
            for index, item_value in enumerate(value)
        ]
    if origin is dict:
        if not isinstance(value, dict):
            raise _fail(prefix, f"field {path} must be an object")
        args = get_args(annotation)
        value_type = args[1] if len(args) == 2 else Any
        return {
            str(key): _coerce(value_type, item, prefix, f"{path}.{key}")
            for key, item in value.items()
        }
    if isinstance(annotation, type) and is_dataclass(annotation):
        return _decode_dataclass(annotation, value, prefix, path)
    if annotation is datetime:
        if isinstance(value, datetime):
            return _utc(value)
        if not isinstance(value, str):
            raise _fail(prefix, f"field {path} must be an RFC3339 string")
        try:
            text = value[:-1] + "+00:00" if value.endswith("Z") else value
            parsed = datetime.fromisoformat(text)
        except ValueError as err:
            raise _fail(prefix, f"field {path} is not an RFC3339 timestamp: {err}") from err
        return _utc(parsed)
    if annotation is bool:
        if not isinstance(value, bool):
            raise _fail(prefix, f"field {path} must be a boolean")
        return value
    if annotation is int:
        if isinstance(value, bool) or not isinstance(value, int):
            raise _fail(prefix, f"field {path} must be an integer")
        return value
    if annotation is float:
        if isinstance(value, bool) or not isinstance(value, (int, float)):
            raise _fail(prefix, f"field {path} must be a number")
        return float(value)
    if annotation is str:
        if not isinstance(value, str):
            raise _fail(prefix, f"field {path} must be a string")
        return value
    if annotation is bytes:
        return canonical_json(value)
    return value


def _decode_dataclass(cls: type, data: Any, prefix: str, path: str) -> Any:
    if data is None:
        data = {}
    if not isinstance(data, dict):
        raise _fail(prefix, f"field {path} must be an object")
    hints = _hints(cls)
    kwargs: dict[str, Any] = {}
    for f in fields(cls):
        key = _json_key(cls, f.name)
        if key not in data:
            continue
        kwargs[f.name] = _coerce(
            hints.get(f.name, Any), data[key], prefix, f"{path}.{key}" if path else key
        )
    try:
        return cls(**kwargs)
    except TypeError as err:
        raise _fail(prefix, f"cannot build {cls.__name__}: {err}") from err


def _load_payload(data: Any, prefix: str) -> Any:
    if data is None:
        return {}
    if isinstance(data, (bytes, bytearray)):
        try:
            data = bytes(data).decode("utf-8")
        except UnicodeError as err:
            raise _fail(prefix, f"payload is not UTF-8: {err}") from err
    if isinstance(data, str):
        if not data.strip():
            raise _fail(prefix, "payload is not valid JSON: unexpected end of JSON input")
        try:
            return json.loads(data)
        except ValueError as err:
            raise _fail(prefix, f"payload is not valid JSON: {err}") from err
    return data


def decode_payload(cls: type, data: Any, prefix: str = "decode payload") -> Any:
    """Decode canonical JSON bytes into the payload dataclass ``cls``."""

    value = _load_payload(data, prefix)
    if value is None:
        value = {}
    if not isinstance(value, dict):
        raise _fail(prefix, "payload is not a JSON object")
    return _decode_dataclass(cls, value, prefix, "")





@dataclass
class Record:
    """One canonical journal entry (Go ``Record``).

    ``payload`` holds canonical JSON bytes, mirroring ``json.RawMessage``.
    """

    run_id: str
    seq: int
    type: str
    schema_version: int
    at: datetime
    payload: bytes
    prev_hash: str
    hash: str = ""

    def payload_value(self) -> Any:
        value = _load_payload(self.payload, f"record {self.type!r}")
        if value is None:
            return {}
        return value

    def to_dict(self) -> dict[str, Any]:
        return {
            "run_id": self.run_id,
            "seq": self.seq,
            "type": self.type,
            "schema_version": self.schema_version,
            "at": _rfc3339(self.at),
            "payload": self.payload_value(),
            "prev_hash": self.prev_hash,
            "hash": self.hash,
        }


def _unix_nano(value: datetime) -> int:
    epoch = datetime(1970, 1, 1, tzinfo=timezone.utc)
    delta = _utc(value) - epoch
    return (delta.days * 86400 + delta.seconds) * 1_000_000_000 + delta.microseconds * 1000


def chain_hash(prev: str, record: Record) -> str:
    """Hash a record: ``sha256(prev + "\\n" + canonical_json(hash input))``."""

    if len(prev) != 64:
        raise HarnessError("previous hash must be 64 hex characters")
    input_bytes = canonical_json(
        {
            "run_id": record.run_id,
            "seq": record.seq,
            "type": record.type,
            "schema_version": record.schema_version,
            "at_unix_nano": _unix_nano(record.at),
            "payload": record.payload_value(),
        }
    )
    return sha256_hex(prev.encode("utf-8") + b"\n" + input_bytes)


def encode_record(
    run_id: str,
    seq: int,
    typ: str,
    at: datetime,
    payload: Any,
    prev_hash: str,
) -> Record:
    """Validate, canonicalize and seal a record (Go ``NewRecord``)."""

    if _blank(run_id):
        raise HarnessError("record run_id is required")
    if seq < 1:
        raise HarnessError("record seq must be at least 1")
    if at is None:
        raise HarnessError("record time is required")
    contract = RECORD_CONTRACTS.get(typ)
    if contract is None:
        raise HarnessError(f"unknown record type {typ!r}")
    if type(payload) is not contract.payload:
        raise HarnessError(
            f"record {typ!r} payload type {type(payload).__name__} "
            f"does not match {contract.payload.__name__}"
        )
    try:
        data = encode_payload(payload)
    except HarnessError as err:
        raise HarnessError(f"marshal record {typ!r}: {err}") from err
    record = Record(
        run_id=run_id,
        seq=seq,
        type=typ,
        schema_version=contract.version,
        at=_utc(at),
        payload=data,
        prev_hash=prev_hash,
    )
    record.hash = chain_hash(prev_hash, record)
    return record


# The Go name is ``NewRecord``; keep an alias for ported call sites.
new_record = encode_record


def decode_record(record: Record) -> Any:
    """Return the typed payload for a record (Go ``DecodeRecord``)."""

    contract = RECORD_CONTRACTS.get(record.type)
    if contract is None:
        raise HarnessError(f"unknown record type {record.type!r}")
    if record.schema_version != contract.version:
        raise HarnessError(
            f"record {record.type!r} schema version {record.schema_version} "
            f"is not supported (want {contract.version})"
        )
    return decode_payload(contract.payload, record.payload, f"decode record {record.type!r}")


def verify_record_chain(manifest_digest: str, records: list[Record]) -> None:
    """Check sequence continuity, previous-hash linkage, payloads and hashes."""

    if len(manifest_digest) != 64:
        raise HarnessError("manifest digest must be 64 hex characters")
    if records:
        run_id = records[0].run_id
        if not run_id:
            raise HarnessError("records require a run_id")
        for record in records:
            if record.run_id != run_id:
                raise HarnessError(
                    f"record run_id {record.run_id!r} does not match {run_id!r}"
                )
    prev = manifest_digest
    for index, record in enumerate(records):
        if record.seq != index + 1:
            raise CorruptJournal(f"record {index} has seq {record.seq}, want {index + 1}")
        if record.prev_hash != prev:
            raise CorruptJournal(
                f"record seq {record.seq} prev_hash {record.prev_hash} does not match {prev}"
            )
        decode_record(record)
        recomputed = chain_hash(prev, record)
        if recomputed != record.hash:
            raise CorruptJournal(
                f"record seq {record.seq} hash {record.hash} does not match recomputed {recomputed}"
            )
        prev = record.hash
