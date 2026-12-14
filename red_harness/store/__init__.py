"""SQLite v5 event-sourced store: schema, journal, projection and replay.

This is the Python port of the schema-6 journal in ``store/sqlite``
(``v5_schema.go``, ``v5_store.go``, ``v5_journal.go``, ``v5_read.go``,
``v5_replay.go``). SQLite is the canonical audit store: the ``run_journal``
table is append-only and hash-chained, the ``rm_*`` tables are a rebuildable
read model, and the triggers fail closed on any attempt to rewrite history or
finalize without an authoritative verdict.

The aggregate modules are ``schema`` (tables, triggers, version gate), ``rows``
(state-row encoding), ``transactions`` (low-level record/state I/O),
``store`` (the :class:`V5Store` aggregate) and ``projection`` (read-model
upserts and ``rm_*`` decoders); this package re-exports their historical
single-module import surface.

Records are produced with ``journal.new_record``/``journal.chain_hash`` and are
canonical-JSON (sorted keys) — self-consistent with this store, not byte-equal to
a Go-written chain.
"""

from __future__ import annotations

from ..core import NotFound, StaleHead, TerminalRun  # noqa: F401  (historical re-export)
from .projection import (  # noqa: F401  (decoders reachable from the old path)
    decode_artifact,
    decode_attempt,
    decode_claim,
    decode_edge,
    decode_intent,
    decode_node,
    decode_observation,
)
from .schema import V5_SCHEMA_VERSION, schema_statements
from .store import V5Store

__all__ = [
    "NotFound",
    "StaleHead",
    "TerminalRun",
    "V5Store",
    "V5_SCHEMA_VERSION",
    "decode_artifact",
    "decode_attempt",
    "decode_claim",
    "decode_edge",
    "decode_intent",
    "decode_node",
    "decode_observation",
    "schema_statements",
]
