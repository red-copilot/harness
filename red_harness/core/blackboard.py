"""Blackboard contracts: planner/worker request containers.

Python port of ``core/types_blackboard.go``. Claim/Intent/fact records are
re-exported from the aggregate modules, which remain the single source of
truth; this module adds the planner/worker context: ``ObjectiveStatus``,
``ReasonRequest``, ``ExploreRequest``, ``ReasonStrategy``, ``ExploreStrategy``
and ``AttemptBudget``. ``Completion`` is re-exported from
:mod:`red_harness.core.contracts`.

Known field-name divergence: Go's ``IntentProposal.From`` / ``GoalCandidate.From``
(JSON key ``from``) are spelled ``from_ids`` in Python, matching the aggregate
modules.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Optional, Protocol

from .board import (
    AttemptReport,
    Claim,
    ClaimKind,
    ClaimProposal,
    GoalCandidate,
    GoalProof,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentProposal,
    IntentState,
    ObservationProposal,
    ReasonReport,
    validate_attempt_report,
    validate_claim,
    validate_intent,
    validate_intent_transition,
    validate_reason_report,
)
from .constants import MAX_FACT_VALUE_BYTES, MAX_PROPOSALS_CEILING
from .contracts import Completion
from .errors import FactProvenanceError
from .facts import (
    Fact,
    FactProposal,
    FactRejection,
    FactSource,
    Taint,
    materialize_facts,
    materialize_facts_lenient,
    validate_fact,
    validate_fact_proposal,
)
from .graph import Edge, Node
from .policy import RunPolicy
from .scope import ScopeManifest
from .target import TargetBinding, Task
from .util import dataclass_dict

__all__ = [
    # Re-exported from core (single source of truth).
    "AttemptReport",
    "Claim",
    "ClaimKind",
    "ClaimProposal",
    "Edge",
    "Fact",
    "GoalCandidate",
    "GoalProof",
    "Intent",
    "IntentAttempt",
    "IntentAttemptPhase",
    "IntentProposal",
    "IntentState",
    "Node",
    "ObservationProposal",
    "ReasonReport",
    "ScopeManifest",
    "Task",
    "TargetBinding",
    "RunPolicy",
    "validate_attempt_report",
    "validate_claim",
    "validate_intent",
    "validate_intent_transition",
    "validate_reason_report",
    "MAX_FACT_VALUE_BYTES",
    "MAX_PROPOSALS_CEILING",
    "FactProvenanceError",
    "FactProposal",
    "FactRejection",
    "FactSource",
    "Taint",
    "materialize_facts",
    "materialize_facts_lenient",
    "validate_fact",
    "validate_fact_proposal",
    # Ported by this module.
    "AttemptBudget",
    "Completion",
    "ExploreRequest",
    "ExploreStrategy",
    "ObjectiveStatus",
    "ReasonRequest",
    "ReasonStrategy",
]


@dataclass
class ObjectiveStatus:
    """How much of a multi-part objective is already accepted.

    Ported from ``ObjectiveStatus`` in ``core/types_blackboard.go``.
    """

    accepted: int = 0
    total: int = 0
    complete: bool = False


@dataclass
class AttemptBudget:
    """Bounds one Intent attempt (durations are seconds).

    Ported from ``AttemptBudget`` in ``core/types_policy.go``; it is only
    referenced here by :class:`ExploreRequest`.
    """

    max_tool_calls: int = 0
    max_wall_time: float = 0.0


@dataclass
class ReasonRequest:
    """The bounded Reason context (Go ``ReasonRequest``).

    ``policy`` mirrors the Go ``json:"-"`` field: it is carried for the
    strategy but excluded from the serialized projection by :meth:`to_dict`.
    """

    task: Task
    target: TargetBinding
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    facts: list[Fact] = field(default_factory=list)
    can_create_intent: bool = False
    scope: Optional[ScopeManifest] = None
    free_slots: int = 0
    proposal_limit: int = 0
    goals: list[Node] = field(default_factory=list)
    recent_failures: list[str] = field(default_factory=list)
    objective: Optional[ObjectiveStatus] = None
    board_revision: int = 0
    progress: Completion = field(default_factory=Completion)
    policy: Optional[RunPolicy] = field(default=None, repr=False, compare=False)
    nodes: list[Node] = field(default_factory=list)
    edges: list[Edge] = field(default_factory=list)
    # Intentest tactical priors. Advisory prompt context only: they are never
    # intents, never evidence, and carry no score or provenance metadata into
    # the prompt.
    predictions: list[Any] = field(default_factory=list)

    def to_dict(self) -> dict[str, Any]:
        """JSON-ready projection with Go ``omitempty`` semantics.

        ``policy`` is omitted because the Go field is tagged ``json:"-"``.
        ``predictions`` is prompt-only: its score, chain and matching stage must
        never be serialized beside the request.
        """
        data: dict[str, Any] = dataclass_dict(self)
        data.pop("policy", None)
        data.pop("predictions", None)
        return data


@dataclass
class ExploreRequest:
    """The bounded Explore context (Go ``ExploreRequest``)."""

    task: Task
    target: TargetBinding
    intent: Intent
    claims: list[Claim] = field(default_factory=list)
    budget: AttemptBudget = field(default_factory=AttemptBudget)
    workspace_dir: str = ""
    max_report_bytes: int = 0
    board_revision: int = 0
    nodes: list[Node] = field(default_factory=list)
    edges: list[Edge] = field(default_factory=list)
    #: Why the previous attempt on this Intent failed, newest last. A retry is
    #: only a retry if the executor can see what it is retrying around; without
    #: this the same report error is repeated until the attempt budget ends.
    recent_failures: list[str] = field(default_factory=list)

    def to_dict(self) -> dict[str, Any]:
        """JSON-ready projection with Go ``omitempty`` semantics."""
        data: dict[str, Any] = dataclass_dict(self)
        return data


class ReasonStrategy(Protocol):
    """Produces and parses one Reason turn (Go ``ReasonStrategy``).

    The Go methods return ``(value, error)``; Python strategies signal failure by
    raising :class:`red_harness.core.HarnessError` (or a subclass).
    """

    def prompt(self, request: ReasonRequest) -> str:
        ...

    def parse(self, request: ReasonRequest, result: Any) -> ReasonReport:
        ...


class ExploreStrategy(Protocol):
    """Produces execute/conclude prompts and parses Explore output.

    The Go methods return ``(value, error)``; Python strategies signal failure by
    raising :class:`red_harness.core.HarnessError` (or a subclass).
    """

    def execute_prompt(self, request: ExploreRequest) -> str:
        ...

    def conclude_prompt(self, request: ExploreRequest) -> str:
        ...

    def parse(self, request: ExploreRequest, result: Any) -> AttemptReport:
        ...
