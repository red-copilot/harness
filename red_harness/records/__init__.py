"""Typed journal record contracts.

Python port of ``core/record.go``: the record vocabulary, the envelope, the
per-type payload dataclasses and the encode/decode/verify functions. It is pure
and fail-closed: an unknown record type, a wrong schema version or a malformed
payload raises :class:`HarnessError` (or a subclass); nothing here returns
``None`` to signal failure.

The aggregate modules are ``vocabulary`` (record types + resume
normalisations), ``codec`` (Go-``omitempty`` payload encoding), ``payloads``
(the per-type dataclasses and ``RECORD_CONTRACTS``) and ``envelope`` (the
record, its chain hash and strict decoding); this package re-exports their
historical single-module import surface.

Historical re-exports kept for callers that relied on the single module:
``_om``/``_om_list``/``_om_dict`` (used by :mod:`red_harness.events`) and
``_rfc3339``/``_load_payload``/``decode_payload``.
"""

from __future__ import annotations

from .codec import *  # noqa: F401,F403
from .codec import _json_key, _om, _om_dict, _om_list, _rfc3339  # noqa: F401
from .envelope import *  # noqa: F401,F403
from .envelope import _load_payload, decode_payload  # noqa: F401
from .payloads import *  # noqa: F401,F403
from .vocabulary import *  # noqa: F401,F403

__all__ = [
    "NORMALIZE_ATTEMPTS_INTERRUPTED",
    "NORMALIZE_INTENTS_REOPENED",
    "RECORD_CONTRACTS",
    "RESUME_NORMALIZATIONS",
    "Record",
    "RecordContract",
    "RecordType",
    "chain_hash",
    "decode_payload",
    "decode_record",
    "encode_payload",
    "encode_record",
    "new_record",
    "payload_dict",
    "record_schema_version",
    "record_types",
    "verify_record_chain",
]
