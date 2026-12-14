"""Record vocabulary and resume normalisations.

The named record types and the two normalisation tokens a resumed Run writes.
Pure constants: no imports beyond the standard library.
"""

from __future__ import annotations

__all__ = [
    "NORMALIZE_ATTEMPTS_INTERRUPTED",
    "NORMALIZE_INTENTS_REOPENED",
    "RESUME_NORMALIZATIONS",
    "RecordType",
]


class RecordType:
    """The journal record vocabulary (Go ``RecordType``)."""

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


# Resume normalizations: a resumed Run has no executor attempt in flight, so
# running attempts become interrupted and claimed intents return to open.
NORMALIZE_ATTEMPTS_INTERRUPTED = "attempts.interrupted"
NORMALIZE_INTENTS_REOPENED = "intents.reopened"
RESUME_NORMALIZATIONS = [NORMALIZE_ATTEMPTS_INTERRUPTED, NORMALIZE_INTENTS_REOPENED]
