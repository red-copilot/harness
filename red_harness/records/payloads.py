"""Per-type record payload dataclasses and the version registry.

``RECORD_CONTRACTS`` is the single place that says which payload class a record
type carries and at which schema version. An unknown type or a wrong version
fails closed in :func:`encode_record`; nothing here returns ``None``.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from ..core import (
    Artifact,
    Claim,
    ClaimVerdict,
    Edge,
    Intent,
    IntentAttempt,
    Node,
    Observation,
    TargetBinding,
    Usage,
)
from .codec import _JSON_KEYS, _om, _om_dict, _om_list
from .vocabulary import RecordType

__all__ = [
    "RECORD_CONTRACTS",
    "AgentEventRecord",
    "ArtifactStoredRecord",
    "AttemptCancelledRecord",
    "AttemptConcludedRecord",
    "AttemptFailedRecord",
    "AttemptStartedRecord",
    "AttemptTimedOutRecord",
    "BudgetExceededRecord",
    "BudgetRefusedRecord",
    "ClaimCreatedRecord",
    "CleanupFailedRecord",
    "ContextTruncatedRecord",
    "ControlErrorRecord",
    "EdgeCreatedRecord",
    "FactRejectedRecord",
    "GoalMetRecord",
    "IntentAbandonedRecord",
    "IntentClaimedRecord",
    "IntentCompletedRecord",
    "IntentConcludedRecord",
    "IntentDeniedRecord",
    "IntentPinnedRecord",
    "IntentProposedRecord",
    "IntentReopenedRecord",
    "NodeCreatedRecord",
    "NodeStateChangedRecord",
    "ObjectivePartialRecord",
    "ObservationCreatedRecord",
    "ReasonCompletedRecord",
    "ReasonRejectedRecord",
    "ReasonStartedRecord",
    "RecordContract",
    "RunCreatedRecord",
    "RunFinalizedRecord",
    "RunGoalCandidateRecord",
    "RunInterruptedRecord",
    "RunPhaseRecord",
    "RunResumedRecord",
    "RunStateRecord",
    "ScopeRateLimitedRecord",
    "TargetClosedRecord",
    "TargetProvisionedRecord",
    "VerifierCompletedRecord",
    "VerifierStartedRecord",
    "record_schema_version",
    "record_types",
]


@dataclass
class RunCreatedRecord:
    task_id: str = ""
    target_id: str = ""
    manifest_digest: str = ""
    scope_digest: str = _om("")
    reasoner_id: str = ""
    executor_id: str = ""
    policy_digest: str = ""
    scope_enforcement: dict[str, str] = _om_dict()


@dataclass
class RunPhaseRecord:
    from_: str = ""
    to: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunStateRecord:
    usage: Usage = field(default_factory=Usage)
    goal_candidate: bool = _om(False)
    non_growth_rounds: int = _om(0)
    reason_failures: int = _om(0)
    stagnated: bool = _om(False)


@dataclass
class RunGoalCandidateRecord:
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunResumedRecord:
    head_seq: int = 0
    normalizations: list[str] = _om_list()


@dataclass
class RunInterruptedRecord:
    reason: str = ""
    operator: str = _om("")
    at: Optional[datetime] = None


@dataclass
class RunFinalizedRecord:
    outcome: str = ""
    verdict_sha256: str = _om("")
    error: str = _om("")
    usage: Usage = field(default_factory=Usage)
    verification_level: int = _om(0)
    verdict_claims: list[ClaimVerdict] = _om_list()
    verdict: Optional[dict[str, Any]] = _om(None)
    at: Optional[datetime] = None


@dataclass
class TargetProvisionedRecord:
    binding: Optional[TargetBinding] = None
    runtime_digest: str = _om("")


@dataclass
class TargetClosedRecord:
    error: str = _om("")


@dataclass
class ReasonStartedRecord:
    board_revision: int = 0
    can_create_intent: bool = False
    task_kind: str = _om("")


@dataclass
class ReasonCompletedRecord:
    intent_ids: list[str] = _om_list()
    goal_candidate: bool = _om(False)


@dataclass
class ReasonRejectedRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentProposedRecord:
    intent: Optional[Intent] = None


@dataclass
class IntentDeniedRecord:
    intent_id: str = _om("")
    description: str = _om("")
    class_: str = _om("")
    target: str = _om("")
    reason: str = ""
    scope_digest: str = _om("")
    at: Optional[datetime] = None


@dataclass
class IntentClaimedRecord:
    intent_id: str = ""
    executor_id: str = ""
    at: Optional[datetime] = None
    task_kind: str = _om("")


@dataclass
class IntentConcludedRecord:
    intent_id: str = ""
    result_claim_id: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentCompletedRecord:
    """Goal-driven terminal transition; unfinished Intents stop scheduling."""

    intent_id: str = ""
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentAbandonedRecord:
    intent_id: str = ""
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class IntentReopenedRecord:
    intent_id: str = ""
    at: Optional[datetime] = None


@dataclass
class AttemptStartedRecord:
    attempt: Optional[IntentAttempt] = None


@dataclass
class AttemptConcludedRecord:
    attempt_id: str = ""
    conclusion: str = _om("")
    at: Optional[datetime] = None


@dataclass
class AttemptFailedRecord:
    attempt_id: str = ""
    error: str = _om("")
    at: Optional[datetime] = None


@dataclass
class AttemptCancelledRecord:
    attempt_id: str = ""
    at: Optional[datetime] = None


@dataclass
class AttemptTimedOutRecord:
    attempt_id: str = ""
    at: Optional[datetime] = None


@dataclass
class ClaimCreatedRecord:
    claim: Optional[Claim] = None


@dataclass
class ObservationCreatedRecord:
    observation: Optional[Observation] = None


@dataclass
class ObjectivePartialRecord:
    accepted: int = 0
    total: int = 0
    rounds: int = 0
    at: Optional[datetime] = None


@dataclass
class CleanupFailedRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class FactRejectedRecord:
    attempt_id: str = ""
    observation: str = _om("")
    index: int = 0
    reason: str = ""
    at: Optional[datetime] = None


@dataclass
class ArtifactStoredRecord:
    artifact: Optional[Artifact] = None


@dataclass
class NodeCreatedRecord:
    node: Optional[Node] = None


@dataclass
class NodeStateChangedRecord:
    node_id: str = ""
    from_: str = ""
    to: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class EdgeCreatedRecord:
    edge: Optional[Edge] = None


@dataclass
class GoalMetRecord:
    goal_id: str = ""
    evidence_id: str = ""
    reason: str = _om("")
    at: Optional[datetime] = None


@dataclass
class ContextTruncatedRecord:
    context: str = ""
    candidates: int = 0
    kept: int = 0
    dropped: int = 0


@dataclass
class AgentEventRecord:
    native_type: str = ""
    data: Optional[bytes] = _om()


@dataclass
class VerifierStartedRecord:
    evidence_digest: str = _om("")


@dataclass
class VerifierCompletedRecord:
    verdict_sha256: str = _om("")
    duration_ms: int = _om(0)
    verdict: Optional[dict[str, Any]] = _om(None)


@dataclass
class ControlErrorRecord:
    error: str = ""
    at: Optional[datetime] = None


@dataclass
class BudgetExceededRecord:
    dimension: str = ""
    limit: int = 0
    at: Optional[datetime] = None


@dataclass
class IntentPinnedRecord:
    intent_id: str = ""
    targets: list[dict] = _om_list()


@dataclass
class ScopeRateLimitedRecord:
    intent_id: str = ""
    limit: int = 0
    retry_after: float = 0.0
    at: Optional[datetime] = None


@dataclass
class BudgetRefusedRecord:
    error: str = ""
    at: Optional[datetime] = None


# NodeStateChangedRecord now exists; register its ``from_`` key.
_JSON_KEYS[(NodeStateChangedRecord, "from_")] = "from"


@dataclass(frozen=True)
class RecordContract:
    """One registered record type: schema version and payload class."""

    version: int
    payload: type


RECORD_CONTRACTS: dict[str, RecordContract] = {
    RecordType.RUN_CREATED: RecordContract(1, RunCreatedRecord),
    RecordType.RUN_PHASE: RecordContract(1, RunPhaseRecord),
    RecordType.RUN_STATE: RecordContract(1, RunStateRecord),
    RecordType.RUN_GOAL_CANDIDATE: RecordContract(1, RunGoalCandidateRecord),
    RecordType.RUN_RESUMED: RecordContract(1, RunResumedRecord),
    RecordType.RUN_INTERRUPTED: RecordContract(1, RunInterruptedRecord),
    RecordType.RUN_FINALIZED: RecordContract(1, RunFinalizedRecord),
    RecordType.TARGET_PROVISIONED: RecordContract(1, TargetProvisionedRecord),
    RecordType.TARGET_CLOSED: RecordContract(1, TargetClosedRecord),
    RecordType.REASON_STARTED: RecordContract(1, ReasonStartedRecord),
    RecordType.REASON_COMPLETED: RecordContract(1, ReasonCompletedRecord),
    RecordType.REASON_REJECTED: RecordContract(1, ReasonRejectedRecord),
    RecordType.INTENT_PROPOSED: RecordContract(1, IntentProposedRecord),
    RecordType.INTENT_DENIED: RecordContract(1, IntentDeniedRecord),
    RecordType.INTENT_PINNED: RecordContract(1, IntentPinnedRecord),
    RecordType.SCOPE_RATE_LIMITED: RecordContract(1, ScopeRateLimitedRecord),
    RecordType.INTENT_CLAIMED: RecordContract(1, IntentClaimedRecord),
    RecordType.INTENT_CONCLUDED: RecordContract(1, IntentConcludedRecord),
    RecordType.INTENT_COMPLETED: RecordContract(1, IntentCompletedRecord),
    RecordType.INTENT_ABANDONED: RecordContract(1, IntentAbandonedRecord),
    RecordType.INTENT_REOPENED: RecordContract(1, IntentReopenedRecord),
    RecordType.ATTEMPT_STARTED: RecordContract(1, AttemptStartedRecord),
    RecordType.ATTEMPT_CONCLUDED: RecordContract(1, AttemptConcludedRecord),
    RecordType.ATTEMPT_FAILED: RecordContract(1, AttemptFailedRecord),
    RecordType.ATTEMPT_CANCELLED: RecordContract(1, AttemptCancelledRecord),
    RecordType.ATTEMPT_TIMED_OUT: RecordContract(1, AttemptTimedOutRecord),
    RecordType.CLAIM_CREATED: RecordContract(1, ClaimCreatedRecord),
    RecordType.OBSERVATION_CREATED: RecordContract(1, ObservationCreatedRecord),
    RecordType.FACT_REJECTED: RecordContract(1, FactRejectedRecord),
    RecordType.CLEANUP_FAILED: RecordContract(1, CleanupFailedRecord),
    RecordType.OBJECTIVE_PARTIAL: RecordContract(1, ObjectivePartialRecord),
    RecordType.ARTIFACT_STORED: RecordContract(1, ArtifactStoredRecord),
    RecordType.NODE_CREATED: RecordContract(1, NodeCreatedRecord),
    RecordType.NODE_STATE_CHANGED: RecordContract(1, NodeStateChangedRecord),
    RecordType.EDGE_CREATED: RecordContract(1, EdgeCreatedRecord),
    RecordType.GOAL_MET: RecordContract(1, GoalMetRecord),
    RecordType.CONTEXT_TRUNCATED: RecordContract(1, ContextTruncatedRecord),
    RecordType.AGENT_EVENT: RecordContract(1, AgentEventRecord),
    RecordType.VERIFIER_STARTED: RecordContract(1, VerifierStartedRecord),
    RecordType.VERIFIER_COMPLETED: RecordContract(1, VerifierCompletedRecord),
    RecordType.CONTROL_ERROR: RecordContract(1, ControlErrorRecord),
    RecordType.BUDGET_EXCEEDED: RecordContract(1, BudgetExceededRecord),
    RecordType.BUDGET_REFUSED: RecordContract(1, BudgetRefusedRecord),
}


def record_types() -> list[str]:
    """The registered vocabulary in deterministic (sorted) order."""

    return sorted(RECORD_CONTRACTS)


def record_schema_version(typ: str) -> tuple[int, bool]:
    """``(version, ok)`` for a record type; ``(0, False)`` when unknown."""

    contract = RECORD_CONTRACTS.get(typ)
    if contract is None:
        return 0, False
    return contract.version, True
