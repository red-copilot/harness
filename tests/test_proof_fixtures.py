"""Valid graph-proof records shared by synthetic success tests."""

from __future__ import annotations

import hashlib
from datetime import datetime

from red_harness.core import (
    Artifact,
    Claim,
    ClaimKind,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    Observation,
    dataclass_dict,
)
from red_harness.journal import RecordType


def proof_items(run_id: str, at: datetime) -> list[tuple[str, dict]]:
    artifact_bytes = b"proof"
    digest = hashlib.sha256(artifact_bytes).hexdigest()
    artifact = Artifact(
        id=digest,
        run_id=run_id,
        attempt_id="attempt-1",
        session_id="executor-1",
        name="evidence.txt",
        media_type="text/plain",
        size=len(artifact_bytes),
        sha256=digest,
        created_at=at,
    )
    observation = Observation(
        id="obs-1",
        run_id=run_id,
        intent_id="intent-1",
        attempt_id="attempt-1",
        kind="probe.result",
        summary="observed proof",
        target="target-1",
        evidence=[artifact],
        created_at=at,
    )
    intent = Intent(
        id="intent-1",
        run_id=run_id,
        from_claim_ids=["origin"],
        description="collect proof",
        state=IntentState.OPEN,
        created_at=at,
    )
    attempt = IntentAttempt(
        id="attempt-1",
        run_id=run_id,
        intent_id="intent-1",
        session_id="executor-1",
        phase=IntentAttemptPhase.RUNNING,
        started_at=at,
    )

    def claim(claim_id: str, kind: str, description: str, *, finding: bool = False) -> dict:
        value = Claim(
            id=claim_id,
            run_id=run_id,
            task_id="task-1",
            kind=kind,
            description=description,
            observation_ids=["obs-1"] if finding else [],
            artifact_ids=[digest] if finding else [],
            created_at=at,
        )
        return {"claim": dataclass_dict(value)}

    def node(node_id: str, kind: str, state: str, claim_id: str = "") -> dict:
        payload = {"claim_id": claim_id, "description": node_id} if claim_id else None
        value = Node(
            id=node_id,
            run_id=run_id,
            kind=kind,
            state=state,
            created_at=at,
            updated_at=at,
            payload=payload,
        )
        return {"node": dataclass_dict(value)}

    return [
        (RecordType.CLAIM_CREATED, claim("origin", ClaimKind.ORIGIN, "origin")),
        (RecordType.CLAIM_CREATED, claim("goal", ClaimKind.GOAL, "goal")),
        (RecordType.INTENT_PROPOSED, {"intent": dataclass_dict(intent)}),
        (
            RecordType.INTENT_CLAIMED,
            {"intent_id": "intent-1", "executor_id": "executor-1", "at": at},
        ),
        (RecordType.ATTEMPT_STARTED, {"attempt": dataclass_dict(attempt)}),
        (RecordType.ARTIFACT_STORED, {"artifact": dataclass_dict(artifact)}),
        (
            RecordType.OBSERVATION_CREATED,
            {"observation": dataclass_dict(observation)},
        ),
        (RecordType.CLAIM_CREATED, claim("claim-1", ClaimKind.FINDING, "found proof", finding=True)),
        (
            RecordType.ATTEMPT_CONCLUDED,
            {"attempt_id": "attempt-1", "conclusion": "execute", "at": at},
        ),
        (
            RecordType.INTENT_CONCLUDED,
            {"intent_id": "intent-1", "result_claim_id": "claim-1", "at": at},
        ),
        (
            RecordType.NODE_CREATED,
            node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"),
        ),
        (RecordType.NODE_CREATED, node("goal", NodeKind.GOAL, NodeState.OPEN, "goal")),
        (RecordType.NODE_CREATED, node("intent-1", NodeKind.INTENT, NodeState.DONE)),
        (
            RecordType.NODE_CREATED,
            node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1"),
        ),
        (
            RecordType.GOAL_MET,
            {"goal_id": "goal", "evidence_id": "claim-1", "reason": "proof", "at": at},
        ),
    ]
