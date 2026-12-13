"""Canonical journal, manifest, checkpoint and board projection.

Python port of ``core/record.go``, ``core/manifest.go``,
``core/checkpoint.go`` and ``core/board.go``. The aggregate modules are
``records`` (vocabulary + chain), ``manifest`` (manifest/checkpoint/restore) and
``projection`` (board + decoders); this package re-exports their historical
single-module import surface.
"""

from __future__ import annotations

from ..core import dataclass_dict  # noqa: F401  (historical re-export)
from .manifest import *  # noqa: F401,F403
from .projection import *  # noqa: F401,F403
from .records import *  # noqa: F401,F403

__all__ = [
    "MANIFEST_SCHEMA_VERSION",
    "CHECKPOINT_SCHEMA_VERSION",
    "MAX_FACT_VALUE_BYTES",
    "NORMALIZE_ATTEMPTS_INTERRUPTED",
    "NORMALIZE_INTENTS_REOPENED",
    "RESUME_NORMALIZATIONS",
    "RecordType",
    "RecordPayload",
    "RECORD_CONTRACTS",
    "record_types",
    "record_schema_version",
    "Record",
    "chain_hash",
    "new_record",
    "decode_record",
    "verify_record_chain",
    "verify_record_batch",
    "Manifest",
    "Checkpoint",
    "Restored",
    "manifest_from_dict",
    "checkpoint_from_dict",
    "Board",
    "new_board",
    "node_claim_id",
]
