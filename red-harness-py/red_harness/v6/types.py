"""Pure v6 domain values, ported from ``core/v6/types.go``."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

from ..core import sha256_hex
from .errors import V6Error, ValidationError
from .sealed import (
    SealedJSON,
    SealedText,
    canonical_json,
    is_zero_time,
)

# SchemaVersion is the v6 event and protocol schema generation.
SchemaVersion = 1


class ProjectStatus:
    Active = "active"
    Stopped = "stopped"
    Completed = "completed"


ProjectActive = ProjectStatus.Active
ProjectStopped = ProjectStatus.Stopped
ProjectCompleted = ProjectStatus.Completed


class FactKind:
    Origin = "origin"
    Goal = "goal"
    Finding = "finding"
    Negative = "negative"
    ExternalFeedback = "external_feedback"
    Plan = "plan"
    GoalCandidate = "goal_candidate"


FactOrigin = FactKind.Origin
FactGoal = FactKind.Goal
FactFinding = FactKind.Finding
FactNegative = FactKind.Negative
FactExternalFeedback = FactKind.ExternalFeedback
FactPlan = FactKind.Plan
FactGoalCandidate = FactKind.GoalCandidate


class IntentKind:
    Bootstrap = "bootstrap"
    Reason = "reason"
    Explore = "explore"
    Complete = "complete"
    Correction = "correction"


IntentBootstrap = IntentKind.Bootstrap
IntentReason = IntentKind.Reason
IntentExplore = IntentKind.Explore
IntentComplete = IntentKind.Complete
IntentCorrection = IntentKind.Correction


class IntentState:
    Open = "open"
    Claimed = "claimed"
    Concluded = "concluded"
    Released = "released"
    Superseded = "superseded"


IntentOpen = IntentState.Open
IntentClaimed = IntentState.Claimed
IntentConcluded = IntentState.Concluded
IntentReleased = IntentState.Released
IntentSuperseded = IntentState.Superseded


MaxIntentRequeues = 3
MaxPlannerPriority = 10
MaxIntentSources = 32
MaxIntentActionBytes = 128
MaxPlannerRationaleBytes = 512
MaxOpenIntents = 64


class HintState:
    Active = "active"
    Withdrawn = "withdrawn"


HintActive = HintState.Active
HintWithdrawn = HintState.Withdrawn


class ReferenceKind:
    Fact = "fact"
    Intent = "intent"


ReferenceFact = ReferenceKind.Fact
ReferenceIntent = ReferenceKind.Intent


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


@dataclass
class Reference:
    kind: str = ""
    id: str = ""

    def Validate(self) -> None:  # noqa: N802 - mirrors the Go method
        if _blank(self.id):
            raise ValidationError("reference id is required")
        if self.kind not in (ReferenceFact, ReferenceIntent):
            raise ValidationError(f"unknown reference kind {self.kind!r}")

    def __hash__(self) -> int:
        return hash((self.kind, self.id))


@dataclass
class PackRef:
    id: str = ""
    version: str = ""
    digest: str = ""

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id) or _blank(self.version):
            raise ValidationError("pack id and version are required")
        expected = NewPackRef(self.id, self.version)
        if self.digest != expected.digest:
            raise ValidationError(
                f"pack digest {self.digest!r} does not match canonical digest {expected.digest!r}"
            )


def NewPackRef(id: str, version: str) -> PackRef:  # noqa: N802 - mirrors the Go constructor
    pack = PackRef(id=id.strip(), version=version.strip())
    if pack.id == "" or pack.version == "":
        raise ValidationError("pack id and version are required")
    data = canonical_json({"id": pack.id, "version": pack.version})
    pack.digest = "sha256:" + sha256_hex(data)
    return pack


@dataclass
class Target:
    id: str = ""
    description: SealedText = field(default_factory=SealedText)
    addresses: list[str] = field(default_factory=list, metadata={"omitempty": True})
    metadata: Optional[SealedJSON] = field(default=None, metadata={"omitempty": True})

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id):
            raise ValidationError("target id is required")
        if self.description.IsZero() or _blank(self.description.String()):
            raise ValidationError("target description is not sealed or empty")
        ValidateTargetAddresses(self.addresses)
        if self.metadata is not None:
            try:
                self.metadata.Validate()
            except ValidationError as err:
                raise ValidationError(f"target metadata: {err}") from err


@dataclass
class Project:
    id: str = ""
    origin_fact_id: str = ""
    goal_fact_id: str = ""
    pack: PackRef = field(default_factory=PackRef)
    target: Target = field(default_factory=Target)
    scope: Optional["ScopeManifest"] = field(default=None, metadata={"omitempty": True})
    status: str = ""
    completion_intent_id: str = field(default="", metadata={"omitempty": True})
    revision: int = 0
    reopen_count: int = 0
    created_at: Optional[datetime] = None
    updated_at: Optional[datetime] = None

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id):
            raise ValidationError("project id is required")
        if _blank(self.origin_fact_id) or _blank(self.goal_fact_id):
            raise ValidationError("project origin and goal fact ids are required")
        self.pack.Validate()
        self.target.Validate()
        if self.scope is not None:
            self.scope.Validate()
            try:
                self.scope.CheckTarget(self.target)
            except V6Error as err:
                raise ValidationError(f"project scope target: {err}") from err
        if not valid_project_status(self.status):
            raise ValidationError(f"unknown project status {self.status!r}")
        if self.status == ProjectCompleted and _blank(self.completion_intent_id):
            raise ValidationError("completed project requires completion intent")
        if self.status != ProjectCompleted and self.completion_intent_id != "":
            raise ValidationError("only a completed project may expose a completion intent")
        if self.revision == 0:
            raise ValidationError("project revision is required")
        if is_zero_time(self.created_at) or is_zero_time(self.updated_at):
            raise ValidationError("project timestamps are required")


@dataclass
class Fact:
    id: str = ""
    project_id: str = ""
    kind: str = ""
    description: SealedText = field(default_factory=SealedText)
    payload: Optional[SealedJSON] = field(default=None, metadata={"omitempty": True})
    evidence_refs: list[str] = field(default_factory=list, metadata={"omitempty": True})
    asserted_by: str = ""
    created_at: Optional[datetime] = None

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id) or _blank(self.project_id):
            raise ValidationError("fact id and project id are required")
        if _blank(self.kind):
            raise ValidationError("fact kind is required")
        if self.description.IsZero() or _blank(self.description.String()):
            raise ValidationError("fact description is not sealed or empty")
        if self.payload is not None:
            try:
                self.payload.Validate()
            except ValidationError as err:
                raise ValidationError(f"fact payload: {err}") from err
        seen: set[str] = set()
        for raw in self.evidence_refs:
            ref = raw.strip()
            if ref == "":
                raise ValidationError("fact evidence references must not be empty")
            if ref in seen:
                raise ValidationError(f"fact evidence reference {ref!r} is duplicated")
            seen.add(ref)
        if _blank(self.asserted_by):
            raise ValidationError("fact asserted_by is required")
        if is_zero_time(self.created_at):
            raise ValidationError("fact created_at is required")


@dataclass
class Intent:
    id: str = ""
    project_id: str = ""
    from_: list[Reference] = field(default_factory=list)
    to: Optional[Reference] = field(default=None, metadata={"omitempty": True})
    kind: str = ""
    action: str = ""
    priority: int = field(default=0, metadata={"omitempty": True})
    payload: Optional[SealedJSON] = field(default=None, metadata={"omitempty": True})
    state: str = ""
    creator: str = ""
    claimed_by: str = field(default="", metadata={"omitempty": True})
    lease_token: str = field(default="", metadata={"omitempty": True})
    fence: int = 0
    heartbeat_at: Optional[datetime] = field(default=None, metadata={"omitempty": True})
    expires_at: Optional[datetime] = field(default=None, metadata={"omitempty": True})
    concluded_at: Optional[datetime] = field(default=None, metadata={"omitempty": True})
    conclusion_fact_ids: list[str] = field(default_factory=list, metadata={"omitempty": True})
    reason: Optional[SealedText] = field(default=None, metadata={"omitempty": True})

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id) or _blank(self.project_id):
            raise ValidationError("intent id and project id are required")
        if len(self.from_) == 0:
            raise ValidationError("intent requires at least one source reference")
        seen: set[tuple[str, str]] = set()
        for ref in self.from_:
            try:
                ref.Validate()
            except ValidationError as err:
                raise ValidationError(f"intent source: {err}") from err
            key = (ref.kind, ref.id)
            if key in seen:
                raise ValidationError(f"intent source {ref.kind}:{ref.id} is duplicated")
            seen.add(key)
        if self.to is not None:
            try:
                self.to.Validate()
            except ValidationError as err:
                raise ValidationError(f"intent target: {err}") from err
        if _blank(self.kind) or _blank(self.action):
            raise ValidationError("intent kind and action are required")
        if self.priority < 0:
            raise ValidationError("intent priority must be non-negative")
        if self.payload is not None:
            try:
                self.payload.Validate()
            except ValidationError as err:
                raise ValidationError(f"intent payload: {err}") from err
        if _blank(self.creator):
            raise ValidationError("intent creator is required")
        if not valid_intent_state(self.state):
            raise ValidationError(f"unknown intent state {self.state!r}")
        if self.state == IntentOpen:
            if (
                self.claimed_by != ""
                or self.lease_token != ""
                or self.heartbeat_at is not None
                or self.expires_at is not None
                or self.concluded_at is not None
                or len(self.conclusion_fact_ids) > 0
            ):
                raise ValidationError("open intent cannot retain claim or conclusion data")
        elif self.state == IntentClaimed:
            if (
                self.claimed_by == ""
                or self.lease_token == ""
                or self.fence == 0
                or self.heartbeat_at is None
                or self.expires_at is None
            ):
                raise ValidationError("claimed intent requires worker, token, fence and lease timestamps")
            if self.expires_at < self.heartbeat_at:
                raise ValidationError("intent expiry precedes heartbeat")
            if self.concluded_at is not None or len(self.conclusion_fact_ids) > 0:
                raise ValidationError("claimed intent cannot retain conclusion data")
        elif self.state in (IntentConcluded, IntentSuperseded):
            if self.claimed_by == "" or self.lease_token == "" or self.fence == 0 or self.concluded_at is None:
                raise ValidationError("concluded intent requires claim metadata and conclusion time")
            if len(self.conclusion_fact_ids) == 0:
                raise ValidationError("concluded intent requires at least one conclusion fact")
        elif self.state == IntentReleased:
            if (
                self.reason is None
                or self.reason.IsZero()
                or _blank(self.reason.String())
            ):
                raise ValidationError("released intent requires a sealed reason")


@dataclass
class Hint:
    id: str = ""
    project_id: str = ""
    author: str = ""
    body: SealedText = field(default_factory=SealedText)
    state: str = ""
    created_at: Optional[datetime] = None
    withdrawn_at: Optional[datetime] = field(default=None, metadata={"omitempty": True})
    reason: Optional[SealedText] = field(default=None, metadata={"omitempty": True})

    def Validate(self) -> None:  # noqa: N802
        if _blank(self.id) or _blank(self.project_id):
            raise ValidationError("hint id and project id are required")
        if _blank(self.author):
            raise ValidationError("hint author is required")
        if self.body.IsZero() or _blank(self.body.String()):
            raise ValidationError("hint body is not sealed or empty")
        if is_zero_time(self.created_at):
            raise ValidationError("hint created_at is required")
        if self.state == HintActive:
            if self.withdrawn_at is not None or self.reason is not None:
                raise ValidationError("active hint cannot retain withdrawal data")
        elif self.state == HintWithdrawn:
            if (
                self.withdrawn_at is None
                or self.reason is None
                or self.reason.IsZero()
                or _blank(self.reason.String())
            ):
                raise ValidationError("withdrawn hint requires withdrawal time and reason")
        else:
            raise ValidationError(f"unknown hint state {self.state!r}")


def valid_project_status(status: str) -> bool:
    return status in (ProjectActive, ProjectStopped, ProjectCompleted)


def valid_intent_state(state: str) -> bool:
    return state in (
        IntentOpen,
        IntentClaimed,
        IntentConcluded,
        IntentReleased,
        IntentSuperseded,
    )


def valid_hint_state(state: str) -> bool:
    return state in (HintActive, HintWithdrawn)


def ValidateJSONValue(value: bytes) -> None:  # noqa: N802 - mirrors the Go function
    """Reject empty or malformed raw JSON."""
    if len(value) == 0:
        raise ValidationError("json value is empty")
    import json

    try:
        json.loads(value)
    except (json.JSONDecodeError, UnicodeError) as err:
        raise ValidationError("json value is invalid") from err


# Target address validation lives in types_scope in Go; re-export it here so
# ``Target.Validate`` and callers share one implementation. Imported last to
# keep ``types_scope`` free of a runtime dependency on this module.
from .types_scope import ScopeManifest, ValidateTargetAddresses  # noqa: E402,F401
