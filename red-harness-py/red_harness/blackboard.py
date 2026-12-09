"""Blackboard contracts: the Claim/Intent records and the planner/worker context.

Python port of ``core/types_blackboard.go`` (with the ``core/types_facts.go``
surface checked against :mod:`red_harness.core`).

Relationship to :mod:`red_harness.core`
---------------------------------------

``core.py`` already carries faithful Python equivalents for most of the
blackboard and fact surface, so this module does **not** redefine them. It
imports and re-exports them so ``red_harness.blackboard`` is the authoritative
pairing for the Go file while ``core.py`` remains the single source of truth:

* Claim / Intent types and validators:
  ``ClaimKind``, ``Claim``, ``validate_claim``, ``IntentState``, ``Intent``,
  ``validate_intent_transition``, ``validate_intent``, ``IntentAttemptPhase``,
  ``IntentAttempt``, ``ClaimProposal``, ``AttemptReport``,
  ``validate_attempt_report``, ``ObservationProposal``, ``IntentProposal``,
  ``GoalCandidate``, ``GoalProof``, ``ReasonReport``,
  ``validate_reason_report``.
* Facts (``core/types_facts.go``): ``MAX_FACT_VALUE_BYTES``,
  ``FactProvenanceError``, ``Taint``, ``FactSource``, ``Fact``,
  ``FactProposal``, ``FactRejection``, ``validate_fact``,
  ``validate_fact_proposal``, ``materialize_facts``,
  ``materialize_facts_lenient``. Limits, taint fail-closed default, rejection
  reasons and the lenient/strict materialization split all already match the Go
  source, so nothing is duplicated here.

What ``core.py`` did not cover, and this module adds:

* ``ObjectiveStatus`` (the verified completion state exposed to the planner),
* ``ReasonRequest`` (the bounded Reason context),
* ``ExploreRequest`` (the bounded Explore context),
* ``ReasonStrategy`` and ``ExploreStrategy`` (the Go interfaces, as
  ``typing.Protocol``).

Two dependencies referenced only by the request structs are also absent from
``core.py`` and are ported here from their Go homes:

* ``Completion`` — from ``core/run.go``,
* ``AttemptBudget`` — from ``core/types_policy.go``.

The request structs are pure container types: the Go source declares no
validator for them, so none is added here. ``ReasonRequest.policy`` mirrors the
Go ``Policy RunPolicy \\`json:"-"\\``` field: it is never part of the JSON
projection, and ``to_dict`` drops it explicitly.

Known field-name divergence (pre-existing in ``core.py``, not introduced here):
Go's ``IntentProposal.From`` / ``GoalCandidate.From`` (JSON key ``from``) are
spelled ``from_ids`` in Python. Callers that canonicalize those structs must map
the key themselves; this module does not silently "fix" it.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Optional, Protocol

from red_harness.core import (
    # Claims and intents (core/types_blackboard.go)
    AttemptReport,
    Claim,
    ClaimKind,
    ClaimProposal,
    Edge,
    Fact,
    GoalCandidate,
    GoalProof,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentProposal,
    IntentState,
    Node,
    ObservationProposal,
    ReasonReport,
    RunPolicy,
    ScopeManifest,
    Task,
    TargetBinding,
    dataclass_dict,
    validate_attempt_report,
    validate_claim,
    validate_intent,
    validate_intent_transition,
    validate_reason_report,
    # Facts (core/types_facts.go)
    MAX_FACT_VALUE_BYTES,
    MAX_PROPOSALS_CEILING,
    FactProvenanceError,
    FactProposal,
    FactRejection,
    FactSource,
    Taint,
    materialize_facts,
    materialize_facts_lenient,
    validate_fact,
    validate_fact_proposal,
)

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
class Completion:
    """Authoritative progress signal returned by a backend.

    Ported from ``Completion`` in ``core/run.go``; it is only referenced here by
    :class:`ReasonRequest`.
    """

    done: bool = False
    success: bool = False
    progress: int = 0
    total: int = 0
    score: float = 0.0
    message: str = ""
    metadata: dict[str, str] = field(default_factory=dict)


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
        data = dataclass_dict(self)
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

    def to_dict(self) -> dict[str, Any]:
        """JSON-ready projection with Go ``omitempty`` semantics."""
        return dataclass_dict(self)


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
