"""SQLite v5 event-sourced store: schema, journal, projection and replay.

This is the Python port of the schema-6 journal in ``store/sqlite``
(``v5_schema.go``, ``v5_store.go``, ``v5_journal.go``, ``v5_read.go``,
``v5_replay.go``). SQLite is the canonical audit store: the ``run_journal`` table
is append-only and hash-chained, the ``rm_*`` tables are a rebuildable read
model, and the triggers below fail closed on any attempt to rewrite history or
finalize without an authoritative verdict.

Records are produced with ``journal.new_record``/``journal.chain_hash`` and are
canonical-JSON (sorted keys) — self-consistent with this store, not byte-equal to
a Go-written chain.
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

from .core import (
    Artifact,
    Claim,
    CorruptJournal,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    NotFound,
    Observation,
    Outcome,
    Phase,
    StaleHead,
    State,
    TerminalRun,
    Usage,
    Verdict,
    _utc,  # noqa: PLC2701 - shared primitives inside the package
    canonical_json,
    dataclass_dict,
    sha256_hex,
    validate_success_verdict,
)
from .journal import (
    NORMALIZE_ATTEMPTS_INTERRUPTED,
    NORMALIZE_INTENTS_REOPENED,
    Board,
    Checkpoint,
    Manifest,
    Record,
    RecordType,
    Restored,
    checkpoint_from_dict,
    decode_record,
    manifest_from_dict,
    new_board,
    verify_record_batch,
    verify_record_chain,
)
from .journal.verdict import FinalVerdict, restore_verdict, verdict_digest

V5_SCHEMA_VERSION = 6


# --- schema -------------------------------------------------------------------


def schema_statements() -> list[str]:
    return [
        """CREATE TABLE schema_meta (
            id INTEGER PRIMARY KEY CHECK (id = 1),
            version INTEGER NOT NULL CHECK (version = 6),
            created_at INTEGER NOT NULL
        ) STRICT""",
        """CREATE TABLE run_manifests (
            run_id TEXT PRIMARY KEY,
            descriptor BLOB NOT NULL,
            descriptor_sha256 TEXT NOT NULL CHECK (length(descriptor_sha256) = 64),
            created_at INTEGER NOT NULL
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE run_journal (
            run_id TEXT NOT NULL REFERENCES run_manifests(run_id),
            seq INTEGER NOT NULL CHECK (seq > 0),
            type TEXT NOT NULL,
            schema_version INTEGER NOT NULL CHECK (schema_version > 0),
            at INTEGER NOT NULL,
            payload BLOB NOT NULL,
            prev_hash TEXT NOT NULL CHECK (length(prev_hash) = 64),
            hash TEXT NOT NULL CHECK (length(hash) = 64),
            PRIMARY KEY (run_id, seq)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE run_state (
            run_id TEXT PRIMARY KEY REFERENCES run_manifests(run_id),
            phase TEXT NOT NULL CHECK (phase IN ('queued','provisioning','running','verifying','terminal')),
            outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('','succeeded','failed','cancelled','timed_out','interrupted','stagnated')),
            head_seq INTEGER NOT NULL CHECK (head_seq > 0),
            head_hash TEXT NOT NULL CHECK (length(head_hash) = 64),
            board_revision INTEGER NOT NULL DEFAULT 0 CHECK (board_revision >= 0),
            usage BLOB,
            goal_candidate INTEGER NOT NULL DEFAULT 0 CHECK (goal_candidate IN (0,1)),
            non_growth_rounds INTEGER NOT NULL DEFAULT 0 CHECK (non_growth_rounds >= 0),
            reason_failures INTEGER NOT NULL DEFAULT 0 CHECK (reason_failures >= 0),
            stagnated INTEGER NOT NULL DEFAULT 0 CHECK (stagnated IN (0,1)),
            started_at INTEGER,
            finished_at INTEGER,
            error TEXT NOT NULL DEFAULT '',
            updated_at INTEGER NOT NULL,
            FOREIGN KEY (run_id, head_seq) REFERENCES run_journal(run_id, seq),
            CHECK ((phase = 'terminal' AND outcome <> '') OR (phase <> 'terminal' AND outcome = ''))
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE run_finalization (
            run_id TEXT PRIMARY KEY REFERENCES run_manifests(run_id),
            outcome TEXT NOT NULL CHECK (outcome IN ('succeeded','failed','cancelled','timed_out','interrupted','stagnated')),
            journal_seq INTEGER NOT NULL CHECK (journal_seq > 0),
            verdict_sha256 TEXT CHECK (verdict_sha256 IS NULL OR length(verdict_sha256) = 64),
            finalized_at INTEGER NOT NULL,
            FOREIGN KEY (run_id, journal_seq) REFERENCES run_journal(run_id, seq)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE verdicts (
            run_id TEXT PRIMARY KEY REFERENCES run_manifests(run_id),
            success INTEGER NOT NULL CHECK (success IN (0,1)),
            authority TEXT NOT NULL DEFAULT '' CHECK (authority IN ('','verifier','graph')),
            score REAL NOT NULL DEFAULT 0,
            message TEXT NOT NULL DEFAULT '',
            evidence BLOB,
            verifier_id TEXT NOT NULL DEFAULT '',
            created_at INTEGER NOT NULL
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE run_checkpoints (
            run_id TEXT NOT NULL,
            seq INTEGER NOT NULL CHECK (seq > 0),
            state_version INTEGER NOT NULL CHECK (state_version > 0),
            state BLOB NOT NULL,
            state_sha256 TEXT NOT NULL CHECK (length(state_sha256) = 64),
            head_hash TEXT NOT NULL CHECK (length(head_hash) = 64),
            created_at INTEGER NOT NULL,
            PRIMARY KEY (run_id, seq),
            FOREIGN KEY (run_id, seq) REFERENCES run_journal(run_id, seq)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE artifact_blobs (
            sha256 TEXT PRIMARY KEY CHECK (length(sha256) = 64),
            size INTEGER NOT NULL CHECK (size >= 0),
            data BLOB NOT NULL,
            created_at INTEGER NOT NULL
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE run_logs (
            run_id TEXT NOT NULL REFERENCES run_manifests(run_id),
            seq INTEGER NOT NULL CHECK (seq > 0),
            session_id TEXT NOT NULL DEFAULT '',
            stream TEXT NOT NULL,
            at INTEGER NOT NULL,
            text TEXT NOT NULL,
            PRIMARY KEY (run_id, seq)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_claims (
            run_id TEXT NOT NULL, id TEXT NOT NULL, seq INTEGER NOT NULL,
            kind TEXT NOT NULL, payload BLOB NOT NULL,
            PRIMARY KEY (run_id, id)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_intents (
            run_id TEXT NOT NULL, id TEXT NOT NULL, seq INTEGER NOT NULL,
            state TEXT NOT NULL, payload BLOB NOT NULL,
            PRIMARY KEY (run_id, id)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_attempts (
            run_id TEXT NOT NULL, id TEXT NOT NULL, seq INTEGER NOT NULL,
            intent_id TEXT NOT NULL, phase TEXT NOT NULL, payload BLOB NOT NULL,
            PRIMARY KEY (run_id, id)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_observations (
            run_id TEXT NOT NULL, id TEXT NOT NULL, seq INTEGER NOT NULL,
            intent_id TEXT NOT NULL, attempt_id TEXT NOT NULL, target TEXT NOT NULL,
            payload BLOB NOT NULL,
            PRIMARY KEY (run_id, id)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_artifacts (
            run_id TEXT NOT NULL, artifact_id TEXT NOT NULL,
            attempt_id TEXT NOT NULL, name TEXT NOT NULL,
            sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
            size INTEGER NOT NULL, media_type TEXT NOT NULL,
            redacted INTEGER NOT NULL DEFAULT 0 CHECK (redacted IN (0,1)),
            payload BLOB NOT NULL,
            PRIMARY KEY (run_id, artifact_id, attempt_id, name)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_nodes (
            run_id TEXT NOT NULL, id TEXT NOT NULL, seq INTEGER NOT NULL,
            kind TEXT NOT NULL, state TEXT NOT NULL, payload BLOB NOT NULL,
            PRIMARY KEY (run_id, id)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TABLE rm_edges (
            run_id TEXT NOT NULL, src TEXT NOT NULL, rel TEXT NOT NULL,
            dst TEXT NOT NULL, seq INTEGER NOT NULL, payload BLOB NOT NULL,
            PRIMARY KEY (run_id, src, rel, dst)
        ) STRICT, WITHOUT ROWID""",
        """CREATE TRIGGER run_manifests_no_update BEFORE UPDATE ON run_manifests
        BEGIN SELECT RAISE(ABORT, 'manifest is immutable'); END""",
        """CREATE TRIGGER run_manifests_no_delete BEFORE DELETE ON run_manifests
        BEGIN SELECT RAISE(ABORT, 'manifest is immutable'); END""",
        """CREATE TRIGGER run_journal_no_update BEFORE UPDATE ON run_journal
        BEGIN SELECT RAISE(ABORT, 'journal is append-only'); END""",
        """CREATE TRIGGER run_journal_no_delete BEFORE DELETE ON run_journal
        BEGIN SELECT RAISE(ABORT, 'journal is append-only'); END""",
        """CREATE TRIGGER run_journal_stop_after_terminal BEFORE INSERT ON run_journal
        WHEN EXISTS (SELECT 1 FROM run_state WHERE run_id = NEW.run_id AND phase = 'terminal')
        BEGIN SELECT RAISE(ABORT, 'run is terminal'); END""",
        """CREATE TRIGGER run_state_terminal_requires_finalization BEFORE UPDATE OF phase ON run_state
        WHEN NEW.phase = 'terminal' AND NOT EXISTS (
            SELECT 1 FROM run_finalization f
            WHERE f.run_id = NEW.run_id AND f.outcome = NEW.outcome
        )
        BEGIN SELECT RAISE(ABORT, 'terminal requires matching finalization'); END""",
        """CREATE TRIGGER run_state_terminal_immutable BEFORE UPDATE ON run_state
        WHEN OLD.phase = 'terminal'
        BEGIN SELECT RAISE(ABORT, 'terminal state is immutable'); END""",
        """CREATE TRIGGER run_state_no_delete BEFORE DELETE ON run_state
        BEGIN SELECT RAISE(ABORT, 'run state is not deletable'); END""",
        """CREATE TRIGGER run_finalization_success_requires_verdict BEFORE INSERT ON run_finalization
        WHEN NEW.outcome = 'succeeded' AND NOT EXISTS (
            SELECT 1 FROM verdicts v WHERE v.run_id = NEW.run_id AND v.success = 1 AND v.authority IN ('verifier','graph')
        )
        BEGIN SELECT RAISE(ABORT, 'successful finalization requires an authoritative verdict'); END""",
        """CREATE TRIGGER verdicts_success_requires_authority BEFORE INSERT ON verdicts
        WHEN NEW.success = 1 AND NEW.authority NOT IN ('verifier','graph')
        BEGIN SELECT RAISE(ABORT, 'successful verdict requires verifier or graph authority'); END""",
        """CREATE TRIGGER run_finalization_no_update BEFORE UPDATE ON run_finalization
        BEGIN SELECT RAISE(ABORT, 'finalization is immutable'); END""",
        """CREATE TRIGGER run_finalization_no_delete BEFORE DELETE ON run_finalization
        BEGIN SELECT RAISE(ABORT, 'finalization is immutable'); END""",
        """CREATE TRIGGER verdicts_require_verifying BEFORE INSERT ON verdicts
        WHEN NOT EXISTS (
            SELECT 1 FROM run_state s WHERE s.run_id = NEW.run_id AND s.phase = 'verifying'
        )
        BEGIN SELECT RAISE(ABORT, 'verdict requires verifying phase'); END""",
        """CREATE TRIGGER verdicts_no_update BEFORE UPDATE ON verdicts
        BEGIN SELECT RAISE(ABORT, 'verdict is immutable'); END""",
        """CREATE TRIGGER verdicts_no_delete BEFORE DELETE ON verdicts
        BEGIN SELECT RAISE(ABORT, 'verdict is immutable'); END""",
        """CREATE TRIGGER artifact_blobs_no_update BEFORE UPDATE ON artifact_blobs
        BEGIN SELECT RAISE(ABORT, 'artifact blobs are immutable'); END""",
        """CREATE TRIGGER artifact_blobs_no_delete BEFORE DELETE ON artifact_blobs
        BEGIN SELECT RAISE(ABORT, 'artifact blobs are immutable'); END""",
        """CREATE TRIGGER run_logs_no_update BEFORE UPDATE ON run_logs
        BEGIN SELECT RAISE(ABORT, 'logs are append-only'); END""",
        """CREATE TRIGGER run_logs_no_delete BEFORE DELETE ON run_logs
        BEGIN SELECT RAISE(ABORT, 'logs are append-only'); END""",
        """CREATE TRIGGER run_logs_stop_after_terminal BEFORE INSERT ON run_logs
        WHEN EXISTS (SELECT 1 FROM run_state WHERE run_id = NEW.run_id AND phase = 'terminal')
        BEGIN SELECT RAISE(ABORT, 'run is terminal'); END""",
        "CREATE INDEX run_state_phase ON run_state(phase)",
        "CREATE INDEX run_logs_run_seq ON run_logs(run_id, seq)",
        "CREATE INDEX rm_claims_seq ON rm_claims(run_id, seq)",
        "CREATE INDEX rm_nodes_seq ON rm_nodes(run_id, seq)",
        "CREATE INDEX rm_edges_seq ON rm_edges(run_id, seq)",
        "CREATE INDEX rm_intents_seq ON rm_intents(run_id, seq)",
        "CREATE INDEX rm_attempts_seq ON rm_attempts(run_id, seq)",
        "CREATE INDEX rm_observations_seq ON rm_observations(run_id, seq)",
        "CREATE INDEX rm_artifacts_run ON rm_artifacts(run_id, attempt_id, name)",
    ]


# --- time helpers -------------------------------------------------------------


def _now_nanos() -> int:
    return int(datetime.now(timezone.utc).timestamp() * 1_000_000_000)


def _nanos(value: Optional[datetime]) -> Optional[int]:
    if value is None:
        return None
    return int(round(_utc(value).timestamp() * 1_000_000_000))


def _from_nanos(value: Optional[int]) -> Optional[datetime]:
    if value is None:
        return None
    return datetime.fromtimestamp(value / 1_000_000_000, timezone.utc)


def _bool_int(value: bool) -> int:
    return 1 if value else 0


# --- state row (de)serialisation ---------------------------------------------


_STATE_COLUMNS = (
    "run_id,phase,outcome,head_seq,head_hash,board_revision,usage,goal_candidate,"
    "non_growth_rounds,reason_failures,stagnated,started_at,finished_at,error"
)


def _state_row(state: State) -> tuple:
    usage = canonical_json(state.usage) if not state.usage.empty() else None
    return (
        state.run_id,
        state.phase,
        state.outcome,
        state.head_seq,
        state.head_hash,
        state.board_revision,
        usage,
        _bool_int(state.goal_candidate),
        state.non_growth_rounds,
        state.reason_failures,
        _bool_int(state.stagnated),
        _nanos(state.started_at),
        _nanos(state.finished_at),
        state.error,
        _now_nanos(),
    )


def _scan_state(row: tuple, want_run_id: str = "") -> State:
    (
        run_id,
        phase,
        outcome,
        head_seq,
        head_hash,
        board_revision,
        usage,
        goal,
        non_growth,
        reason_failures,
        stagnated,
        started,
        finished,
        error,
    ) = row
    if want_run_id and run_id != want_run_id:
        raise CorruptJournal(f"run state belongs to {run_id!r}, not {want_run_id!r}")
    state = State(
        run_id=run_id,
        phase=phase,
        outcome=outcome,
        head_seq=head_seq,
        head_hash=head_hash,
        board_revision=board_revision,
        goal_candidate=bool(goal),
        non_growth_rounds=non_growth,
        reason_failures=reason_failures,
        stagnated=bool(stagnated),
        started_at=_from_nanos(started),
        finished_at=_from_nanos(finished),
        error=error,
    )
    if usage:
        data = json.loads(usage)
        state.usage = Usage(**data) if isinstance(data, dict) else Usage()
    state.validate()
    return state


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
        lease_fd = os.open(str(path) + ".lock", os.O_CREAT | os.O_RDWR, 0o600)
        try:
            fcntl.flock(lease_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as err:
            os.close(lease_fd)
            raise HarnessError(f"database {path} is locked by another writer") from err
        fd = os.open(str(path), os.O_CREAT | os.O_RDWR, 0o600)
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
        for candidate in (path, Path(str(path) + "-wal"), Path(str(path) + "-shm")):
            if candidate.exists():
                raise HarnessError(f"refusing to create fresh v5 database over existing {candidate}")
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
            verify_record_batch(
                _load_manifest(conn, run_id).digest(),
                _events(conn, run_id, 0),
                records,
                expected_head=current.head_seq,
                expected_hash=current.head_hash,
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
            verify_record_batch(
                _load_manifest(conn, run_id).digest(),
                _events(conn, run_id, 0),
                records,
                expected_head=current.head_seq,
                expected_hash=current.head_hash,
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
        if "invalid" in (audit.finalization, audit.digest):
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
    except (HarnessError, ValueError):
        return None, 0
    if checkpoint.state.run_id != run_id or checkpoint.state.head_seq != seq:
        return None, 0
    if checkpoint.digest() != state_sha or checkpoint.state.head_hash != head_hash:
        return None, 0
    journal = conn.execute("SELECT hash FROM run_journal WHERE run_id=? AND seq=?", (run_id, seq)).fetchone()
    if journal is None or journal[0] != checkpoint.state.head_hash:
        return None, 0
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


# --- projection ---------------------------------------------------------------


def _project_records(conn: sqlite3.Connection, run_id: str, records: list[Record]) -> None:
    for record in records:
        if record.run_id != run_id:
            raise HarnessError(f"record run_id {record.run_id!r} does not match {run_id!r}")
        payload = decode_record(record)
        typ = record.type
        seq = record.seq
        if typ == RecordType.CLAIM_CREATED:
            _upsert_claim(conn, seq, decode_claim(payload["claim"]))
        elif typ == RecordType.INTENT_PROPOSED:
            _upsert_intent(conn, seq, decode_intent(payload["intent"]))
        elif typ == RecordType.INTENT_CLAIMED:
            intent = _load_intent(conn, run_id, payload["intent_id"])
            intent.state = IntentState.CLAIMED
            intent.executor_id = payload["executor_id"]
            intent.claimed_at = _parse_dt(payload["at"])
            _upsert_intent(conn, seq, intent)
        elif typ == RecordType.INTENT_CONCLUDED:
            intent = _load_intent(conn, run_id, payload["intent_id"])
            intent.state = IntentState.CONCLUDED
            intent.result_claim_id = payload["result_claim_id"]
            intent.concluded_at = _parse_dt(payload["at"])
            _upsert_intent(conn, seq, intent)
        elif typ == RecordType.INTENT_COMPLETED:
            intent = _load_intent(conn, run_id, payload["intent_id"])
            intent.state = IntentState.COMPLETED
            intent.error = payload.get("reason", "")
            _upsert_intent(conn, seq, intent)
        elif typ == RecordType.INTENT_ABANDONED:
            intent = _load_intent(conn, run_id, payload["intent_id"])
            intent.state = IntentState.ABANDONED
            intent.error = payload["reason"]
            _upsert_intent(conn, seq, intent)
        elif typ == RecordType.INTENT_REOPENED:
            intent = _load_intent(conn, run_id, payload["intent_id"])
            intent.state = IntentState.OPEN
            intent.executor_id = ""
            intent.claimed_at = None
            _upsert_intent(conn, seq, intent)
        elif typ == RecordType.ATTEMPT_STARTED:
            _upsert_attempt(conn, seq, decode_attempt(payload["attempt"]))
        elif typ == RecordType.ATTEMPT_CONCLUDED:
            _update_attempt_projection(conn, run_id, seq, payload["attempt_id"], IntentAttemptPhase.CONCLUDED, payload.get("conclusion", ""), "", payload["at"])
        elif typ == RecordType.ATTEMPT_FAILED:
            _update_attempt_projection(conn, run_id, seq, payload["attempt_id"], IntentAttemptPhase.FAILED, "", payload.get("error", ""), payload["at"])
        elif typ == RecordType.ATTEMPT_CANCELLED:
            _update_attempt_projection(conn, run_id, seq, payload["attempt_id"], IntentAttemptPhase.CANCELLED, "", "", payload["at"])
        elif typ == RecordType.ATTEMPT_TIMED_OUT:
            _update_attempt_projection(conn, run_id, seq, payload["attempt_id"], IntentAttemptPhase.TIMED_OUT, "", "", payload["at"])
        elif typ == RecordType.OBSERVATION_CREATED:
            _upsert_observation(conn, seq, decode_observation(payload["observation"]))
        elif typ == RecordType.ARTIFACT_STORED:
            _upsert_artifact(conn, seq, decode_artifact(payload["artifact"]))
        elif typ == RecordType.NODE_CREATED:
            _upsert_node(conn, seq, decode_node(payload["node"]))
        elif typ == RecordType.NODE_STATE_CHANGED:
            _update_node_state(conn, run_id, seq, payload)
        elif typ == RecordType.EDGE_CREATED:
            _upsert_edge(conn, seq, decode_edge(payload["edge"]))
        elif typ == RecordType.GOAL_MET:
            _apply_goal_met(conn, run_id, seq, payload)
        elif typ == RecordType.RUN_RESUMED:
            _normalize_resume_projection(conn, seq, run_id, payload.get("normalizations") or [], payload["at"])
        # Every other record type is journal-only.


def _normalize_resume_projection(conn: sqlite3.Connection, seq: int, run_id: str, normalizations: list[str], at: Any) -> None:
    at_dt = _parse_dt(at)
    for normalization in normalizations:
        if normalization == NORMALIZE_ATTEMPTS_INTERRUPTED:
            rows = conn.execute("SELECT payload FROM rm_attempts WHERE run_id=?", (run_id,)).fetchall()
            for (payload,) in rows:
                attempt = decode_attempt(json.loads(payload))
                if attempt.phase != IntentAttemptPhase.RUNNING:
                    continue
                attempt.phase = IntentAttemptPhase.INTERRUPTED
                if not attempt.error:
                    attempt.error = "interrupted by resume"
                attempt.finished_at = at_dt
                _upsert_attempt(conn, seq, attempt)
        elif normalization == NORMALIZE_INTENTS_REOPENED:
            rows = conn.execute("SELECT payload FROM rm_intents WHERE run_id=?", (run_id,)).fetchall()
            for (payload,) in rows:
                intent = decode_intent(json.loads(payload))
                if intent.state != IntentState.CLAIMED:
                    continue
                intent.state = IntentState.OPEN
                intent.executor_id = ""
                intent.claimed_at = None
                _upsert_intent(conn, seq, intent)
                _reopen_intent_node(conn, seq, run_id, intent.id, at_dt)
        else:
            raise HarnessError(f"unknown resume normalization {normalization!r}")


def _reopen_intent_node(conn: sqlite3.Connection, seq: int, run_id: str, intent_id: str, at: datetime) -> None:
    row = conn.execute("SELECT payload FROM rm_nodes WHERE run_id=? AND id=?", (run_id, intent_id)).fetchone()
    if row is None:
        return
    node = decode_node(json.loads(row[0]))
    if node.kind != NodeKind.INTENT or node.state != NodeState.RUNNING:
        return
    node.state = NodeState.OPEN
    node.updated_at = at
    _upsert_node(conn, seq, node)


def _payload(value: Any) -> bytes:
    return canonical_json(value)


def _upsert_claim(conn: sqlite3.Connection, seq: int, claim: Claim) -> None:
    conn.execute(
        "INSERT INTO rm_claims(run_id,id,seq,kind,payload) VALUES(?,?,?,?,?) "
        "ON CONFLICT(run_id,id) DO UPDATE SET seq=excluded.seq,kind=excluded.kind,payload=excluded.payload",
        (claim.run_id, claim.id, seq, claim.kind, _payload(claim)),
    )


def _upsert_intent(conn: sqlite3.Connection, seq: int, intent: Intent) -> None:
    conn.execute(
        "INSERT INTO rm_intents(run_id,id,seq,state,payload) VALUES(?,?,?,?,?) "
        "ON CONFLICT(run_id,id) DO UPDATE SET seq=excluded.seq,state=excluded.state,payload=excluded.payload",
        (intent.run_id, intent.id, seq, intent.state, _payload(intent)),
    )


def _upsert_attempt(conn: sqlite3.Connection, seq: int, attempt: IntentAttempt) -> None:
    conn.execute(
        "INSERT INTO rm_attempts(run_id,id,seq,intent_id,phase,payload) VALUES(?,?,?,?,?,?) "
        "ON CONFLICT(run_id,id) DO UPDATE SET seq=excluded.seq,intent_id=excluded.intent_id,phase=excluded.phase,payload=excluded.payload",
        (attempt.run_id, attempt.id, seq, attempt.intent_id, attempt.phase, _payload(attempt)),
    )


def _upsert_observation(conn: sqlite3.Connection, seq: int, observation: Observation) -> None:
    conn.execute(
        "INSERT INTO rm_observations(run_id,id,seq,intent_id,attempt_id,target,payload) VALUES(?,?,?,?,?,?,?) "
        "ON CONFLICT(run_id,id) DO UPDATE SET seq=excluded.seq,intent_id=excluded.intent_id,attempt_id=excluded.attempt_id,target=excluded.target,payload=excluded.payload",
        (observation.run_id, observation.id, seq, observation.intent_id, observation.attempt_id, observation.target, _payload(observation)),
    )


def _upsert_artifact(conn: sqlite3.Connection, seq: int, artifact: Artifact) -> None:
    conn.execute(
        "INSERT INTO rm_artifacts(run_id,artifact_id,attempt_id,name,sha256,size,media_type,redacted,payload) VALUES(?,?,?,?,?,?,?,?,?) "
        "ON CONFLICT(run_id,artifact_id,attempt_id,name) DO UPDATE SET sha256=excluded.sha256,size=excluded.size,media_type=excluded.media_type,redacted=excluded.redacted,payload=excluded.payload",
        (artifact.run_id, artifact.id, artifact.attempt_id, artifact.name, artifact.sha256, artifact.size, artifact.media_type, _bool_int(artifact.redacted), _payload(artifact)),
    )


def _upsert_node(conn: sqlite3.Connection, seq: int, node: Node) -> None:
    conn.execute(
        "INSERT INTO rm_nodes(run_id,id,seq,kind,state,payload) VALUES(?,?,?,?,?,?) "
        "ON CONFLICT(run_id,id) DO UPDATE SET seq=excluded.seq,kind=excluded.kind,state=excluded.state,payload=excluded.payload",
        (node.run_id, node.id, seq, node.kind, node.state, _payload(node)),
    )


def _update_node_state(conn: sqlite3.Connection, run_id: str, seq: int, p: dict) -> None:
    row = conn.execute("SELECT payload FROM rm_nodes WHERE run_id=? AND id=?", (run_id, p["node_id"])).fetchone()
    if row is None:
        raise NotFound(f"node {p['node_id']}")
    node = decode_node(json.loads(row[0]))
    node.state = p["to"]
    node.updated_at = _parse_dt(p["at"])
    if p.get("reason"):
        node.reason = p["reason"]
    _upsert_node(conn, seq, node)


def _upsert_edge(conn: sqlite3.Connection, seq: int, edge) -> None:
    conn.execute(
        "INSERT INTO rm_edges(run_id,src,rel,dst,seq,payload) VALUES(?,?,?,?,?,?) "
        "ON CONFLICT(run_id,src,rel,dst) DO NOTHING",
        (edge.run_id, edge.from_id, edge.rel, edge.to_id, seq, _payload(edge)),
    )


def _apply_goal_met(conn: sqlite3.Connection, run_id: str, seq: int, p: dict) -> None:
    row = conn.execute("SELECT payload FROM rm_nodes WHERE run_id=? AND id=?", (run_id, p["goal_id"])).fetchone()
    if row is None:
        raise NotFound(f"node {p['goal_id']}")
    from .core import Edge, EdgeRel

    goal = decode_node(json.loads(row[0]))
    goal.state = NodeState.MET
    goal.updated_at = _parse_dt(p["at"])
    if p.get("reason"):
        goal.reason = p["reason"]
    _upsert_node(conn, seq, goal)
    _upsert_edge(conn, seq, Edge(run_id=run_id, from_id=p["evidence_id"], rel=EdgeRel.PROVES, to_id=p["goal_id"], created_at=_parse_dt(p["at"])))


def _update_attempt_projection(conn: sqlite3.Connection, run_id: str, seq: int, attempt_id: str, phase: str, conclusion: str, failure: str, at: Any) -> None:
    row = conn.execute("SELECT payload FROM rm_attempts WHERE run_id=? AND id=?", (run_id, attempt_id)).fetchone()
    if row is None:
        raise NotFound(f"attempt {attempt_id}")
    attempt = decode_attempt(json.loads(row[0]))
    attempt.phase = phase
    attempt.conclusion = conclusion
    attempt.error = failure
    attempt.finished_at = _parse_dt(at)
    _upsert_attempt(conn, seq, attempt)


def _load_intent(conn: sqlite3.Connection, run_id: str, intent_id: str) -> Intent:
    row = conn.execute("SELECT payload FROM rm_intents WHERE run_id=? AND id=?", (run_id, intent_id)).fetchone()
    if row is None:
        raise NotFound(f"intent {intent_id}")
    return decode_intent(json.loads(row[0]))


def _load_board(conn: sqlite3.Connection, run_id: str, revision: int) -> Board:
    board = Board(run_id=run_id, revision=revision)
    board.claims = [decode_claim(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_claims WHERE run_id=? ORDER BY seq", (run_id,))]
    board.intents = [decode_intent(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_intents WHERE run_id=? ORDER BY seq", (run_id,))]
    board.attempts = [decode_attempt(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_attempts WHERE run_id=? ORDER BY seq", (run_id,))]
    board.observations = [decode_observation(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_observations WHERE run_id=? ORDER BY seq", (run_id,))]
    board.artifacts = [decode_artifact(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_artifacts WHERE run_id=? ORDER BY attempt_id,name", (run_id,))]
    board.nodes = [decode_node(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_nodes WHERE run_id=? ORDER BY seq", (run_id,))]
    board.edges = [decode_edge(json.loads(p)) for (p,) in conn.execute("SELECT payload FROM rm_edges WHERE run_id=? ORDER BY seq", (run_id,))]
    try:
        board.validate()
    except HarnessError as err:
        raise CorruptJournal(str(err)) from err
    return board


# --- JSON <-> entity decoders (rm_* payloads) --------------------------------


def _parse_dt(value: Any) -> Optional[datetime]:
    if value is None or isinstance(value, datetime):
        return _utc(value) if isinstance(value, datetime) else None
    text = str(value)
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    return _utc(datetime.fromisoformat(text))


def decode_claim(data: dict) -> Claim:
    return Claim(
        id=data["id"],
        run_id=data["run_id"],
        task_id=data["task_id"],
        kind=data["kind"],
        description=data["description"],
        source_intent_id=data.get("source_intent_id", ""),
        observation_ids=list(data.get("observation_ids") or []),
        artifact_ids=list(data.get("artifact_ids") or []),
        created_at=_parse_dt(data.get("created_at")),
    )


def decode_intent(data: dict) -> Intent:
    return Intent(
        id=data["id"],
        run_id=data["run_id"],
        from_claim_ids=list(data.get("from_claim_ids") or []),
        description=data["description"],
        state=data["state"],
        class_=data.get("class_", data.get("class", "")),
        target=data.get("target", ""),
        executor_id=data.get("executor_id", ""),
        attempt_ids=list(data.get("attempt_ids") or []),
        result_claim_id=data.get("result_claim_id", ""),
        created_at=_parse_dt(data.get("created_at")),
        claimed_at=_parse_dt(data.get("claimed_at")),
        concluded_at=_parse_dt(data.get("concluded_at")),
        error=data.get("error", ""),
    )


def decode_attempt(data: dict) -> IntentAttempt:
    return IntentAttempt(
        id=data["id"],
        run_id=data["run_id"],
        intent_id=data["intent_id"],
        session_id=data["session_id"],
        phase=data["phase"],
        started_at=_parse_dt(data.get("started_at")),
        conclusion=data.get("conclusion", ""),
        finished_at=_parse_dt(data.get("finished_at")),
        error=data.get("error", ""),
    )


def decode_artifact(data: dict) -> Artifact:
    return Artifact(
        id=data["id"],
        run_id=data.get("run_id", ""),
        attempt_id=data.get("attempt_id", ""),
        session_id=data.get("session_id", ""),
        name=data.get("name", ""),
        media_type=data.get("media_type", ""),
        size=int(data.get("size", 0)),
        sha256=data.get("sha256", ""),
        redacted=bool(data.get("redacted", False)),
        created_at=_parse_dt(data.get("created_at")),
    )


def decode_observation(data: dict) -> Observation:
    from .core import Fact

    facts = [
        Fact(
            kind=f["kind"],
            subject=f["subject"],
            predicate=f["predicate"],
            value=f["value"],
            source=f.get("source", ""),
            confidence=float(f.get("confidence", 0.0)),
            taint=f.get("taint", ""),
            observation_id=f.get("observation_id", ""),
            artifact_ids=list(f.get("artifact_ids") or []),
        )
        for f in data.get("facts") or []
    ]
    return Observation(
        id=data["id"],
        run_id=data["run_id"],
        intent_id=data["intent_id"],
        attempt_id=data["attempt_id"],
        kind=data["kind"],
        summary=data.get("summary", ""),
        target=data["target"],
        evidence=[decode_artifact(a) for a in data.get("evidence") or []],
        created_at=_parse_dt(data.get("created_at")),
        facts=facts,
    )


def decode_node(data: dict) -> Node:
    return Node(
        id=data["id"],
        run_id=data["run_id"],
        kind=data["kind"],
        state=data["state"],
        created_at=_parse_dt(data.get("created_at")),
        updated_at=_parse_dt(data.get("updated_at")),
        priority=int(data.get("priority", 0)),
        payload=data.get("payload"),
        source_intent_id=data.get("source_intent_id", ""),
        reason=data.get("reason", ""),
    )


def decode_edge(data: dict):
    from .core import Edge

    return Edge(
        run_id=data["run_id"],
        from_id=data["from"],
        rel=data["rel"],
        to_id=data["to"],
        created_at=_parse_dt(data.get("created_at")),
    )
