"""Canonical journal record vocabulary, chain hashing and decoding."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Any

from ..core import CorruptJournal, HarnessError, StaleHead, _blank, _utc, canonical_json, sha256_hex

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
]


MANIFEST_SCHEMA_VERSION = 5


CHECKPOINT_SCHEMA_VERSION = 1


MAX_FACT_VALUE_BYTES = 512


NORMALIZE_ATTEMPTS_INTERRUPTED = "attempts.interrupted"


NORMALIZE_INTENTS_REOPENED = "intents.reopened"


RESUME_NORMALIZATIONS = [NORMALIZE_ATTEMPTS_INTERRUPTED, NORMALIZE_INTENTS_REOPENED]


class RecordType:
    RUN_CREATED = "run.created"
    RUN_PHASE = "run.phase"
    RUN_STATE = "run.state"
    RUN_GOAL_CANDIDATE = "run.goal_candidate"
    RUN_RESUMED = "run.resumed"
    RUN_INTERRUPTED = "run.interrupted"
    RUN_FINALIZED = "run.finalized"
    TARGET_PROVISIONED = "target.provisioned"
    TARGET_CLOSED = "target.closed"
    REASON_STARTED = "reason.started"
    REASON_COMPLETED = "reason.completed"
    REASON_REJECTED = "reason.rejected"
    INTENT_PROPOSED = "intent.proposed"
    INTENT_DENIED = "intent.denied"
    INTENT_PINNED = "intent.pinned"
    SCOPE_RATE_LIMITED = "scope.rate_limited"
    INTENT_CLAIMED = "intent.claimed"
    INTENT_CONCLUDED = "intent.concluded"
    INTENT_COMPLETED = "intent.completed"
    INTENT_ABANDONED = "intent.abandoned"
    INTENT_REOPENED = "intent.reopened"
    ATTEMPT_STARTED = "attempt.started"
    ATTEMPT_CONCLUDED = "attempt.concluded"
    ATTEMPT_FAILED = "attempt.failed"
    ATTEMPT_CANCELLED = "attempt.cancelled"
    ATTEMPT_TIMED_OUT = "attempt.timed_out"
    CLAIM_CREATED = "claim.created"
    OBSERVATION_CREATED = "observation.created"
    FACT_REJECTED = "fact.rejected"
    CLEANUP_FAILED = "run.cleanup_failed"
    OBJECTIVE_PARTIAL = "objective.partial"
    ARTIFACT_STORED = "artifact.stored"
    NODE_CREATED = "graph.node.created"
    NODE_STATE_CHANGED = "graph.node.state_changed"
    EDGE_CREATED = "graph.edge.created"
    GOAL_MET = "graph.goal.met"
    CONTEXT_TRUNCATED = "context.truncated"
    AGENT_EVENT = "agent.event"
    VERIFIER_STARTED = "verifier.started"
    VERIFIER_COMPLETED = "verifier.completed"
    CONTROL_ERROR = "control.error"
    BUDGET_EXCEEDED = "budget.exceeded"
    BUDGET_REFUSED = "budget.refused"


RecordPayload = dict[str, Any]


RECORD_CONTRACTS: dict[str, int] = {
    RecordType.RUN_CREATED: 1,
    RecordType.RUN_PHASE: 1,
    RecordType.RUN_STATE: 1,
    RecordType.RUN_GOAL_CANDIDATE: 1,
    RecordType.RUN_RESUMED: 1,
    RecordType.RUN_INTERRUPTED: 1,
    RecordType.RUN_FINALIZED: 1,
    RecordType.TARGET_PROVISIONED: 1,
    RecordType.TARGET_CLOSED: 1,
    RecordType.REASON_STARTED: 1,
    RecordType.REASON_COMPLETED: 1,
    RecordType.REASON_REJECTED: 1,
    RecordType.INTENT_PROPOSED: 1,
    RecordType.INTENT_DENIED: 1,
    RecordType.INTENT_PINNED: 1,
    RecordType.SCOPE_RATE_LIMITED: 1,
    RecordType.INTENT_CLAIMED: 1,
    RecordType.INTENT_CONCLUDED: 1,
    RecordType.INTENT_COMPLETED: 1,
    RecordType.INTENT_ABANDONED: 1,
    RecordType.INTENT_REOPENED: 1,
    RecordType.ATTEMPT_STARTED: 1,
    RecordType.ATTEMPT_CONCLUDED: 1,
    RecordType.ATTEMPT_FAILED: 1,
    RecordType.ATTEMPT_CANCELLED: 1,
    RecordType.ATTEMPT_TIMED_OUT: 1,
    RecordType.CLAIM_CREATED: 1,
    RecordType.OBSERVATION_CREATED: 1,
    RecordType.FACT_REJECTED: 1,
    RecordType.CLEANUP_FAILED: 1,
    RecordType.OBJECTIVE_PARTIAL: 1,
    RecordType.ARTIFACT_STORED: 1,
    RecordType.NODE_CREATED: 1,
    RecordType.NODE_STATE_CHANGED: 1,
    RecordType.EDGE_CREATED: 1,
    RecordType.GOAL_MET: 1,
    RecordType.CONTEXT_TRUNCATED: 1,
    RecordType.AGENT_EVENT: 1,
    RecordType.VERIFIER_STARTED: 1,
    RecordType.VERIFIER_COMPLETED: 1,
    RecordType.CONTROL_ERROR: 1,
    RecordType.BUDGET_EXCEEDED: 1,
    RecordType.BUDGET_REFUSED: 1,
}


def record_types() -> list[str]:
    return sorted(RECORD_CONTRACTS)


def record_schema_version(typ: str) -> tuple[int, bool]:
    version = RECORD_CONTRACTS.get(typ)
    if version is None:
        return 0, False
    return version, True


def _encode_payload(payload: Any) -> bytes:
    """Canonical payload bytes. A dict is hashed directly; anything with
    ``to_dict`` (dataclasses) is normalized first so the chain stays stable."""
    if payload is None:
        payload = {}
    return canonical_json(payload)


@dataclass
class Record:
    run_id: str
    seq: int
    type: str
    schema_version: int
    at: datetime
    payload: dict[str, Any]
    prev_hash: str
    hash: str = ""

    def to_dict(self) -> dict[str, Any]:
        return {
            "run_id": self.run_id,
            "seq": self.seq,
            "type": self.type,
            "schema_version": self.schema_version,
            "at": _utc(self.at).isoformat().replace("+00:00", "Z"),
            "payload": self.payload,
            "prev_hash": self.prev_hash,
            "hash": self.hash,
        }


def _unix_nano(value: datetime) -> int:
    return int(round(_utc(value).timestamp() * 1_000_000_000))


def chain_hash(prev: str, record: Record) -> str:
    if len(prev) != 64:
        raise HarnessError("previous hash must be 64 hex characters")
    input_bytes = canonical_json(
        {
            "run_id": record.run_id,
            "seq": record.seq,
            "type": record.type,
            "schema_version": record.schema_version,
            "at_unix_nano": _unix_nano(record.at),
            "payload": record.payload,
        }
    )
    return sha256_hex(prev.encode("utf-8") + b"\n" + input_bytes)


def new_record(
    run_id: str,
    seq: int,
    typ: str,
    at: datetime,
    payload: Any,
    prev_hash: str,
) -> Record:
    """Validate the payload, canonicalize it, and seal the hash."""
    if _blank(run_id):
        raise HarnessError("record run_id is required")
    if seq < 1:
        raise HarnessError("record seq must be at least 1")
    if at is None:
        raise HarnessError("record time is required")
    version = RECORD_CONTRACTS.get(typ)
    if version is None:
        raise HarnessError(f"unknown record type {typ!r}")
    if not isinstance(payload, dict):
        raise HarnessError(f"record {typ!r} payload must be a mapping")
    # Round-trip through canonical_json so what hashes is exactly what decodes.
    encoded = _encode_payload(payload)
    import json as _json

    canonical_payload = _json.loads(encoded)
    record = Record(
        run_id=run_id,
        seq=seq,
        type=typ,
        schema_version=version,
        at=_utc(at),
        payload=canonical_payload,
        prev_hash=prev_hash,
    )
    record.hash = chain_hash(prev_hash, record)
    return record


def decode_record(record: Record) -> dict[str, Any]:
    version = RECORD_CONTRACTS.get(record.type)
    if version is None:
        raise HarnessError(f"unknown record type {record.type!r}")
    if record.schema_version != version:
        raise HarnessError(
            f"record {record.type!r} schema version {record.schema_version} is not supported (want {version})"
        )
    if not isinstance(record.payload, dict):
        raise HarnessError(f"decode record {record.type!r}: payload is not an object")
    return record.payload


def verify_record_chain(manifest_digest: str, records: list[Record]) -> None:
    """Check sequence continuity, previous-hash linkage and every hash."""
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
    for i, record in enumerate(records):
        if record.seq != i + 1:
            raise CorruptJournal(f"record {i} has seq {record.seq}, want {i + 1}")
        if record.prev_hash != prev:
            raise CorruptJournal(
                f"record seq {record.seq} prev_hash {record.prev_hash} does not match {prev}"
            )
        decode_record(record)
        if chain_hash(prev, record) != record.hash:
            raise CorruptJournal(
                f"record seq {record.seq} hash {record.hash} does not match recomputed"
            )
        prev = record.hash


def verify_record_batch(
    manifest_digest: str,
    committed: list[Record],
    batch: list[Record],
    *,
    expected_head: int,
    expected_hash: str,
) -> None:
    """Verify a batch against the committed chain, retaining stale-head errors.

    The optimistic concurrency check is intentionally performed first; once it
    passes, the canonical full-chain verifier validates every committed and new
    record rather than trusting only the batch boundary.
    """
    if not batch:
        raise HarnessError("record batch must not be empty")
    if expected_head != len(committed) or (committed and committed[-1].hash != expected_hash):
        raise StaleHead("committed journal head changed")
    first = batch[0]
    want_seq = expected_head + 1
    want_hash = expected_hash if expected_head else manifest_digest
    if first.seq != want_seq or first.prev_hash != want_hash:
        raise StaleHead("first record does not extend the current head")
    verify_record_chain(manifest_digest, committed + batch)
