"""Row encoding for ``run_state``.

Nanosecond timestamps and integer booleans, because SQLite has neither. Kept
next to the column list so the layout and the value encoding stay together.
"""

from __future__ import annotations

import json
from datetime import datetime, timezone
from typing import Optional

from ..core import CorruptJournal, State, Usage, _utc, canonical_json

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
