"""JSON decoders for the board projection's entity payloads.

Every function here turns one already-validated payload dict back into its
domain type. They are pure: no clock, no store, no file access. The board keeps
them because a replay must rebuild the same entities from the same bytes.

Split out of :mod:`red_harness.journal.projection` so that module owns the
Board aggregate alone; the projection re-exports these names, so
``manifest.py`` and existing callers keep their import paths.
"""

from __future__ import annotations

from datetime import datetime
from typing import Any, Optional

from ..core import (
    Artifact,
    Claim,
    Edge,
    HarnessError,
    Intent,
    IntentAttempt,
    Node,
    Observation,
    State,
    Usage,
    _blank,
    _utc,
)

__all__ = [
    "_artifact_from",
    "_attempt_from",
    "_claim_from",
    "_dt",
    "_edge_from",
    "_intent_from",
    "_node_from",
    "_observation_from",
    "_state_from",
    "_validate_artifact",
]


def _validate_artifact(artifact: Artifact) -> None:
    if _blank(artifact.id) or _blank(artifact.run_id) or _blank(artifact.attempt_id) or _blank(artifact.name):
        raise HarnessError("artifact id, run_id, attempt_id and name are required")
    if len(artifact.sha256) != 64:
        raise HarnessError(f"artifact {artifact.id!r} sha256 must be 64 hex characters")
    if artifact.id != artifact.sha256:
        raise HarnessError(f"artifact {artifact.id!r} id does not match content hash {artifact.sha256!r}")
    if artifact.size < 0:
        raise HarnessError(f"artifact {artifact.id!r} size must not be negative")


def _dt(value: Any) -> Optional[datetime]:
    if value is None:
        return None
    if isinstance(value, datetime):
        return _utc(value)
    text = str(value)
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    return _utc(datetime.fromisoformat(text))


def _claim_from(data: dict) -> Claim:
    return Claim(
        id=data["id"],
        run_id=data["run_id"],
        task_id=data["task_id"],
        kind=data["kind"],
        description=data["description"],
        source_intent_id=data.get("source_intent_id", ""),
        observation_ids=list(data.get("observation_ids") or []),
        artifact_ids=list(data.get("artifact_ids") or []),
        created_at=_dt(data.get("created_at")),
    )


def _intent_from(data: dict) -> Intent:
    return Intent(
        id=data["id"],
        run_id=data["run_id"],
        from_claim_ids=list(data.get("from_claim_ids") or []),
        description=data["description"],
        state=data["state"],
        class_=data.get("class", ""),
        target=data.get("target", ""),
        executor_id=data.get("executor_id", ""),
        attempt_ids=list(data.get("attempt_ids") or []),
        result_claim_id=data.get("result_claim_id", ""),
        created_at=_dt(data.get("created_at")),
        claimed_at=_dt(data.get("claimed_at")),
        concluded_at=_dt(data.get("concluded_at")),
        error=data.get("error", ""),
    )


def _attempt_from(data: dict) -> IntentAttempt:
    return IntentAttempt(
        id=data["id"],
        run_id=data["run_id"],
        intent_id=data["intent_id"],
        session_id=data["session_id"],
        phase=data["phase"],
        started_at=_dt(data.get("started_at")),
        conclusion=data.get("conclusion", ""),
        finished_at=_dt(data.get("finished_at")),
        error=data.get("error", ""),
    )


def _artifact_from(data: dict) -> Artifact:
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
        created_at=_dt(data.get("created_at")),
    )


def _observation_from(data: dict) -> Observation:
    from ..core import Fact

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
            edge_source=f.get("edge_source", ""),
            edge_relation=f.get("edge_relation", ""),
            edge_target=f.get("edge_target", ""),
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
        evidence=[_artifact_from(a) for a in data.get("evidence") or []],
        created_at=_dt(data.get("created_at")),
        facts=facts,
    )


def _node_from(data: dict) -> Node:
    return Node(
        id=data["id"],
        run_id=data["run_id"],
        kind=data["kind"],
        state=data["state"],
        created_at=_dt(data.get("created_at")),
        updated_at=_dt(data.get("updated_at")),
        priority=int(data.get("priority", 0)),
        payload=data.get("payload"),
        source_intent_id=data.get("source_intent_id", ""),
        reason=data.get("reason", ""),
    )


def _edge_from(data: dict) -> Edge:
    return Edge(
        run_id=data["run_id"],
        from_id=data["from"],
        rel=data["rel"],
        to_id=data["to"],
        created_at=_dt(data.get("created_at")),
    )


def _state_from(data: dict) -> State:
    usage = Usage(**data["usage"]) if data.get("usage") else Usage()
    return State(
        run_id=data["run_id"],
        phase=data["phase"],
        outcome=data.get("outcome", ""),
        head_seq=int(data.get("head_seq", 0)),
        head_hash=data.get("head_hash", ""),
        board_revision=int(data.get("board_revision", 0)),
        usage=usage,
        goal_candidate=bool(data.get("goal_candidate", False)),
        non_growth_rounds=int(data.get("non_growth_rounds", 0)),
        reason_failures=int(data.get("reason_failures", 0)),
        stagnated=bool(data.get("stagnated", False)),
        started_at=_dt(data.get("started_at")),
        finished_at=_dt(data.get("finished_at")),
        error=data.get("error", ""),
    )
