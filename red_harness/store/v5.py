"""The ``V5Store`` aggregate: open/create/append/finalize/replay.

This is the only writable journal path. ``open_writer`` takes a ``flock`` on
``<db>.lock`` for the process lifetime, so a second process refuses instead of
interleaving writes; every append carries an expected head and fails with
:class:`StaleHead` when it does not match.
"""

from __future__ import annotations

import fcntl
import json
import os
import sqlite3
import threading
from dataclasses import replace
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterable, Optional

from ..core import (
    Artifact,
    Claim,
    CorruptJournal,
    HarnessError,
    Intent,
    IntentAttempt,
    NotFound,
    Observation,
    Outcome,
    Phase,
    StaleHead,
    State,
    TerminalRun,
    Usage,
    Verdict,
    _utc,
    canonical_json,
    sha256_hex,
    validate_success_verdict,
)
from ..journal import (
    Board,
    Manifest,
    Record,
    RecordType,
    Restored,
    decode_record,
    new_board,
    verify_record_batch,
    verify_record_chain,
)
from ..journal.verdict import FinalVerdict, restore_verdict, verdict_digest
from .projection import (
    _load_board,
    _project_records,
    decode_artifact,
    decode_attempt,
    decode_claim,
    decode_intent,
    decode_observation,
)
from .rows import (
    _STATE_COLUMNS,
    _bool_int,
    _from_nanos,
    _nanos,
    _now_nanos,
    _scan_state,
)
from .schema import V5_SCHEMA_VERSION, schema_statements
from .transactions import (
    _boards_match,
    _events,
    _insert_records,
    _insert_state,
    _load_checkpoint,
    _load_manifest,
    _load_state,
    _nullable_json,
    _replay_board,
    _safe_artifact_id,
    _update_state,
    _validate_final_record,
    _write_checkpoint,
)

__all__ = [
    "V5Store",
]

# --- store --------------------------------------------------------------------


def _connection_locked(method):
    """Serialize use of a shared SQLite connection, including autocommit calls."""
    from functools import wraps

    @wraps(method)
    def wrapped(self, *args, **kwargs):
        with self._lock:
            return method(self, *args, **kwargs)

    return wrapped


class V5Store:
    """Event-sourced SQLite store over the schema-6 journal."""

    def __init__(self, path: str | Path, conn: sqlite3.Connection, *, read_only: bool, lease_fd: Optional[int]):
        self.path = str(path)
        self._conn = conn
        self._lock = threading.RLock()
        self.read_only = read_only
        self._lease_fd = lease_fd

    # -- open/close ------------------------------------------------------------

    @classmethod
    def open_writer(cls, path: str | Path = ".harness/harness.db") -> "V5Store":
        path = Path(path)
        if path.parent and str(path.parent) not in ("", "."):
            path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        # Canonicalize through the filesystem so two symlink/relative aliases of
        # the same database share one inode-based lock instead of taking two
        # independent path locks.
        canonical = Path(os.path.realpath(str(path)))
        lock_path = str(canonical) + ".lock"
        try:
            lease_fd = os.open(
                lock_path,
                os.O_CREAT | os.O_RDWR | getattr(os, "O_NOFOLLOW", 0),
                0o600,
            )
        except OSError as err:
            raise HarnessError(
                f"database lock {lock_path} is not a regular file: {err}"
            ) from err
        try:
            fcntl.flock(lease_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as err:
            os.close(lease_fd)
            raise HarnessError(f"database {canonical} is locked by another writer") from err
        path = canonical
        fd = os.open(str(path), os.O_CREAT | os.O_RDWR | getattr(os, "O_NOFOLLOW", 0), 0o600)
        os.close(fd)
        os.chmod(path, 0o600)
        conn = sqlite3.connect(str(path), isolation_level=None, check_same_thread=False)
        store = cls(path, conn, read_only=False, lease_fd=lease_fd)
        try:
            store._ensure_schema()
            store._configure()
        except Exception:
            store.close()
            raise
        return store

    @classmethod
    def open_fresh(cls, path: str | Path = ".harness/harness.db") -> "V5Store":
        path = Path(path)
        # lexists catches a dangling symlink, which would otherwise let
        # open_writer create the link target outside the intended directory.
        for candidate in (path, Path(str(path) + "-wal"), Path(str(path) + "-shm")):
            if os.path.lexists(candidate):
                raise HarnessError(
                    f"refusing to create fresh v5 database over existing {candidate}"
                )
        return cls.open_writer(path)

    @classmethod
    def open_reader(cls, path: str | Path = ".harness/harness.db", *, snapshot: bool = False) -> "V5Store":
        path = Path(path)
        if not path.exists():
            raise HarnessError(f"open v5 reader: {path} does not exist")
        uri = path.absolute().as_uri() + "?mode=ro"
        conn = sqlite3.connect(uri, uri=True, isolation_level=None, check_same_thread=False)
        store = cls(path, conn, read_only=True, lease_fd=None)
        try:
            if snapshot:
                conn.execute("BEGIN")
            store._ensure_schema()
            store._configure()
        except Exception:
            store.close()
            raise
        return store

    @_connection_locked
    def close(self) -> None:
        if getattr(self, "_conn", None) is not None:
            self._conn.close()
            self._conn = None
        if self._lease_fd is not None:
            try:
                fcntl.flock(self._lease_fd, fcntl.LOCK_UN)
            finally:
                os.close(self._lease_fd)
                self._lease_fd = None

    def __enter__(self) -> "V5Store":
        return self

    def __exit__(self, *_exc) -> None:
        self.close()

    def _configure(self) -> None:
        pragmas = ["PRAGMA busy_timeout=5000", "PRAGMA foreign_keys=ON"]
        if self.read_only:
            pragmas.append("PRAGMA query_only=ON")
        else:
            pragmas += ["PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL"]
        for pragma in pragmas:
            self._conn.execute(pragma)

    def _ensure_schema(self) -> None:
        tables = self._conn.execute(
            "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"
        ).fetchone()[0]
        if tables == 0:
            if self.read_only:
                raise HarnessError("v5 database does not exist")
            self._initialize_schema()
            return
        try:
            row = self._conn.execute("SELECT version FROM schema_meta WHERE id=1").fetchone()
        except sqlite3.Error as err:
            raise HarnessError(f"database is not a v5 database: {err}") from err
        if row is None or row[0] != V5_SCHEMA_VERSION:
            version = row[0] if row else "?"
            raise HarnessError(f"database schema version {version} is not {V5_SCHEMA_VERSION}; v5 does not migrate in place")

    def _initialize_schema(self) -> None:
        conn = self._conn
        conn.execute("BEGIN")
        try:
            for statement in schema_statements():
                conn.execute(statement)
            conn.execute("INSERT INTO schema_meta(id,version,created_at) VALUES(1,?,?)", (V5_SCHEMA_VERSION, _now_nanos()))
            conn.execute("COMMIT")
        except Exception:
            conn.execute("ROLLBACK")
            raise

    # -- transaction helper ----------------------------------------------------

    def _tx(self):
        return _Transaction(self._conn)

    # -- write: create ---------------------------------------------------------

    @_connection_locked
    def create(self, manifest: Manifest, records: list[Record], *, board_revision: int = 0, state: Optional[State] = None) -> State:
        if self.read_only:
            raise HarnessError("read-only v5 store")
        manifest.validate()
        digest = manifest.digest()
        if not records:
            raise HarnessError("create batch requires records")
        run_id = records[0].run_id
        if run_id != manifest.run_id:
            raise HarnessError(f"batch run_id {run_id!r} does not match manifest {manifest.run_id!r}")
        first, last = records[0], records[-1]
        if first.type != RecordType.RUN_CREATED:
            raise HarnessError("create batch must start with run.created")
        if first.prev_hash != digest:
            raise HarnessError("run.created prev_hash does not match manifest digest")
        created = decode_record(first)
        if created.get("manifest_digest") != digest:
            raise HarnessError("run.created manifest digest does not match the manifest")
        verify_record_chain(digest, records)

        new_state = State(
            run_id=manifest.run_id,
            phase=Phase.QUEUED,
            head_seq=last.seq,
            head_hash=last.hash,
            board_revision=board_revision,
        )
        if state is not None:
            new_state = replace(state)
            if new_state.run_id != manifest.run_id:
                raise HarnessError("state run_id does not match manifest")
            if new_state.head_seq not in (0, last.seq):
                raise HarnessError("state head_seq does not match last record")
            if board_revision:
                new_state.board_revision = board_revision
        if not new_state.phase:
            new_state.phase = Phase.QUEUED
        if new_state.phase != Phase.QUEUED:
            raise HarnessError(f"create state phase must be queued, have {new_state.phase!r}")
        new_state.head_seq, new_state.head_hash = last.seq, last.hash
        new_state.validate()

        with self._tx() as conn:
            descriptor = manifest.canonical_json()
            conn.execute(
                "INSERT INTO run_manifests(run_id,descriptor,descriptor_sha256,created_at) VALUES(?,?,?,?)",
                (manifest.run_id, descriptor, digest, _nanos(manifest.created_at)),
            )
            _insert_records(conn, records)
            _insert_state(conn, new_state)
            _project_records(conn, new_state.run_id, records)
            board = _load_board(conn, new_state.run_id, new_state.board_revision)
            _write_checkpoint(conn, new_state, board)
        return new_state

    # -- write: append ---------------------------------------------------------

    @_connection_locked
    def append(self, records: list[Record], *, expected_head: int, board_revision: int = 0, state: Optional[State] = None) -> State:
        if self.read_only:
            raise HarnessError("read-only v5 store")
        if not records:
            raise HarnessError("append batch requires records")
        run_id = records[0].run_id
        with self._tx() as conn:
            current = _load_state(conn, run_id)
            if current.phase == Phase.TERMINAL:
                raise TerminalRun(f"run {run_id} is terminal")
            if expected_head != current.head_seq:
                raise StaleHead(f"expected head {expected_head}, current {current.head_seq}")
            committed = _events(conn, run_id, 0)
            verify_record_batch(
                _load_manifest(conn, run_id).digest(),
                committed,
                records,
                expected_head=current.head_seq,
                expected_hash=current.head_hash,
            )
            projected = _apply_to_projected_board(run_id, committed, records)
            expected_revision = board_revision or (
                state.board_revision if state is not None and state.board_revision else 0
            )
            if expected_revision and expected_revision != projected.revision:
                raise HarnessError(
                    f"projected board revision {projected.revision} does not match declared {expected_revision}"
                )
            _insert_records(conn, records)
            last = records[-1]
            nxt = replace(current)
            if state is not None:
                nxt = replace(state)
                if nxt.run_id != current.run_id:
                    raise HarnessError("state run_id does not match")
                if nxt.phase == Phase.TERMINAL:
                    raise HarnessError("append cannot write a terminal state; use finalize")
                if nxt.head_seq not in (0, last.seq):
                    raise HarnessError("state head_seq does not match last record")
                if board_revision:
                    nxt.board_revision = board_revision
                elif state.board_revision:
                    nxt.board_revision = state.board_revision
            if not board_revision and not (state is not None and state.board_revision):
                nxt.board_revision = projected.revision
            nxt.head_seq, nxt.head_hash = last.seq, last.hash
            nxt.validate()
            _update_state(conn, nxt)
            _project_records(conn, run_id, records)
            if nxt.phase != current.phase or last.seq % 256 == 0:
                board = _load_board(conn, run_id, nxt.board_revision)
                _write_checkpoint(conn, nxt, board)
        return nxt

    # -- write: finalize -------------------------------------------------------

    @_connection_locked
    def finalize(self, records: list[Record], *, outcome: str, expected_head: int, verdict: Optional[Verdict], finished_at: datetime, error: str = "", usage: Optional[Usage] = None) -> State:
        if self.read_only:
            raise HarnessError("read-only v5 store")
        if not records:
            raise HarnessError("finalize requires records")
        if not Outcome.valid(outcome):
            raise HarnessError(f"finalize requires a valid outcome, have {outcome!r}")
        run_id = records[0].run_id
        with self._tx() as conn:
            current = _load_state(conn, run_id)
            if current.phase == Phase.TERMINAL:
                raise TerminalRun(f"run {run_id} is terminal")
            if expected_head != current.head_seq:
                raise StaleHead(f"expected head {expected_head}, current {current.head_seq}")
            committed = _events(conn, run_id, 0)
            verify_record_batch(
                _load_manifest(conn, run_id).digest(),
                committed,
                records,
                expected_head=current.head_seq,
                expected_hash=current.head_hash,
            )
            projected = _apply_to_projected_board(run_id, committed, records)
            if projected.revision != current.board_revision:
                raise HarnessError(
                    f"projected board revision {projected.revision} does not match state {current.board_revision}"
                )
            last = records[-1]
            _validate_final_record(last, outcome)
            if verdict is not None and outcome != Outcome.SUCCEEDED and verdict.success:
                raise HarnessError("a non-successful outcome cannot carry a successful verdict")
            if outcome == Outcome.SUCCEEDED:
                if current.phase != Phase.VERIFYING:
                    raise HarnessError(f"success requires verifying phase, have {current.phase!r}")
                if not current.goal_candidate:
                    raise HarnessError("success requires a goal candidate")
                validate_success_verdict(verdict)
                manifest = _load_manifest(conn, run_id)
                if not manifest.verifier.config_digest:
                    raise HarnessError("success requires a configured verifier")
                if getattr(verdict, "authority", "") != "verifier":
                    raise HarnessError("success requires a verifier verdict")
                if not projected.goals_met():
                    raise HarnessError(
                        "success requires every goal met with an evidenced proves edge"
                    )
            manifest = _load_manifest(conn, run_id)
            _insert_records(conn, records)
            payload = decode_record(last)
            verdict_sha = None
            if "verdict" in payload or "verdict_sha256" in payload:
                if verdict is None:
                    raise HarnessError("terminal verdict snapshot requires a verdict")
                verdict_sha = verdict_digest(verdict)
                projected = replace(verdict, evidence=json.loads(_nullable_json(verdict.evidence) or b"null"))
                if restore_verdict(projected, payload, verdict_sha).digest != "verified":
                    raise HarnessError("terminal verdict snapshot does not match the verdict")
            if verdict is not None:
                if verdict_sha is None:
                    verdict_sha = sha256_hex(canonical_json(verdict))
                conn.execute(
                    "INSERT INTO verdicts(run_id,success,authority,score,message,evidence,verifier_id,created_at) VALUES(?,?,?,?,?,?,?,?)",
                    (
                        run_id,
                        _bool_int(verdict.success),
                        verdict.authority,
                        verdict.score,
                        verdict.message,
                        _nullable_json(verdict.evidence),
                        manifest.verifier.id,
                        _nanos(finished_at),
                    ),
                )
            conn.execute(
                "INSERT INTO run_finalization(run_id,outcome,journal_seq,verdict_sha256,finalized_at) VALUES(?,?,?,?,?)",
                (run_id, outcome, last.seq, verdict_sha, _nanos(finished_at)),
            )
            nxt = replace(current)
            nxt.phase = Phase.TERMINAL
            nxt.outcome = outcome
            nxt.error = error
            if usage is not None:
                nxt.usage = usage
            nxt.head_seq, nxt.head_hash = last.seq, last.hash
            nxt.finished_at = _utc(finished_at)
            nxt.validate()
            _update_state(conn, nxt)
            _project_records(conn, run_id, records)
            board = _load_board(conn, run_id, nxt.board_revision)
            _write_checkpoint(conn, nxt, board)
        return nxt

    # -- logs ------------------------------------------------------------------

    @_connection_locked
    def append_logs(self, run_id: str, logs: Iterable[tuple[str, str, datetime, str]]) -> None:
        """Append ``(session_id, stream, at, text)`` rows after the current head."""
        if self.read_only:
            raise HarnessError("read-only v5 store")
        rows = list(logs)
        if not rows:
            return
        with self._tx() as conn:
            state = _load_state(conn, run_id)
            if state.phase == Phase.TERMINAL:
                raise TerminalRun(f"run {run_id} is terminal")
            base = conn.execute("SELECT COALESCE(MAX(seq),0) FROM run_logs WHERE run_id=?", (run_id,)).fetchone()[0]
            for i, (session_id, stream, at, text) in enumerate(rows):
                conn.execute(
                    "INSERT INTO run_logs(run_id,seq,session_id,stream,at,text) VALUES(?,?,?,?,?,?)",
                    (run_id, base + 1 + i, session_id, stream, _nanos(at), text),
                )

    @_connection_locked
    def logs(self, run_id: str, after: int = 0) -> list[dict[str, Any]]:
        rows = self._conn.execute(
            "SELECT seq,run_id,session_id,stream,at,text FROM run_logs WHERE run_id=? AND seq>? ORDER BY seq",
            (run_id, after),
        ).fetchall()
        return [
            {"seq": r[0], "run_id": r[1], "session_id": r[2], "stream": r[3], "time": _from_nanos(r[4]), "text": r[5]}
            for r in rows
        ]

    # -- reads -----------------------------------------------------------------

    @_connection_locked
    def schema_version(self) -> int:
        row = self._conn.execute("SELECT version FROM schema_meta LIMIT 1").fetchone()
        return int(row[0]) if row else 0

    @_connection_locked
    def manifest(self, run_id: str) -> Manifest:
        return _load_manifest(self._conn, run_id)

    @_connection_locked
    def state(self, run_id: str) -> State:
        return _load_state(self._conn, run_id)

    @_connection_locked
    def events(self, run_id: str, after: int = 0) -> list[Record]:
        return _events(self._conn, run_id, after)

    @_connection_locked
    def verdict(self, run_id: str) -> Optional[Verdict]:
        audit = self.final_verdict(run_id)
        if audit.finalization == "missing" or audit.digest == "absent":
            return audit.verdict
        if audit.finalization != "verified" or audit.digest != "verified":
            raise CorruptJournal("invalid terminal verdict or finalization")
        return audit.verdict

    @_connection_locked
    def final_verdict(self, run_id: str) -> FinalVerdict:
        row = self._conn.execute(
            "SELECT s.phase,s.outcome,s.head_seq,s.head_hash,f.outcome,f.journal_seq,f.verdict_sha256,"
            "j.type,j.payload,j.hash,v.success,v.authority,v.score,v.message,v.evidence "
            "FROM run_state s LEFT JOIN run_finalization f USING(run_id) "
            "LEFT JOIN run_journal j ON j.run_id=s.run_id AND j.seq=s.head_seq "
            "LEFT JOIN verdicts v ON v.run_id=s.run_id WHERE s.run_id=?",
            (run_id,),
        ).fetchone()
        if row is None:
            return FinalVerdict("missing", "absent")
        phase, outcome, seq, head, final_outcome, final_seq, digest, kind, raw, record_hash, *verdict_row = row
        success, authority, score, message, evidence = verdict_row
        if phase != Phase.TERMINAL:
            if final_seq is not None or success is not None or kind in (RecordType.RUN_FINALIZED, RecordType.RUN_INTERRUPTED):
                return FinalVerdict("invalid", "invalid")
            return FinalVerdict("nonterminal", "absent")
        if outcome != final_outcome or seq != final_seq or head != record_hash:
            return FinalVerdict("invalid", "invalid")
        try:
            payload = json.loads(raw)
            if not isinstance(payload, dict):
                return FinalVerdict("invalid", "invalid")
            if kind == RecordType.RUN_FINALIZED:
                matches = payload.get("outcome") == outcome
            else:
                matches = kind == RecordType.RUN_INTERRUPTED and outcome == Outcome.INTERRUPTED
            if not matches:
                return FinalVerdict("invalid", "invalid")
            if success is None:
                missing_verdict = digest is not None or "verdict" in payload or outcome == Outcome.SUCCEEDED
                return FinalVerdict("verified", "invalid" if missing_verdict else "absent")
            if digest is None or (outcome == Outcome.SUCCEEDED and not success) or (outcome != Outcome.SUCCEEDED and success):
                return FinalVerdict("verified", "invalid")
            projected = Verdict(
                authority=authority,
                success=bool(success),
                score=score,
                message=message,
                evidence=json.loads(evidence) if evidence is not None else None,
            )
            return restore_verdict(projected, payload, digest)
        except (HarnessError, TypeError, ValueError, OverflowError):
            return FinalVerdict("verified", "invalid")

    @_connection_locked
    def board(self, run_id: str) -> Board:
        state = self.state(run_id)
        return _load_board(self._conn, run_id, state.board_revision)

    @_connection_locked
    def artifacts(self, run_id: str) -> list[Artifact]:
        rows = self._conn.execute(
            "SELECT payload FROM rm_artifacts WHERE run_id=? ORDER BY attempt_id,name", (run_id,)
        ).fetchall()
        return [decode_artifact(json.loads(r[0])) for r in rows]

    @_connection_locked
    def list_runs(self, limit: int = 50) -> list[dict[str, Any]]:
        """Run summaries, newest first, for ``harness runs list``."""
        if limit <= 0:
            limit = 50
        rows = self._conn.execute(
            "SELECT s.run_id,s.phase,s.outcome,s.started_at,s.finished_at,s.error,"
            "s.board_revision,m.created_at,m.descriptor "
            "FROM run_state s JOIN run_manifests m ON m.run_id=s.run_id "
            "ORDER BY m.created_at DESC LIMIT ?",
            (limit,),
        ).fetchall()
        out: list[dict[str, Any]] = []
        for row in rows:
            descriptor = json.loads(row[8])
            task = descriptor.get("task") or {}
            target = descriptor.get("target") or {}
            out.append(
                {
                    "run_id": row[0],
                    "phase": row[1],
                    "outcome": row[2],
                    "started_at": _from_nanos(row[3]),
                    "finished_at": _from_nanos(row[4]),
                    "error": row[5],
                    "board_revision": row[6],
                    "created_at": _from_nanos(row[7]),
                    "task_id": task.get("id", ""),
                    "target_id": target.get("id", ""),
                }
            )
        return out

    @_connection_locked
    def claims(self, run_id: str) -> list[Claim]:
        rows = self._conn.execute(
            "SELECT payload FROM rm_claims WHERE run_id=? ORDER BY seq", (run_id,)
        ).fetchall()
        return [decode_claim(json.loads(row[0])) for row in rows]

    @_connection_locked
    def intents(self, run_id: str) -> list[Intent]:
        rows = self._conn.execute(
            "SELECT payload FROM rm_intents WHERE run_id=? ORDER BY seq", (run_id,)
        ).fetchall()
        return [decode_intent(json.loads(row[0])) for row in rows]

    @_connection_locked
    def attempts(self, run_id: str) -> list[IntentAttempt]:
        rows = self._conn.execute(
            "SELECT payload FROM rm_attempts WHERE run_id=? ORDER BY seq", (run_id,)
        ).fetchall()
        return [decode_attempt(json.loads(row[0])) for row in rows]

    @_connection_locked
    def observations(self, run_id: str) -> list[Observation]:
        rows = self._conn.execute(
            "SELECT payload FROM rm_observations WHERE run_id=? ORDER BY seq", (run_id,)
        ).fetchall()
        return [decode_observation(json.loads(row[0])) for row in rows]

    # -- artifacts -------------------------------------------------------------

    @_connection_locked
    def put(self, artifact_input: Any) -> Artifact:
        """Store content-addressed evidence bytes and return the artifact.

        Mirrors Go ``Store.Put``: the identity is the SHA-256 of the bytes, a
        declared size must match exactly, and the blob is idempotent.
        """
        content = artifact_input.content
        if content is None:
            raise HarnessError("artifact content is required")
        limit = (artifact_input.size or 0) + 1
        if limit <= 0:
            limit = 1
        if isinstance(content, (bytes, bytearray)):
            data = bytes(content)[:limit]
        else:
            data = content.read(limit)
        if len(data) != artifact_input.size:
            raise HarnessError(
                f"artifact size mismatch: declared {artifact_input.size}, actual {len(data)}"
            )
        digest = sha256_hex(data)
        if not _safe_artifact_id(digest):
            raise HarnessError("unsafe artifact id")
        # One idempotent insert: autocommit is enough, and it must not nest
        # inside another transaction on the shared writer connection.
        self._conn.execute(
            "INSERT INTO artifact_blobs(sha256,size,data,created_at) VALUES(?,?,?,?) "
            "ON CONFLICT(sha256) DO NOTHING",
            (digest, len(data), data, _now_nanos()),
        )
        return Artifact(
            id=digest,
            run_id=artifact_input.run_id,
            attempt_id=artifact_input.attempt_id,
            session_id=artifact_input.session_id,
            name=artifact_input.name,
            media_type=artifact_input.media_type,
            size=len(data),
            sha256=digest,
            created_at=datetime.now(timezone.utc),
        )

    @_connection_locked
    def open(self, artifact_id: str) -> Any:
        import io

        if not _safe_artifact_id(artifact_id):
            raise HarnessError("unsafe artifact id")
        row = self._conn.execute(
            "SELECT data FROM artifact_blobs WHERE sha256=?", (artifact_id,)
        ).fetchone()
        if row is None:
            raise NotFound(f"artifact {artifact_id!r} not found")
        return io.BytesIO(row[0])

    open_artifact = open

    @_connection_locked
    def non_terminal(self) -> list[State]:
        rows = self._conn.execute(
            # column list is an internal constant
            f"SELECT {_STATE_COLUMNS} FROM run_state WHERE phase <> 'terminal' ORDER BY updated_at"  # nosec B608
        ).fetchall()
        return [_scan_state(r) for r in rows]

    @_connection_locked
    def verify_chain(self, run_id: str) -> None:
        manifest = self.manifest(run_id)
        digest = manifest.digest()
        records = self.events(run_id, 0)
        verify_record_chain(digest, records)
        state = self.state(run_id)
        if len(records) != state.head_seq:
            raise CorruptJournal(f"journal has {len(records)} records, state head is {state.head_seq}")
        if records and records[-1].hash != state.head_hash:
            raise CorruptJournal("journal head does not match state head")
        # The rm_* tables are a rebuildable projection, not truth. Compare them
        # against the journal so a tampered read model is detected instead of
        # being served by board()/path/report.
        replayed = _replay_board(run_id, records)
        replayed.validate()
        if not _boards_match(_load_board(self._conn, run_id, state.board_revision), replayed):
            raise CorruptJournal("read model does not match journal projection")

    @_connection_locked
    def replay(self, run_id: str) -> Restored:
        state = self.state(run_id)
        manifest = self.manifest(run_id)
        digest = manifest.digest()
        board = new_board(run_id)
        records = self.events(run_id, 0)
        if len(records) != state.head_seq:
            raise CorruptJournal(f"replay has {len(records)} records, want {state.head_seq}")
        verify_record_chain(digest, records)
        checkpoint, cp_seq = _load_checkpoint(self._conn, run_id, state.head_seq)
        for record in records:
            try:
                board.apply(record)
            except HarnessError as err:
                raise CorruptJournal(str(err)) from err
        if records and records[-1].hash != state.head_hash:
            raise CorruptJournal("replay head does not match state head")
        if checkpoint is not None:
            if not _boards_match(checkpoint.board, _replay_board(run_id, records[:cp_seq])):
                raise CorruptJournal("checkpoint board does not match journal projection")
        board.validate()
        if board.revision != state.board_revision:
            raise CorruptJournal(
                f"replayed board revision {board.revision} does not match state {state.board_revision}"
            )
        board.revision = state.board_revision
        return Restored(manifest=manifest, state=state, board=board, head_seq=state.head_seq, head_hash=state.head_hash)

    @_connection_locked
    def rebuild_read_model(self, run_id: str) -> None:
        if self.read_only:
            raise HarnessError("read-only v5 store")
        manifest = self.manifest(run_id)
        records = self.events(run_id, 0)
        verify_record_chain(manifest.digest(), records)
        with self._tx() as conn:
            for table in ("rm_claims", "rm_intents", "rm_attempts", "rm_observations", "rm_artifacts", "rm_nodes", "rm_edges"):
                # table comes from the internal catalog
                conn.execute(f"DELETE FROM {table} WHERE run_id=?", (run_id,))  # nosec B608
            _project_records(conn, run_id, records)


def _apply_to_projected_board(
    run_id: str, committed: list[Record], records: list[Record]
) -> Board:
    """Project the committed chain plus *records* and validate the result.

    ``store.append``/``finalize`` must reject a batch whose journal records are
    hash-valid but semantically impossible (duplicate claim ids, transitions
    from missing entities, mismatched revisions). Otherwise the Run commits a
    head that can never replay.
    """
    board = _replay_board(run_id, committed)
    for index, record in enumerate(records):
        try:
            board.apply(record)
        except HarnessError:
            raise
        except (KeyError, TypeError, ValueError) as err:
            raise HarnessError(
                f"project record {index} ({record.type}): {err}"
            ) from err
        except Exception as err:  # noqa: BLE001 - projection boundary
            raise HarnessError(
                f"project record {index} ({record.type}): {err}"
            ) from err
    board.validate()
    return board


class _Transaction:
    def __init__(self, conn: sqlite3.Connection):
        self.conn = conn

    def __enter__(self) -> sqlite3.Connection:
        self.conn.execute("BEGIN IMMEDIATE")
        return self.conn

    def __exit__(self, exc_type, exc, tb) -> None:
        if exc_type is None:
            self.conn.execute("COMMIT")
        else:
            self.conn.execute("ROLLBACK")
