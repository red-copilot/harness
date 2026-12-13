"""The single writer for one Run's journal, state and board.

Python port of ``engine/kernel/writer.go``. Every mutating method takes the
writer lock, seals the batch (registered secret values are removed from each
payload before it is hashed), appends it atomically to the store, and only then
adopts the returned state and the replay-validated board. A failed append or a
failed projection never mutates the committed state.

Sealing note
------------
Go builds records first and re-seals them with ``Redactor.SealBatch``. This
port redacts each entry's canonical JSON payload *before* ``new_record`` so a
registered secret never reaches the journal, then still runs
``SealBatch``/``SealFinalization`` so the state error, verdict message and
verdict evidence are redacted in one place.

Replay note
-----------
The Python board projection of ``run.resumed`` needs the record ``at`` field
(Go's ``RunResumedRecord`` has no time), so :meth:`Writer.resume` includes it.
"""

from __future__ import annotations

import copy
import json
import threading
from datetime import datetime
from typing import Any, Callable, Optional, Sequence

from ..core import (
    HarnessError,
    Outcome,
    Phase,
    State,
    Transition,
    TransitionKind,
    Usage,
    _utc,
    canonical_json,
)
from ..core import (
    advance as advance_state,
)
from ..journal import (
    RESUME_NORMALIZATIONS,
    Board,
    Record,
    RecordType,
    new_record,
)
from ..redaction import (
    Batch,
    Finalization,
    LogRecord,
    Redactor,
    SealedBatch,
    SealedFinalization,
    SealedLog,
)
from .entries import Entry

__all__ = [
    "ErrRunClosed",
    "Writer",
    "add_usage",
    "clone_board",
    "state_projection_changed",
    "usage_at_least",
    "usage_delta",
]


class ErrRunClosed(HarnessError):
    """The Run's journal has already been finalized."""


class Writer:
    """Single writer for one Run's journal, state and board."""

    def __init__(
        self,
        store: Any,
        redactor: Optional[Redactor],
        clock: Any,
        manifest: Any,
        digest: str,
        state: State,
        board: Board,
        publish: Optional[Callable[[Record], None]] = None,
    ) -> None:
        self.store = store
        self.redactor = redactor if redactor is not None else Redactor()
        self.clock = clock
        self.manifest = manifest
        self.digest = digest
        self.run_id = manifest.run_id

        self._lock = threading.RLock()
        self._state = state
        self._board = board
        self._closed = False

        self.publish = publish

        self._entity_lock = threading.Lock()
        self._entity_base = state.head_seq * 1_000_000
        self._entity_seq = 0
        # An IDSource may implement new_entity_id; it then owns identity.
        self.new_entity: Optional[Callable[[str, str], str]] = None

    # -- identity ----------------------------------------------------------

    def now(self) -> Optional[datetime]:
        if self.clock is None:
            return None
        return _utc(self.clock.now())

    def entity(self, kind: str) -> str:
        """An opaque, Run-unique identity; IDs are never parsed."""
        if self.new_entity is not None:
            return self.new_entity(self.run_id, kind)
        with self._entity_lock:
            self._entity_seq += 1
            return f"{self.run_id}:{kind}:{self._entity_base + self._entity_seq}"

    def _at(self, at: Optional[datetime]) -> datetime:
        if at is not None:
            return _utc(at)
        now = self.now()
        if now is None:
            raise HarnessError("writer has no clock and no transition time was supplied")
        return now

    # -- snapshots ---------------------------------------------------------

    def state_snapshot(self) -> State:
        with self._lock:
            return copy.deepcopy(self._state)

    def board_snapshot(self) -> Board:
        with self._lock:
            return clone_board(self._board)

    # -- lifecycle writes --------------------------------------------------

    def advance(self, transition: Transition, *entries: Entry) -> State:
        """Apply one state-machine transition and its records atomically."""
        with self._lock:
            self._ensure_open()
            at = self._at(transition.at)
            transition = _replace_transition(transition, at)
            next_state = advance_state(self._state, transition)
            goal = transition.kind == TransitionKind.GOAL_CANDIDATE
            records, projected = self.compose(
                next_state, at, True, True, goal, list(entries)
            )
            return self._append_batch(records, projected, next_state)

    def append(self, at: Optional[datetime], *entries: Entry) -> State:
        """Record board or audit changes without a lifecycle transition."""
        with self._lock:
            self._ensure_open()
            at = self._at(at)
            next_state = copy.deepcopy(self._state)
            records, projected = self.compose(
                next_state, at, False, False, False, list(entries)
            )
            return self._append_batch(records, projected, next_state)

    def round(
        self,
        at: Optional[datetime],
        usage: Usage,
        non_growth_rounds: int,
        reason_failures: int,
        stagnated: bool,
    ) -> State:
        """Record usage and exploration counters between turns."""
        with self._lock:
            self._ensure_open()
            at = self._at(at)
            if not usage_at_least(usage, self._state.usage):
                raise HarnessError("usage must not decrease")
            next_state = copy.deepcopy(self._state)
            next_state.usage = usage
            next_state.non_growth_rounds = non_growth_rounds
            next_state.reason_failures = reason_failures
            next_state.stagnated = next_state.stagnated or stagnated
            next_state.validate()
            records, projected = self.compose(
                next_state, at, False, True, False, []
            )
            return self._append_batch(records, projected, next_state)

    def mark_goal_candidate(self, at: Optional[datetime], *entries: Entry) -> State:
        """Persist a candidate without entering the verifying phase yet."""
        with self._lock:
            self._ensure_open()
            at = self._at(at)
            if self._state.phase != Phase.RUNNING:
                raise HarnessError(
                    f"goal candidate requires running phase, have {self._state.phase!r}"
                )
            next_state = copy.deepcopy(self._state)
            next_state.goal_candidate = True
            staged = [Entry(RecordType.RUN_GOAL_CANDIDATE, {"at": at}), *entries]
            records, projected = self.compose(
                next_state, at, False, True, False, staged
            )
            return self._append_batch(records, projected, next_state)

    def clear_goal_candidate(self, at: Optional[datetime], *entries: Entry) -> State:
        """Retract a candidate that the verifier judged partial.

        The candidate must leave durable state too: leaving it set while the
        planner resumes would make a later stagnation write fail validation
        and would make a resumed Run re-enter objective checking with stale
        evidence.
        """
        with self._lock:
            self._ensure_open()
            at = self._at(at)
            if not self._state.goal_candidate:
                if entries:
                    return self.append(at, *entries)
                return self.state_snapshot()
            next_state = copy.deepcopy(self._state)
            next_state.goal_candidate = False
            next_state.validate()
            records, projected = self.compose(
                next_state, at, False, True, False, list(entries)
            )
            return self._append_batch(records, projected, next_state)

    def resume(self, at: Optional[datetime]) -> State:
        """Append the replayable resume normalization record.

        ``run.resumed`` carries ``at`` because the Python board projection
        stamps normalized entities with it.
        """
        at_value = self._at(at)
        head_seq = self.state_snapshot().head_seq
        return self.append(
            at_value,
            Entry(
                RecordType.RUN_RESUMED,
                {
                    "head_seq": head_seq,
                    "normalizations": list(RESUME_NORMALIZATIONS),
                    "at": at_value,
                },
            ),
        )

    def finalize(
        self,
        at: Optional[datetime],
        outcome: str,
        error_text: str = "",
        verdict: Any = None,
        *entries: Entry,
    ) -> State:
        """Write the terminal state, verdict and records atomically."""
        with self._lock:
            self._ensure_open()
            at = self._at(at)
            transition = Transition(
                kind=TransitionKind.FINALIZE,
                at=at,
                outcome=outcome,
                verdict=verdict,
                error=error_text,
                usage=copy.deepcopy(self._state.usage),
            )
            next_state = advance_state(self._state, transition)
            staged = list(entries)
            if outcome == Outcome.INTERRUPTED:
                staged.append(
                    Entry(
                        RecordType.RUN_INTERRUPTED,
                        {"reason": error_text, "at": at},
                    )
                )
            else:
                finalized: dict[str, Any] = {
                    "outcome": outcome,
                    "error": error_text,
                    "usage": next_state.usage,
                    "at": at,
                }
                if verdict is not None:
                    finalized["verification_level"] = getattr(verdict, "level", 0)
                    finalized["verdict_claims"] = list(
                        getattr(verdict, "claims", None) or []
                    )
                staged.append(Entry(RecordType.RUN_FINALIZED, finalized))
            records, _projected = self.compose(
                next_state, at, False, False, False, staged
            )
            finalization = Finalization(
                run_id=self.run_id,
                expected_head=self._state.head_seq,
                outcome=outcome,
                finished_at=at,
                error=error_text,
                usage=next_state.usage,
                verdict=verdict,
                records=records,
            )
            sealed: SealedFinalization = self.redactor.seal_finalization(finalization)
            final = sealed.finalization
            persisted = self.store.finalize(
                final.records,
                outcome=final.outcome,
                expected_head=final.expected_head,
                verdict=final.verdict,
                finished_at=final.finished_at,
                error=final.error,
                usage=final.usage,
            )
            state = self.commit(final.records, persisted)
            self._closed = True
            return state

    def append_log(self, record: Any) -> None:
        """Append one already-structured log line (redacted before storage)."""
        with self._lock:
            self._ensure_open()
            log = _coerce_log(record)
            sealed: SealedLog = self.redactor.seal_log(log)
            value = sealed.log
            self.store.append_logs(
                self.run_id,
                [(value.session_id, value.stream, value.time, value.text)],
            )

    def closed_now(self) -> bool:
        with self._lock:
            return self._closed

    # -- internals ---------------------------------------------------------

    def _ensure_open(self) -> None:
        if self._closed:
            raise ErrRunClosed(f"run {self.run_id} journal closed")

    def _append_batch(
        self, records: list[Record], projected: Board, next_state: State
    ) -> State:
        next_state = copy.deepcopy(next_state)
        next_state.board_revision = projected.revision
        next_state.head_seq, next_state.head_hash = 0, ""
        batch = Batch(
            run_id=self.run_id,
            expected_head=self._state.head_seq,
            records=records,
            state=next_state,
            board_revision=projected.revision,
        )
        sealed: SealedBatch = self.redactor.seal_batch(batch)
        persisted = self.store.append(
            sealed.batch.records,
            expected_head=sealed.batch.expected_head,
            board_revision=sealed.batch.board_revision,
            state=sealed.batch.state,
        )
        return self.commit(sealed.batch.records, persisted)

    def _seal_payload(self, payload: Any) -> dict[str, Any]:
        """Canonicalize and redact one payload before it is hashed."""
        if payload is None:
            payload = {}
        try:
            raw = canonical_json(payload)
        except (TypeError, ValueError) as err:
            raise HarnessError(f"encode record payload: {err}") from err
        redacted = self.redactor.redact_json(raw)
        try:
            decoded = json.loads(redacted.decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise HarnessError("record payload became invalid after redaction") from err
        if not isinstance(decoded, dict):
            raise HarnessError("record payload must be a mapping")
        return decoded

    def compose(
        self,
        next_state: State,
        at: datetime,
        auto_phase: bool,
        auto_state: bool,
        goal: bool,
        entries: Sequence[Entry],
    ) -> tuple[list[Record], Board]:
        """Build the record chain and the projected board. Caller holds lock."""
        staged: list[Entry] = []
        if auto_state and state_projection_changed(self._state, next_state):
            staged.append(
                Entry(
                    RecordType.RUN_STATE,
                    {
                        "usage": next_state.usage,
                        "goal_candidate": next_state.goal_candidate,
                        "non_growth_rounds": next_state.non_growth_rounds,
                        "reason_failures": next_state.reason_failures,
                        "stagnated": next_state.stagnated,
                    },
                )
            )
        if auto_phase and next_state.phase != self._state.phase:
            staged.append(
                Entry(
                    RecordType.RUN_PHASE,
                    {"from": self._state.phase, "to": next_state.phase, "at": at},
                )
            )
        if goal:
            staged.append(Entry(RecordType.RUN_GOAL_CANDIDATE, {"at": at}))
        staged.extend(entries)

        prev = self._state.head_hash
        seq = self._state.head_seq + 1
        board = clone_board(self._board)
        records: list[Record] = []
        for index, item in enumerate(staged):
            payload = self._seal_payload(item.payload)
            try:
                record = new_record(self.run_id, seq, item.type, at, payload, prev)
            except HarnessError as err:
                raise HarnessError(
                    f"record {index} ({item.type}): {err}"
                ) from err
            try:
                board.apply(record)
            except (HarnessError, KeyError, TypeError, ValueError) as err:
                # Malformed payloads must fail closed as a typed error; the
                # journal projection may surface raw KeyError/TypeError.
                raise HarnessError(
                    f"project record {index} ({item.type}): {err}"
                ) from err
            records.append(record)
            prev = record.hash
            seq += 1
        try:
            board.validate()
        except (HarnessError, KeyError, TypeError, ValueError) as err:
            raise HarnessError(f"projected board: {err}") from err
        return records, board

    def commit(self, records: Sequence[Record], state: State) -> State:
        """Adopt the store's state and a replay-validated board. Caller holds lock."""
        board = clone_board(self._board)
        for record in records:
            try:
                board.apply(record)
            except (HarnessError, KeyError, TypeError, ValueError) as err:
                raise HarnessError(
                    f"apply persisted record {record.type}: {err}"
                ) from err
        try:
            board.validate()
        except (HarnessError, KeyError, TypeError, ValueError) as err:
            raise HarnessError(f"persisted board: {err}") from err
        if board.revision != state.board_revision:
            raise HarnessError(
                f"persisted board revision {board.revision} does not match "
                f"state {state.board_revision}"
            )
        self._state = state
        self._board = board
        if self.publish is not None:
            for record in records:
                self.publish(record)
        return self._state

    # -- helpers -----------------------------------------------------------

    @staticmethod
    def clone_board(board: Board) -> Board:
        return clone_board(board)

    @staticmethod
    def state_projection_changed(previous: State, next_state: State) -> bool:
        return state_projection_changed(previous, next_state)

    @staticmethod
    def usage_at_least(next_usage: Usage, previous: Usage) -> bool:
        return usage_at_least(next_usage, previous)

    @staticmethod
    def add_usage(base: Usage, delta: Usage) -> Usage:
        return add_usage(base, delta)

    @staticmethod
    def usage_delta(before: Usage, after: Usage) -> Usage:
        return usage_delta(before, after)


# --- copy / usage helpers (Go package functions) -----------------------------


def clone_board(board: Board) -> Board:
    """Copy every list so projecting a batch cannot mutate the committed board."""
    clone = copy.copy(board)
    clone.claims = copy.deepcopy(board.claims)
    clone.intents = copy.deepcopy(board.intents)
    clone.attempts = copy.deepcopy(board.attempts)
    clone.observations = copy.deepcopy(board.observations)
    clone.artifacts = copy.deepcopy(board.artifacts)
    clone.nodes = copy.deepcopy(board.nodes)
    clone.edges = copy.deepcopy(board.edges)
    return clone


def state_projection_changed(previous: State, next_state: State) -> bool:
    return (
        previous.usage != next_state.usage
        or previous.goal_candidate != next_state.goal_candidate
        or previous.non_growth_rounds != next_state.non_growth_rounds
        or previous.reason_failures != next_state.reason_failures
        or previous.stagnated != next_state.stagnated
    )


def usage_at_least(next_usage: Usage, previous: Usage) -> bool:
    return (
        next_usage.input_tokens >= previous.input_tokens
        and next_usage.output_tokens >= previous.output_tokens
        and next_usage.total_tokens >= previous.total_tokens
        and next_usage.model_calls >= previous.model_calls
        and next_usage.tool_calls >= previous.tool_calls
        and next_usage.cost_usd >= previous.cost_usd
    )


def add_usage(base: Usage, delta: Usage) -> Usage:
    """Add a delta, clamping negative transport counters (they never rewind)."""
    out = copy.deepcopy(base)
    out.input_tokens += max(delta.input_tokens, 0)
    out.output_tokens += max(delta.output_tokens, 0)
    out.total_tokens += max(delta.total_tokens, 0)
    out.model_calls += max(delta.model_calls, 0)
    out.tool_calls += max(delta.tool_calls, 0)
    if delta.cost_usd > 0:
        out.cost_usd += delta.cost_usd
    return out


def usage_delta(before: Usage, after: Usage) -> Usage:
    return Usage(
        input_tokens=after.input_tokens - before.input_tokens,
        output_tokens=after.output_tokens - before.output_tokens,
        total_tokens=after.total_tokens - before.total_tokens,
        model_calls=after.model_calls - before.model_calls,
        tool_calls=after.tool_calls - before.tool_calls,
        cost_usd=after.cost_usd - before.cost_usd,
    )


# --- small coercion helpers --------------------------------------------------


def _replace_transition(transition: Transition, at: datetime) -> Transition:
    return Transition(
        kind=transition.kind,
        at=at,
        head_seq=transition.head_seq,
        board_revision=transition.board_revision,
        usage=transition.usage,
        non_growth_rounds=transition.non_growth_rounds,
        reason_failures=transition.reason_failures,
        stagnated=transition.stagnated,
        outcome=transition.outcome,
        verdict=transition.verdict,
        error=transition.error,
    )


def _coerce_log(record: Any) -> LogRecord:
    if isinstance(record, LogRecord):
        return copy.copy(record)
    if isinstance(record, dict):
        return LogRecord(
            seq=int(record.get("seq", 0) or 0),
            run_id=str(record.get("run_id", "") or ""),
            session_id=str(record.get("session_id", "") or ""),
            stream=str(record.get("stream", "") or ""),
            time=record.get("time"),
            text=str(record.get("text", "") or ""),
        )
    return LogRecord(
        seq=int(getattr(record, "seq", 0) or 0),
        run_id=str(getattr(record, "run_id", "") or ""),
        session_id=str(getattr(record, "session_id", "") or ""),
        stream=str(getattr(record, "stream", "") or ""),
        time=getattr(record, "time", None),
        text=str(getattr(record, "text", "") or ""),
    )
