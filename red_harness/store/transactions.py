"""Low-level record and state readers/writers.

Every helper here takes an open connection and does no locking of its own: the
caller owns the transaction. Keeping them out of the store makes the
transaction boundaries in :class:`red_harness.store.store.V5Store` readable.
"""

from __future__ import annotations

import json
import sqlite3
from typing import Any, Optional

from ..core import (
    CorruptJournal,
    HarnessError,
    NotFound,
    Outcome,
    State,
    canonical_json,
    dataclass_dict,
)
from ..journal import (
    Board,
    Checkpoint,
    Manifest,
    Record,
    RecordType,
    checkpoint_from_dict,
    decode_record,
    manifest_from_dict,
    new_board,
)
from .rows import (
    _STATE_COLUMNS,
    _bool_int,
    _from_nanos,
    _nanos,
    _now_nanos,
    _scan_state,
    _state_row,
)

# --- low-level writers/readers ------------------------------------------------


def _safe_artifact_id(value: str) -> bool:
    if len(value) != 64 or any(char in value for char in "/\\.."):
        return False
    try:
        bytes.fromhex(value)
    except ValueError:
        return False
    return True


def _nullable_json(value: Any) -> Optional[bytes]:
    if value is None:
        return None
    if isinstance(value, (bytes, bytearray)):
        return bytes(value)
    return canonical_json(value)


def _insert_records(conn: sqlite3.Connection, records: list[Record]) -> None:
    for record in records:
        conn.execute(
            "INSERT INTO run_journal(run_id,seq,type,schema_version,at,payload,prev_hash,hash) VALUES(?,?,?,?,?,?,?,?)",
            (
                record.run_id,
                record.seq,
                record.type,
                record.schema_version,
                _nanos(record.at),
                canonical_json(record.payload),
                record.prev_hash,
                record.hash,
            ),
        )


def _insert_state(conn: sqlite3.Connection, state: State) -> None:
    conn.execute(
        # internal constant
        f"INSERT INTO run_state({_STATE_COLUMNS},updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",  # nosec B608
        _state_row(state),
    )


def _update_state(conn: sqlite3.Connection, state: State) -> None:
    conn.execute(
        """UPDATE run_state SET phase=?,outcome=?,head_seq=?,head_hash=?,board_revision=?,usage=?,
           goal_candidate=?,non_growth_rounds=?,reason_failures=?,stagnated=?,started_at=?,finished_at=?,error=?,updated_at=?
           WHERE run_id=?""",
        (
            state.phase,
            state.outcome,
            state.head_seq,
            state.head_hash,
            state.board_revision,
            canonical_json(state.usage) if not state.usage.empty() else None,
            _bool_int(state.goal_candidate),
            state.non_growth_rounds,
            state.reason_failures,
            _bool_int(state.stagnated),
            _nanos(state.started_at),
            _nanos(state.finished_at),
            state.error,
            _now_nanos(),
            state.run_id,
        ),
    )


def _load_state(conn: sqlite3.Connection, run_id: str) -> State:
    # internal constant
    row = conn.execute(f"SELECT {_STATE_COLUMNS} FROM run_state WHERE run_id=?", (run_id,)).fetchone()  # nosec B608
    if row is None:
        raise NotFound(f"run {run_id}")
    return _scan_state(row, run_id)


def _load_manifest(conn: sqlite3.Connection, run_id: str) -> Manifest:
    row = conn.execute(
        "SELECT descriptor,descriptor_sha256 FROM run_manifests WHERE run_id=?", (run_id,)
    ).fetchone()
    if row is None:
        raise NotFound(f"manifest {run_id}")
    descriptor, digest = row
    manifest = manifest_from_dict(json.loads(descriptor))
    manifest.validate()
    if manifest.digest() != digest:
        raise CorruptJournal(f"manifest digest {digest} does not match recomputed")
    return manifest


def _events(conn: sqlite3.Connection, run_id: str, after: int = 0) -> list[Record]:
    rows = conn.execute(
        "SELECT run_id,seq,type,schema_version,at,payload,prev_hash,hash FROM run_journal WHERE run_id=? AND seq>? ORDER BY seq",
        (run_id, after),
    ).fetchall()
    out = []
    for run_id_, seq, typ, schema_version, at, payload, prev_hash, h in rows:
        out.append(
            Record(
                run_id=run_id_,
                seq=seq,
                type=typ,
                schema_version=schema_version,
                at=_from_nanos(at),
                payload=json.loads(payload),
                prev_hash=prev_hash,
                hash=h,
            )
        )
    return out


def _write_checkpoint(conn: sqlite3.Connection, state: State, board: Board) -> None:
    checkpoint = Checkpoint(schema_version=1, state=state, board=board)
    data = checkpoint.canonical_json()
    digest = checkpoint.digest()
    conn.execute(
        "INSERT INTO run_checkpoints(run_id,seq,state_version,state,state_sha256,head_hash,created_at) VALUES(?,?,?,?,?,?,?)",
        (state.run_id, state.head_seq, checkpoint.schema_version, data, digest, state.head_hash, _now_nanos()),
    )


def _load_checkpoint(conn: sqlite3.Connection, run_id: str, head_seq: int):
    row = conn.execute(
        "SELECT seq,state,state_sha256,head_hash FROM run_checkpoints WHERE run_id=? AND seq<=? ORDER BY seq DESC LIMIT 1",
        (run_id, head_seq),
    ).fetchone()
    if row is None:
        return None, 0
    seq, data, state_sha, head_hash = row
    try:
        checkpoint = checkpoint_from_dict(json.loads(data))
        checkpoint.validate()
    except (HarnessError, ValueError) as err:
        raise CorruptJournal(f"checkpoint for run {run_id} at seq {seq} is damaged") from err
    if checkpoint.state.run_id != run_id or checkpoint.state.head_seq != seq:
        raise CorruptJournal(f"checkpoint for run {run_id} at seq {seq} does not match its row")
    if checkpoint.digest() != state_sha or checkpoint.state.head_hash != head_hash:
        raise CorruptJournal(f"checkpoint for run {run_id} at seq {seq} failed digest verification")
    journal = conn.execute("SELECT hash FROM run_journal WHERE run_id=? AND seq=?", (run_id, seq)).fetchone()
    if journal is None or journal[0] != checkpoint.state.head_hash:
        raise CorruptJournal(f"checkpoint for run {run_id} at seq {seq} does not match the journal head")
    return checkpoint, seq


def _replay_board(run_id: str, records: list[Record]) -> Board:
    board = new_board(run_id)
    for record in records:
        board.apply(record)
    return board


#: Board fields whose order is a store detail, not journal truth. ``rm_*``
#: tables are read with different ordering keys than the projection appends in,
#: so a checkpoint must be compared as sets of values.
_BOARD_SET_FIELDS = ("claims", "intents", "attempts", "observations", "artifacts", "nodes", "edges")


def _boards_match(left: Board, right: Board) -> bool:
    """Compare two boards as multisets of canonically encoded entities.

    ``rm_*`` tables are read with different ordering keys than the projection
    appends in, so list order is a store detail, not journal truth. Comparing
    sorted canonical encodings also catches duplicates that set membership
    would hide.
    """
    if left.run_id != right.run_id or left.revision != right.revision:
        return False
    for name in _BOARD_SET_FIELDS:
        a = sorted(canonical_json(dataclass_dict(item)) for item in getattr(left, name))
        b = sorted(canonical_json(dataclass_dict(item)) for item in getattr(right, name))
        if a != b:
            return False
    return True


def _validate_final_record(record: Record, outcome: str) -> None:
    payload = decode_record(record)
    if record.type == RecordType.RUN_FINALIZED:
        if payload.get("outcome") != outcome:
            raise HarnessError(f"run.finalized outcome {payload.get('outcome')!r} does not match {outcome!r}")
    elif record.type == RecordType.RUN_INTERRUPTED:
        if outcome != Outcome.INTERRUPTED:
            raise HarnessError("run.interrupted requires an interrupted outcome")
    else:
        raise HarnessError(f"final record type {record.type!r} is not a terminal record")
