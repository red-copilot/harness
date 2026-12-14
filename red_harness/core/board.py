"""Claim/Intent/Attempt/Observation records and report validation."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

from .errors import HarnessError
from .facts import Artifact, Fact, FactProposal
from .util import _blank

__all__ = [
    "ClaimKind",
    "IntentState",
    "IntentAttemptPhase",
    "IntentClass",
    "Claim",
    "validate_claim",
    "IntentAttempt",
    "Observation",
    "validate_observation",
    "Intent",
    "validate_intent_transition",
    "validate_intent",
    "ClaimProposal",
    "ObservationProposal",
    "AttemptReport",
    "IntentProposal",
    "GoalCandidate",
    "GoalProof",
    "ReasonReport",
    "validate_reason_report",
    "validate_attempt_report",
]


# --- claims and intents -------------------------------------------------------
class ClaimKind:
    ORIGIN = "origin"
    GOAL = "goal"
    FINDING = "finding"
    NEGATIVE = "negative"

    @staticmethod
    def requires_evidence(kind: str) -> bool:
        return kind in (ClaimKind.FINDING, ClaimKind.NEGATIVE)

class IntentState:
    """Intent lifecycle (Intentest FSM: CREATED/CLAIMED/CONCLUDED/COMPLETED).

    ``open`` is CREATED, ``claimed`` is CLAIMED, ``concluded`` is CONCLUDED and
    ``completed`` is COMPLETED. Only ``completed`` is the goal-driven terminal
    state; ``abandoned`` stays the failure terminal.
    """

    OPEN = "open"
    CLAIMED = "claimed"
    CONCLUDED = "concluded"
    COMPLETED = "completed"
    ABANDONED = "abandoned"

class IntentAttemptPhase:
    RUNNING = "running"
    CONCLUDED = "concluded"
    FAILED = "failed"
    CANCELLED = "cancelled"
    TIMED_OUT = "timed_out"
    INTERRUPTED = "interrupted"

class IntentClass:
    INFO = "info"
    EXPLOIT = "exploit"
    DESTRUCTIVE = "destructive"

    @staticmethod
    def valid(value: str) -> bool:
        return value in (IntentClass.INFO, IntentClass.EXPLOIT, IntentClass.DESTRUCTIVE)

@dataclass
class Claim:
    id: str
    run_id: str
    task_id: str
    kind: str
    description: str
    source_intent_id: str = ""
    observation_ids: list[str] = field(default_factory=list)
    artifact_ids: list[str] = field(default_factory=list)
    created_at: Optional[datetime] = None

def validate_claim(claim: Claim) -> None:
    if _blank(claim.id):
        raise HarnessError("claim id is required")
    if _blank(claim.run_id):
        raise HarnessError("claim run_id is required")
    if _blank(claim.task_id):
        raise HarnessError("claim task_id is required")
    if _blank(claim.description):
        raise HarnessError("claim description is required")
    if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
        return
    if ClaimKind.requires_evidence(claim.kind):
        if not claim.observation_ids:
            raise HarnessError(f"{claim.kind} claim requires observations")
        return
    raise HarnessError(f"unknown claim kind {claim.kind!r}")

@dataclass
class IntentAttempt:
    id: str
    run_id: str
    intent_id: str
    session_id: str
    phase: str
    started_at: datetime
    conclusion: str = ""
    finished_at: Optional[datetime] = None
    error: str = ""

    def validate(self) -> None:
        if _blank(self.id) or _blank(self.run_id) or _blank(self.intent_id) or _blank(self.session_id):
            raise HarnessError("attempt id, run_id, intent_id and session_id are required")
        if self.phase not in (
            IntentAttemptPhase.RUNNING,
            IntentAttemptPhase.CONCLUDED,
            IntentAttemptPhase.FAILED,
            IntentAttemptPhase.CANCELLED,
            IntentAttemptPhase.TIMED_OUT,
            IntentAttemptPhase.INTERRUPTED,
        ):
            raise HarnessError(f"unknown attempt phase {self.phase!r}")

@dataclass
class Observation:
    id: str
    run_id: str
    intent_id: str
    attempt_id: str
    kind: str
    summary: str
    target: str
    evidence: list[Artifact]
    created_at: datetime
    facts: list[Fact] = field(default_factory=list)

def validate_observation(observation: Observation) -> None:
    if (
        _blank(observation.id)
        or _blank(observation.run_id)
        or _blank(observation.intent_id)
        or _blank(observation.attempt_id)
        or _blank(observation.kind)
        or _blank(observation.target)
    ):
        raise HarnessError(
            "observation id, run_id, intent_id, attempt_id, kind and target are required"
        )
    if not observation.evidence:
        raise HarnessError(f"observation {observation.id!r} requires evidence")

@dataclass
class Intent:
    id: str
    run_id: str
    from_claim_ids: list[str]
    description: str
    state: str
    class_: str = ""
    target: str = ""
    executor_id: str = ""
    attempt_ids: list[str] = field(default_factory=list)
    result_claim_id: str = ""
    created_at: Optional[datetime] = None
    claimed_at: Optional[datetime] = None
    concluded_at: Optional[datetime] = None
    error: str = ""

def validate_intent_transition(from_state: str, to_state: str) -> None:
    if from_state == "":
        if to_state == IntentState.OPEN:
            return
    elif from_state == IntentState.OPEN:
        if to_state in (IntentState.CLAIMED, IntentState.COMPLETED, IntentState.ABANDONED):
            return
    elif from_state == IntentState.CLAIMED:
        if to_state in (
            IntentState.OPEN,
            IntentState.CONCLUDED,
            IntentState.COMPLETED,
            IntentState.ABANDONED,
        ):
            return
    elif from_state == IntentState.CONCLUDED:
        # Goal hit: the Run stops scheduling and unfinished work is completed.
        if to_state == IntentState.COMPLETED:
            return
        raise HarnessError(f"intent state {from_state!r} is terminal")
    elif from_state in (IntentState.COMPLETED, IntentState.ABANDONED):
        raise HarnessError(f"intent state {from_state!r} is terminal")
    else:
        raise HarnessError(f"unknown intent state {from_state!r}")
    raise HarnessError(f"invalid intent transition {from_state!r} -> {to_state!r}")

def validate_intent(intent: Intent) -> None:
    if _blank(intent.id) or _blank(intent.run_id):
        raise HarnessError("intent id and run_id are required")
    if not intent.from_claim_ids or _blank(intent.description):
        raise HarnessError("intent requires source claims and description")
    if intent.class_ and not IntentClass.valid(intent.class_):
        raise HarnessError(
            f"intent class {intent.class_!r} is unknown; use info, exploit or destructive"
        )
    if intent.state not in (
        IntentState.OPEN,
        IntentState.CLAIMED,
        IntentState.CONCLUDED,
        IntentState.COMPLETED,
        IntentState.ABANDONED,
    ):
        raise HarnessError(f"unknown intent state {intent.state!r}")
    if intent.state == IntentState.CONCLUDED and _blank(intent.result_claim_id):
        raise HarnessError("concluded intent requires result claim")

@dataclass
class ClaimProposal:
    kind: str
    description: str
    observation_refs: list[str] = field(default_factory=list)

@dataclass
class ObservationProposal:
    local_id: str
    kind: str = ""
    summary: str = ""
    target: str = ""
    evidence_files: list[str] = field(default_factory=list)
    facts: list["FactProposal"] = field(default_factory=list)

@dataclass
class AttemptReport:
    intent_id: str
    phase: str
    claim: Optional[ClaimProposal] = None
    observations: list[ObservationProposal] = field(default_factory=list)
    error: str = ""

@dataclass
class IntentProposal:
    from_ids: list[str]
    description: str
    class_: str = ""
    target: str = ""

@dataclass
class GoalCandidate:
    from_ids: list[str]
    description: str

@dataclass
class GoalProof:
    goal_id: str
    evidence_id: str
    reason: str = ""

@dataclass
class ReasonReport:
    board_revision: int = 0
    intents: list[IntentProposal] = field(default_factory=list)
    proofs: list[GoalProof] = field(default_factory=list)
    goal_candidate: Optional[GoalCandidate] = None

def validate_reason_report(report: ReasonReport, can_create_intent: bool, free_slots: int) -> None:
    if free_slots < 0:
        raise HarnessError(f"free executor slots {free_slots} is invalid")
    if report.intents and not can_create_intent:
        raise HarnessError("reason proposed an intent while the slots are occupied")
    if len(report.intents) > free_slots:
        raise HarnessError(
            f"reason proposed {len(report.intents)} intents for {free_slots} free slots"
        )
    if report.intents and report.goal_candidate is not None:
        raise HarnessError("reason cannot propose intents and a goal candidate together")
    if report.intents and report.proofs:
        raise HarnessError("reason cannot propose intents and prove goals together")
    for index, intent in enumerate(report.intents):
        if not intent.from_ids or _blank(intent.description):
            raise HarnessError(f"intent {index} requires from claims and description")
    if report.goal_candidate is not None and (
        not report.goal_candidate.from_ids or _blank(report.goal_candidate.description)
    ):
        raise HarnessError("goal candidate requires from claims and description")
    if report.goal_candidate is not None and report.proofs:
        raise HarnessError("reason cannot prove goals and request a goal candidate together")
    for index, proof in enumerate(report.proofs):
        if _blank(proof.goal_id) or _blank(proof.evidence_id):
            raise HarnessError(f"proof {index} requires a goal id and an evidence id")

def validate_attempt_report(report: AttemptReport) -> None:
    if _blank(report.intent_id):
        raise HarnessError("explore report intent_id is required")
    if report.phase not in (IntentAttemptPhase.CONCLUDED, IntentAttemptPhase.FAILED):
        raise HarnessError(f"explore report phase {report.phase!r} is invalid")
    if report.claim is None:
        if report.phase == IntentAttemptPhase.FAILED or not _blank(report.error):
            return
        raise HarnessError("concluded explore report requires a claim")
    local_ids: set[str] = set()
    for index, observation in enumerate(report.observations):
        local_id = observation.local_id.strip()
        if not local_id:
            raise HarnessError(f"observation {index} local_id is required")
        if local_id in local_ids:
            raise HarnessError(f"observation local_id {local_id!r} is duplicated")
        local_ids.add(local_id)
    if ClaimKind.requires_evidence(report.claim.kind):
        if not report.claim.observation_refs:
            raise HarnessError(f"{report.claim.kind} claim requires observation refs")
        seen: set[str] = set()
        for ref in report.claim.observation_refs:
            if ref not in local_ids:
                raise HarnessError(f"{report.claim.kind} claim references unknown observation {ref!r}")
            if ref in seen:
                raise HarnessError(f"{report.claim.kind} claim observation ref {ref!r} is duplicated")
            seen.add(ref)
    else:
        raise HarnessError(f"explore claim kind {report.claim.kind!r} is not allowed")
    if _blank(report.claim.description):
        raise HarnessError("explore claim description is required")
