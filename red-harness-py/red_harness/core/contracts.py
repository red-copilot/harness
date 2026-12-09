"""Session, descriptor and verifier request/result contracts."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

from .constants import CURRENT_SCHEMA_VERSION
from .errors import HarnessError
from .util import _blank
from .state import Usage, Verdict
from .board import Claim, Intent, IntentAttempt, Observation, ObservationProposal
from .facts import Artifact
from .policy import RunPolicy, normalize_run_policy, validate_run_policy
from .target import AgentDescriptor, TargetBinding, TargetSpec, Task

__all__ = [
    "Completion",
    "SessionStatus",
    "SessionResult",
    "ProvisionRequest",
    "RunDescriptor",
    "validate_descriptor",
    "Result",
    "VerifyRequest",
    "EvidenceArchiveRequest",
]


# --- completion and result (core/run.go) --------------------------------------
@dataclass
class Completion:
    """Authoritative progress signal returned by a Backend."""

    done: bool = False
    success: bool = False
    progress: int = 0
    total: int = 0
    score: float = 0.0
    message: str = ""
    metadata: dict[str, str] = field(default_factory=dict)

class SessionStatus:
    RUNNING = "running"
    SUCCEEDED = "succeeded"
    FAILED = "failed"
    CANCELLED = "cancelled"

@dataclass
class SessionResult:
    """Immutable terminal projection of one runtime session."""

    id: str
    status: str
    exit_code: int = 0
    usage: Usage = field(default_factory=Usage)
    error: str = ""

@dataclass
class ProvisionRequest:
    run_id: str
    task: Task
    target: TargetSpec
    metadata: dict[str, str] = field(default_factory=dict)

@dataclass
class RunDescriptor:
    """The serializable portion of a Run (Go ``RunDescriptor``)."""

    schema_version: int
    task: Task
    target: TargetSpec
    reasoner: AgentDescriptor
    executor: AgentDescriptor
    policy: RunPolicy = field(default_factory=RunPolicy)

def validate_descriptor(descriptor: RunDescriptor) -> None:
    """Reject descriptors from unknown schema generations (Go contract)."""
    if descriptor.schema_version != CURRENT_SCHEMA_VERSION:
        raise HarnessError(
            f"unsupported descriptor schema_version {descriptor.schema_version} "
            f"(want {CURRENT_SCHEMA_VERSION})"
        )
    if _blank(descriptor.task.id) or _blank(descriptor.task.objective):
        raise HarnessError("descriptor task id and objective are required")
    if _blank(descriptor.target.id):
        raise HarnessError("descriptor target id is required")
    if _blank(descriptor.reasoner.id):
        raise HarnessError("descriptor reasoner id is required")
    if _blank(descriptor.executor.id):
        raise HarnessError("descriptor executor id is required")
    validate_run_policy(normalize_run_policy(descriptor.policy))

@dataclass
class Result:
    """Immutable terminal snapshot returned after a Run terminates."""

    run_id: str
    phase: str
    outcome: str = ""
    verdict: Optional[Verdict] = None
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    intent_attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    sessions: list[SessionResult] = field(default_factory=list)
    usage: Usage = field(default_factory=Usage)
    error: str = ""
    started_at: Optional[datetime] = None
    finished_at: Optional[datetime] = None

@dataclass
class VerifyRequest:
    """Everything a verifier needs to judge one Run.

    ``claims`` is the board's claim set, so a verifier can return a per-claim
    level instead of one verdict-level number.
    """

    run_id: str
    task: Task
    target: TargetBinding
    evidence_dir: str
    claims: list[Claim] = field(default_factory=list)

@dataclass
class EvidenceArchiveRequest:
    """Bounded request to archive an attempt's evidence files."""

    now: datetime
    run_id: str
    intent_id: str
    attempt_id: str
    session_id: str
    workspace_dir: str
    target: TargetBinding
    observations: list[ObservationProposal]
    max_files: int
    max_file_bytes: int
    max_total_bytes: int
