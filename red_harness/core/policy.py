"""RunPolicy and the nested policy defaults/validation."""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from typing import Optional

from .constants import MAX_CONCURRENT_ATTEMPTS_CEILING, MAX_PROPOSALS_CEILING
from .errors import HarnessError
from .state import VerificationLevel

__all__ = [
    "Budget",
    "ExplorationPolicy",
    "ContextPolicy",
    "EvidencePolicy",
    "ScopePolicy",
    "VerificationPolicy",
    "RunPolicy",
    "default_run_policy",
    "normalize_run_policy",
    "validate_run_policy",
]


# --- policy -------------------------------------------------------------------
@dataclass
class Budget:
    wall_time: float = 0.0
    max_tokens: int = 0
    #: Upper bound for one model call. Zero means "not declared", in which case
    #: the controller cannot pre-charge a dispatch and only the post-hoc
    #: ``max_tokens`` check applies. A non-zero value turns the budget into a
    #: pre-dispatch refusal: no call is sent when the remainder cannot cover it.
    max_tokens_per_call: int = 0
    max_model_calls: int = 0
    max_tool_calls: int = 0
    max_cost_usd: float = 0.0

@dataclass
class ExplorationPolicy:
    max_total_intents: int = 0
    max_attempts_per_intent: int = 0
    max_tool_calls_per_attempt: int = 0
    max_wall_time_per_attempt: float = 0.0
    max_concurrent_attempts: int = 0
    max_proposals: int = 0
    stop_signal_file: str = ""
    hint_file: str = ""
    conclude_timeout: float = 0.0
    stagnation_rounds: int = 0
    max_reasoner_tool_calls: int = 0
    max_reasoner_wall_time: float = 0.0
    max_reasoner_failures: int = 0
    planner_heartbeat: float = 0.0
    settle_grace: float = 0.0
    max_authority_observe_failures: int = 0
    engine_poll_interval: float = 0.0
    drain_timeout: float = 0.0
    abort_timeout: float = 0.0

@dataclass
class ContextPolicy:
    max_board_items: int = 0
    max_board_bytes: int = 0
    max_claim_bytes: int = 0
    max_intent_bytes: int = 0
    max_assistant_bytes: int = 0

@dataclass
class EvidencePolicy:
    max_report_bytes: int = 0
    max_evidence_files_per_attempt: int = 0
    max_artifact_bytes: int = 0
    max_attempt_artifact_bytes: int = 0

@dataclass
class ScopePolicy:
    required: bool = False

@dataclass
class VerificationPolicy:
    min_level_for_success: int = 0

@dataclass
class RunPolicy:
    budget: Budget = field(default_factory=Budget)
    exploration: ExplorationPolicy = field(default_factory=ExplorationPolicy)
    context: ContextPolicy = field(default_factory=ContextPolicy)
    evidence: EvidencePolicy = field(default_factory=EvidencePolicy)
    scope: Optional[ScopePolicy] = None
    verification: Optional[VerificationPolicy] = None

    def scope_required(self) -> bool:
        return self.scope is not None and self.scope.required

    def min_level_for_success(self) -> int:
        if self.verification is None:
            return VerificationLevel.NONE
        return self.verification.min_level_for_success

def default_run_policy() -> RunPolicy:
    return RunPolicy(
        exploration=ExplorationPolicy(
            max_total_intents=20,
            max_attempts_per_intent=3,
            max_tool_calls_per_attempt=20,
            max_wall_time_per_attempt=10 * 60,
            max_concurrent_attempts=1,
            conclude_timeout=90,
            stagnation_rounds=3,
            max_reasoner_tool_calls=4,
            max_reasoner_wall_time=2 * 60,
            max_reasoner_failures=3,
            max_authority_observe_failures=3,
            planner_heartbeat=90,
            settle_grace=20,
            engine_poll_interval=0.020,
            drain_timeout=3,
            abort_timeout=5,
        ),
        context=ContextPolicy(
            max_board_items=64,
            max_board_bytes=64 << 10,
            max_claim_bytes=2 << 10,
            max_intent_bytes=2 << 10,
            max_assistant_bytes=1 << 20,
        ),
        evidence=EvidencePolicy(
            max_report_bytes=1 << 20,
            max_evidence_files_per_attempt=16,
            max_artifact_bytes=10 << 20,
            max_attempt_artifact_bytes=50 << 20,
        ),
    )

def normalize_run_policy(policy: RunPolicy) -> RunPolicy:
    """Fill only zero values. Negatives stay visible so validation can reject them.

    ``max_proposals`` is the frontier off-switch, not an unset value, so it is
    never filled.
    """
    defaults = default_run_policy()
    exploration = policy.exploration
    default_exploration = defaults.exploration
    for name in (
        "max_total_intents",
        "max_attempts_per_intent",
        "max_tool_calls_per_attempt",
        "max_wall_time_per_attempt",
        "max_concurrent_attempts",
        "conclude_timeout",
        "stagnation_rounds",
        "max_reasoner_tool_calls",
        "max_reasoner_wall_time",
        "max_reasoner_failures",
        "max_authority_observe_failures",
        "planner_heartbeat",
        "settle_grace",
        "engine_poll_interval",
        "drain_timeout",
        "abort_timeout",
    ):
        if getattr(exploration, name) == 0:
            setattr(exploration, name, getattr(default_exploration, name))
    context = policy.context
    default_context = defaults.context
    for name in (
        "max_board_items",
        "max_board_bytes",
        "max_claim_bytes",
        "max_intent_bytes",
        "max_assistant_bytes",
    ):
        if getattr(context, name) == 0:
            setattr(context, name, getattr(default_context, name))
    evidence = policy.evidence
    default_evidence = defaults.evidence
    for name in (
        "max_report_bytes",
        "max_evidence_files_per_attempt",
        "max_artifact_bytes",
        "max_attempt_artifact_bytes",
    ):
        if getattr(evidence, name) == 0:
            setattr(evidence, name, getattr(default_evidence, name))
    return policy

def validate_run_policy(policy: RunPolicy) -> None:
    limits = {
        "max_total_intents": policy.exploration.max_total_intents,
        "max_attempts_per_intent": policy.exploration.max_attempts_per_intent,
        "max_tool_calls_per_attempt": policy.exploration.max_tool_calls_per_attempt,
        "stagnation_rounds": policy.exploration.stagnation_rounds,
        "max_reasoner_tool_calls": policy.exploration.max_reasoner_tool_calls,
        "max_reasoner_failures": policy.exploration.max_reasoner_failures,
        "max_authority_observe_failures": policy.exploration.max_authority_observe_failures,
        "max_concurrent_attempts": policy.exploration.max_concurrent_attempts,
        "max_proposals": policy.exploration.max_proposals,
        "max_board_items": policy.context.max_board_items,
        "max_board_bytes": policy.context.max_board_bytes,
        "max_claim_bytes": policy.context.max_claim_bytes,
        "max_intent_bytes": policy.context.max_intent_bytes,
        "max_assistant_bytes": policy.context.max_assistant_bytes,
        "max_report_bytes": policy.evidence.max_report_bytes,
        "max_evidence_files_per_attempt": policy.evidence.max_evidence_files_per_attempt,
        "max_artifact_bytes": policy.evidence.max_artifact_bytes,
        "max_attempt_artifact_bytes": policy.evidence.max_attempt_artifact_bytes,
        "max_tokens": policy.budget.max_tokens,
        "max_tokens_per_call": policy.budget.max_tokens_per_call,
        "max_model_calls": policy.budget.max_model_calls,
        "max_tool_calls": policy.budget.max_tool_calls,
    }
    for name, value in limits.items():
        if value < 0:
            raise HarnessError(f"{name} must not be negative")
    if policy.exploration.max_concurrent_attempts > MAX_CONCURRENT_ATTEMPTS_CEILING:
        raise HarnessError(
            f"max_concurrent_attempts {policy.exploration.max_concurrent_attempts} "
            f"exceeds the ceiling of {MAX_CONCURRENT_ATTEMPTS_CEILING}"
        )
    if policy.exploration.max_proposals > MAX_PROPOSALS_CEILING:
        raise HarnessError(
            f"max_proposals {policy.exploration.max_proposals} exceeds the ceiling of {MAX_PROPOSALS_CEILING}"
        )
    if policy.exploration.max_concurrent_attempts == 0:
        raise HarnessError("max_concurrent_attempts must be at least 1")
    durations = (
        policy.exploration.max_wall_time_per_attempt,
        policy.exploration.max_reasoner_wall_time,
        policy.exploration.conclude_timeout,
        policy.exploration.planner_heartbeat,
        policy.exploration.settle_grace,
        policy.budget.wall_time,
        policy.exploration.engine_poll_interval,
        policy.exploration.drain_timeout,
        policy.exploration.abort_timeout,
    )
    float_budgets = {
        "budget.wall_time": policy.budget.wall_time,
        "budget.max_cost_usd": policy.budget.max_cost_usd,
    }
    float_budgets.update(
        {
            f"exploration.{name}": value
            for name, value in (
                ("max_wall_time_per_attempt", policy.exploration.max_wall_time_per_attempt),
                ("max_reasoner_wall_time", policy.exploration.max_reasoner_wall_time),
                ("conclude_timeout", policy.exploration.conclude_timeout),
                ("planner_heartbeat", policy.exploration.planner_heartbeat),
                ("settle_grace", policy.exploration.settle_grace),
                ("engine_poll_interval", policy.exploration.engine_poll_interval),
                ("drain_timeout", policy.exploration.drain_timeout),
                ("abort_timeout", policy.exploration.abort_timeout),
            )
        }
    )
    for name, amount in float_budgets.items():
        if not math.isfinite(amount):
            raise HarnessError(f"{name} must be finite")
    if any(value < 0 for value in durations):
        raise HarnessError("durations must not be negative")
    if policy.budget.max_cost_usd < 0:
        raise HarnessError("max_cost_usd must not be negative")
    if policy.verification is not None and not VerificationLevel.valid(
        policy.verification.min_level_for_success
    ):
        raise HarnessError(
            f"verification min_level_for_success {policy.verification.min_level_for_success} "
            "is invalid (want 0..4)"
        )
