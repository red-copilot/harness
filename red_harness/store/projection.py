"""Read-model projection and the ``rm_*`` entity decoders.

The projection is rebuildable: it is derived from the journal and never
authoritative. A replay compares the rebuilt projection against the committed
revision, so a projection that drifts fails closed instead of being served.
"""

from __future__ import annotations

import json
import sqlite3
from datetime import datetime
from typing import Any, Optional

from ..core import (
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
    _utc,
    canonical_json,
)
from ..journal import (
    NORMALIZE_ATTEMPTS_INTERRUPTED,
    NORMALIZE_INTENTS_REOPENED,
    Board,
    Record,
    RecordType,
    decode_record,
)
from .rows import _bool_int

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
    from ..core import Edge, EdgeRel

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
    from ..core import Edge

    return Edge(
        run_id=data["run_id"],
        from_id=data["from"],
        rel=data["rel"],
        to_id=data["to"],
        created_at=_parse_dt(data.get("created_at")),
    )
