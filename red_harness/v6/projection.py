"""Replayable projection of a v6 event chain, ported from
``core/v6/projection.go``.
"""

from __future__ import annotations

import copy
import json
from dataclasses import dataclass, field
from typing import Any

from ..core import sha256_hex
from .errors import ProjectionError, V6Error, ValidationError
from .event import (
    ComputeEventHash,
    Event,
    EventFactCreated,
    EventHintCreated,
    EventHintWithdrawn,
    EventIntentClaimed,
    EventIntentConcluded,
    EventIntentCreated,
    EventIntentReleased,
    EventIntentSuperseded,
    EventProjectCompleted,
    EventProjectCreated,
    EventProjectReopened,
    EventProjectResumed,
    EventProjectStagnated,
    EventProjectStopped,
    EventWorkerRegistered,
    FactCreatedPayload,
    HintCreatedPayload,
    HintWithdrawnPayload,
    IntentClaimedPayload,
    IntentConcludedPayload,
    IntentCreatedPayload,
    IntentReleasedPayload,
    IntentSupersededPayload,
    ProjectCompletedPayload,
    ProjectCreatedPayload,
    ProjectReopenedPayload,
    ProjectStatusPayload,
    VerifyProjectChain,
    WorkerRegisteredPayload,
)
from .sealed import SealedText, _utc, canonical_json, from_json
from .state import (
    ValidateHintTransition,
    ValidateIntentTransition,
    ValidateProjectEventTransition,
)
from .types import (
    Fact,
    FactExternalFeedback,
    FactGoal,
    FactOrigin,
    Hint,
    HintWithdrawn,
    Intent,
    IntentClaimed,
    IntentComplete,
    IntentConcluded,
    IntentCorrection,
    IntentOpen,
    IntentReleased,
    IntentSuperseded,
    Project,
    ProjectActive,
    ProjectCompleted,
    ProjectStopped,
    Reference,
    ReferenceFact,
    ReferenceIntent,
)


def _fail(message: str) -> ProjectionError:
    return ProjectionError(message)


def _decode_payload(event: Event, cls: type) -> Any:
    try:
        data = json.loads(event.payload)
    except (json.JSONDecodeError, UnicodeError) as err:
        raise _fail(f"decode {event.type} payload: {err}") from err
    try:
        return from_json(cls, data)
    except ValidationError as err:
        raise _fail(f"decode {event.type} payload: {err}") from err


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


@dataclass
class Projection:
    project: Project = field(default_factory=Project)
    has_project: bool = False
    facts: dict[str, Fact] = field(default_factory=dict)
    intents: dict[str, Intent] = field(default_factory=dict)
    hints: dict[str, Hint] = field(default_factory=dict)
    head_seq: int = 0
    head_hash: str = ""

    def Apply(self, event: Event) -> None:  # noqa: N802 - mirrors the Go method
        if self.facts is None or self.intents is None or self.hints is None:
            raise _fail("projection maps are uninitialized")
        event.Validate()
        computed = ComputeEventHash(event)
        if computed != event.hash:
            raise _fail(f"event hash does not match recomputed {computed}")

        if not self.has_project:
            if event.seq != 1:
                raise _fail(f"first project event has seq {event.seq}, want 1")
            if event.type != EventProjectCreated:
                raise _fail(f"first project event is {event.type!r}, want project.created")
        else:
            if event.project_id != self.project.id:
                raise _fail(
                    f"event project {event.project_id!r} does not match projection {self.project.id!r}"
                )
            if event.seq != self.head_seq + 1:
                raise _fail(f"event seq {event.seq} does not follow head {self.head_seq}")
            if event.prev_hash != self.head_hash:
                raise _fail(
                    f"event prev_hash {event.prev_hash} does not match head {self.head_hash}"
                )

        if event.type == EventProjectCreated:
            self._apply_project_created(event)
        elif event.type == EventFactCreated:
            self._apply_fact_created(event)
        elif event.type == EventIntentCreated:
            self._apply_intent_created(event)
        elif event.type == EventIntentClaimed:
            self._apply_intent_claimed(event)
        elif event.type == EventIntentReleased:
            self._apply_intent_released(event)
        elif event.type == EventIntentConcluded:
            self._apply_intent_concluded(event)
        elif event.type == EventIntentSuperseded:
            self._apply_intent_superseded(event)
        elif event.type == EventProjectCompleted:
            self._apply_project_completed(event)
        elif event.type == EventProjectReopened:
            self._apply_project_reopened(event)
        elif event.type in (EventProjectStopped, EventProjectResumed, EventProjectStagnated):
            self._apply_project_status(event)
        elif event.type == EventHintCreated:
            self._apply_hint_created(event)
        elif event.type == EventHintWithdrawn:
            self._apply_hint_withdrawn(event)
        elif event.type == EventWorkerRegistered:
            self._apply_worker_registered(event)
        else:
            raise _fail(f"unknown event type {event.type!r}")

        if self.has_project and event.type != EventProjectCreated:
            self.project.revision = event.seq
            self.project.updated_at = _utc(event.at)
        self.head_seq = event.seq
        self.head_hash = event.hash
        self.Validate()

    def _apply_project_created(self, event: Event) -> None:
        if self.has_project:
            raise _fail("project is already initialized")
        payload = _decode_payload(event, ProjectCreatedPayload)
        if payload.project.id != event.project_id:
            raise _fail(
                f"created project id {payload.project.id!r} does not match event project "
                f"{event.project_id!r}"
            )
        if payload.project.status != ProjectActive:
            raise _fail(f"created project status {payload.project.status!r} is not active")
        if payload.project.revision != event.seq:
            raise _fail(
                f"created project revision {payload.project.revision} does not match genesis seq {event.seq}"
            )
        if payload.origin_fact.kind != FactOrigin or payload.goal_fact.kind != FactGoal:
            raise _fail("project.created requires origin and goal facts")
        if (
            payload.origin_fact.id != payload.project.origin_fact_id
            or payload.goal_fact.id != payload.project.goal_fact_id
        ):
            raise _fail("project.created fact ids do not match project projection")
        if payload.project.pack.digest != event.prev_hash:
            raise _fail(
                f"genesis prev_hash {event.prev_hash} does not match pack digest "
                f"{payload.project.pack.digest}"
            )
        if payload.project.created_at != event.at:
            raise _fail("created project timestamp does not match genesis event")
        for fact in (payload.origin_fact, payload.goal_fact):
            try:
                fact.Validate()
            except V6Error as err:
                raise _fail(f"genesis {fact.kind} fact: {err}") from err
            if fact.project_id != payload.project.id:
                raise _fail(f"genesis fact {fact.id!r} belongs to {fact.project_id!r}")
            if fact.created_at > event.at:
                raise _fail(f"genesis fact {fact.id!r} was created after its event")
        if payload.origin_fact.id == payload.goal_fact.id:
            raise _fail("origin and goal facts must be distinct")
        payload.project.Validate()
        self.project = payload.project
        self.has_project = True
        self.facts[payload.origin_fact.id] = payload.origin_fact
        self.facts[payload.goal_fact.id] = payload.goal_fact

    def _apply_fact_created(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("facts.create requires initialized project")
        payload = _decode_payload(event, FactCreatedPayload)
        if self.project.status != ProjectActive and not (
            self.project.status == ProjectCompleted and payload.fact.kind == FactExternalFeedback
        ):
            raise _fail(
                f"facts.create requires active project or completed compensation feedback, "
                f"got {self.project.status!r}"
            )
        payload.fact.Validate()
        if payload.fact.project_id != event.project_id:
            raise _fail(
                f"fact project {payload.fact.project_id!r} does not match event project "
                f"{event.project_id!r}"
            )
        if payload.fact.id in self.facts:
            raise _fail(f"fact {payload.fact.id!r} already exists")
        if payload.fact.created_at > event.at:
            raise _fail(f"fact {payload.fact.id!r} was created after its event")
        self.facts[payload.fact.id] = payload.fact

    def _apply_intent_created(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("project is not initialized")
        payload = _decode_payload(event, IntentCreatedPayload)
        intent = payload.intent
        intent.Validate()
        if intent.project_id != event.project_id:
            raise _fail(
                f"intent project {intent.project_id!r} does not match event project "
                f"{event.project_id!r}"
            )
        if intent.id in self.intents:
            raise _fail(f"intent {intent.id!r} already exists")
        ValidateIntentTransition("", intent.state)
        if self.project.status == ProjectCompleted and intent.kind != IntentCorrection:
            raise _fail("completed project only accepts correction intents before reopen")
        if self.project.status == ProjectStopped:
            raise _fail("stopped project cannot create intents")
        for ref in intent.from_:
            try:
                self.require_reference(ref)
            except V6Error as err:
                raise _fail(f"intent source: {err}") from err
            if ref.kind == ReferenceIntent and intent.kind != IntentCorrection:
                raise _fail(f"intent kind {intent.kind!r} cannot reference another intent")
        if intent.to is not None:
            try:
                self.require_reference(intent.to)
            except V6Error as err:
                raise _fail(f"intent target: {err}") from err
        self.intents[intent.id] = intent

    def _apply_intent_claimed(self, event: Event) -> None:
        self.require_active_project("intents.claim")
        payload = _decode_payload(event, IntentClaimedPayload)
        intent = self.require_intent(payload.intent_id)
        if _blank(payload.worker_id) or _blank(payload.lease_token):
            raise _fail("claim requires worker and lease token")
        if (
            payload.claimed_at is None
            or payload.expires_at is None
            or not (payload.expires_at > payload.claimed_at)
        ):
            raise _fail("claim requires a positive lease interval")
        if payload.claimed_at > event.at:
            raise _fail("claim time is after its event")
        if intent.state == IntentClaimed:
            # claimed -> claimed is a heartbeat renewal: exact lease identity,
            # only the expiry moves forward.
            if (
                payload.worker_id != intent.claimed_by
                or payload.lease_token != intent.lease_token
                or payload.fence != intent.fence
            ):
                raise _fail("heartbeat claim identity does not match active lease")
            if intent.heartbeat_at is not None and payload.claimed_at < intent.heartbeat_at:
                raise _fail("heartbeat time precedes the prior heartbeat")
        else:
            ValidateIntentTransition(intent.state, IntentClaimed)
            if payload.fence <= intent.fence:
                raise _fail(
                    f"claim fence {payload.fence} must exceed prior fence {intent.fence}"
                )
            intent.state = IntentClaimed
            intent.claimed_by = payload.worker_id
            intent.lease_token = payload.lease_token
            intent.fence = payload.fence
            intent.concluded_at = None
            intent.conclusion_fact_ids = []
            intent.reason = None
        intent.heartbeat_at = _utc(payload.claimed_at)
        intent.expires_at = _utc(payload.expires_at)
        intent.Validate()
        self.intents[intent.id] = intent

    def _apply_intent_released(self, event: Event) -> None:
        self.require_active_project("intents.release")
        payload = _decode_payload(event, IntentReleasedPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("release timestamp does not match event")
        require_sealed_reason(payload.reason)
        intent = self.require_intent(payload.intent_id)
        prior = intent.state
        if payload.target == IntentOpen:
            if prior != IntentClaimed:
                raise _fail(f"requeue requires claimed intent, got {prior!r}")
            if (
                payload.worker_id != intent.claimed_by
                or payload.lease_token != intent.lease_token
                or payload.fence != intent.fence
            ):
                raise _fail("release claim identity does not match active lease")
            intent.state = IntentOpen
            intent.claimed_by = ""
            intent.lease_token = ""
            intent.heartbeat_at = None
            intent.expires_at = None
            intent.reason = payload.reason
        elif payload.target == IntentReleased:
            if prior not in (IntentOpen, IntentClaimed):
                raise _fail(f"abandon requires open or claimed intent, got {prior!r}")
            if prior == IntentClaimed:
                if (
                    payload.worker_id != intent.claimed_by
                    or payload.lease_token != intent.lease_token
                    or payload.fence != intent.fence
                ):
                    raise _fail("abandon claim identity does not match active lease")
            elif payload.worker_id != "" or payload.lease_token != "" or payload.fence != 0:
                raise _fail("abandoning an open intent must not carry a lease")
            intent.state = IntentReleased
            intent.heartbeat_at = None
            intent.expires_at = None
            intent.reason = payload.reason
        else:
            raise _fail(f"release target {payload.target!r} is invalid")
        intent.Validate()
        self.intents[intent.id] = intent

    def _apply_intent_concluded(self, event: Event) -> None:
        self.require_active_project("intents.conclude")
        payload = _decode_payload(event, IntentConcludedPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("conclusion timestamp does not match event")
        require_sealed_reason(payload.reason)
        intent = self.require_intent(payload.intent_id)
        ValidateIntentTransition(intent.state, IntentConcluded)
        if (
            payload.worker_id != intent.claimed_by
            or payload.lease_token != intent.lease_token
            or payload.fence != intent.fence
        ):
            raise _fail("conclusion claim identity does not match active lease")
        if len(payload.conclusion_facts) == 0:
            raise _fail("conclusion requires at least one fact")
        fact_ids: list[str] = []
        seen: set[str] = set()
        for fact in payload.conclusion_facts:
            fact.Validate()
            if fact.project_id != event.project_id:
                raise _fail(f"conclusion fact {fact.id!r} belongs to {fact.project_id!r}")
            if fact.id in self.facts:
                raise _fail(f"conclusion fact {fact.id!r} already exists")
            if fact.id in seen:
                raise _fail(f"conclusion fact {fact.id!r} is duplicated")
            if fact.created_at > event.at:
                raise _fail(f"conclusion fact {fact.id!r} was created after its event")
            seen.add(fact.id)
            fact_ids.append(fact.id)
        for fact in payload.conclusion_facts:
            self.facts[fact.id] = fact
        intent.state = IntentConcluded
        intent.concluded_at = _utc(payload.at)
        intent.conclusion_fact_ids = fact_ids
        intent.reason = payload.reason
        intent.heartbeat_at = None
        intent.expires_at = None
        intent.Validate()
        self.intents[intent.id] = intent

    def _apply_intent_superseded(self, event: Event) -> None:
        if not self.has_project or self.project.status != ProjectCompleted:
            raise _fail("intent supersede requires a completed project")
        payload = _decode_payload(event, IntentSupersededPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("supersede timestamp does not match event")
        require_sealed_reason(payload.reason)
        intent = self.require_intent(payload.intent_id)
        ValidateIntentTransition(intent.state, IntentSuperseded)
        intent.state = IntentSuperseded
        intent.reason = payload.reason
        intent.Validate()
        self.intents[intent.id] = intent

    def _apply_project_completed(self, event: Event) -> None:
        self.require_active_project("projects.complete")
        payload = _decode_payload(event, ProjectCompletedPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("completion timestamp does not match event")
        require_sealed_reason(payload.reason)
        if _blank(payload.completion_intent_id) or len(payload.cited_facts) == 0:
            raise _fail("completion requires intent and cited facts")
        intent = self.require_intent(payload.completion_intent_id)
        if (
            intent.kind != IntentComplete
            or intent.action != "complete"
            or intent.state != IntentConcluded
        ):
            raise _fail("completion intent must be a concluded complete action")
        if (
            intent.to is None
            or intent.to.kind != ReferenceFact
            or intent.to.id != self.project.goal_fact_id
        ):
            raise _fail("completion intent target must be the project goal fact")
        cited = list(payload.cited_facts)
        if has_duplicate_strings(cited):
            raise _fail("completion cited facts contain duplicates")
        for fact_id in cited:
            if fact_id not in self.facts:
                raise _fail(f"completion cites missing fact {fact_id!r}")
        from_facts: list[str] = []
        for ref in intent.from_:
            if ref.kind != ReferenceFact:
                raise _fail(f"completion intent source {ref.kind}:{ref.id} is not a fact")
            from_facts.append(ref.id)
        if not same_string_set(cited, from_facts):
            raise _fail("completion cited facts do not match completion intent sources")
        self.project.status = ProjectCompleted
        self.project.completion_intent_id = intent.id
        self.project.Validate()

    def _apply_project_reopened(self, event: Event) -> None:
        if not self.has_project or self.project.status != ProjectCompleted:
            raise _fail("project.reopened requires completed project")
        payload = _decode_payload(event, ProjectReopenedPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("reopen timestamp does not match event")
        require_sealed_reason(payload.reason)
        feedback = self.require_fact(payload.feedback_fact)
        if feedback.kind != FactExternalFeedback:
            raise _fail(
                f"reopen feedback fact kind is {feedback.kind!r}, want external_feedback"
            )
        old = self.require_intent(payload.superseded_completion_intent)
        if old.id != self.project.completion_intent_id:
            raise _fail(
                f"reopened intent {old.id!r} is not current completion intent "
                f"{self.project.completion_intent_id!r}"
            )
        if old.state not in (IntentConcluded, IntentSuperseded):
            raise _fail(f"completion intent state {old.state!r} cannot be superseded")
        correction = self.require_intent(payload.correction_intent)
        if correction.kind != IntentCorrection or correction.state != IntentOpen:
            raise _fail("reopen correction intent must be open and kind correction")
        if not has_reference(correction.from_, Reference(ReferenceFact, feedback.id)) or not has_reference(
            correction.from_, Reference(ReferenceIntent, old.id)
        ):
            raise _fail(
                "correction intent must reference feedback fact and superseded completion intent"
            )
        old.state = IntentSuperseded
        old.reason = payload.reason
        old.Validate()
        self.intents[old.id] = old
        self.project.status = ProjectActive
        self.project.completion_intent_id = ""
        self.project.reopen_count += 1
        self.project.Validate()

    def _apply_project_status(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("project is not initialized")
        payload = _decode_payload(event, ProjectStatusPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("project status timestamp does not match event")
        require_sealed_reason(payload.reason)
        prior = self.project.status
        if event.type == EventProjectStopped:
            ValidateProjectEventTransition(prior, ProjectStopped, event.type)
            self.project.status = ProjectStopped
            self.project.completion_intent_id = ""
            for intent_id, intent in list(self.intents.items()):
                if intent.state == IntentClaimed:
                    intent.fence += 1
                    self.intents[intent_id] = intent
        elif event.type == EventProjectResumed:
            ValidateProjectEventTransition(prior, ProjectActive, event.type)
            self.project.status = ProjectActive
            for intent_id, intent in list(self.intents.items()):
                if intent.state == IntentClaimed:
                    intent.fence += 1
                    self.intents[intent_id] = intent
        elif event.type == EventProjectStagnated:
            if prior != ProjectActive:
                raise _fail(f"project.stagnated requires active project, got {prior!r}")
        else:
            raise _fail(f"event {event.type!r} is not a project status event")
        self.project.Validate()

    def _apply_hint_created(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("project is not initialized")
        payload = _decode_payload(event, HintCreatedPayload)
        hint = payload.hint
        hint.Validate()
        if hint.project_id != event.project_id:
            raise _fail(
                f"hint project {hint.project_id!r} does not match event project {event.project_id!r}"
            )
        if hint.id in self.hints:
            raise _fail(f"hint {hint.id!r} already exists")
        ValidateHintTransition("", hint.state)
        if hint.created_at > event.at:
            raise _fail(f"hint {hint.id!r} was created after its event")
        self.hints[hint.id] = hint

    def _apply_hint_withdrawn(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("project is not initialized")
        payload = _decode_payload(event, HintWithdrawnPayload)
        if payload.at is None or payload.at != event.at:
            raise _fail("hint withdrawal timestamp does not match event")
        require_sealed_reason(payload.reason)
        hint = self.require_hint(payload.hint_id)
        ValidateHintTransition(hint.state, HintWithdrawn)
        hint.state = HintWithdrawn
        hint.withdrawn_at = _utc(payload.at)
        hint.reason = payload.reason
        hint.Validate()
        self.hints[hint.id] = hint

    def _apply_worker_registered(self, event: Event) -> None:
        if not self.has_project:
            raise _fail("project is not initialized")
        payload = _decode_payload(event, WorkerRegisteredPayload)
        if _blank(payload.worker_id) or _blank(payload.kind):
            raise _fail("worker registration requires id and kind")

    def Validate(self) -> None:  # noqa: N802 - mirrors the Go method
        if not self.has_project:
            if (
                len(self.facts) != 0
                or len(self.intents) != 0
                or len(self.hints) != 0
                or self.head_seq != 0
                or self.head_hash != ""
            ):
                raise _fail("empty projection contains data")
            return
        self.project.Validate()
        if self.head_seq == 0 or not _valid_chain_hash(self.head_hash):
            raise _fail("projection head is missing")
        for fact_id, fact in self.facts.items():
            if fact_id != fact.id:
                raise _fail(f"fact map key {fact_id!r} does not match id {fact.id!r}")
            fact.Validate()
            if fact.project_id != self.project.id:
                raise _fail(f"fact {fact_id!r} belongs to foreign project {fact.project_id!r}")
        if self.project.origin_fact_id not in self.facts:
            raise _fail("project origin fact is missing")
        if self.project.goal_fact_id not in self.facts:
            raise _fail("project goal fact is missing")
        if self.project.status == ProjectCompleted:
            completion = self.intents.get(self.project.completion_intent_id)
            if completion is None or completion.state not in (IntentConcluded, IntentSuperseded):
                # Superseded is a transient replay state inside the atomic reopen
                # command, before project.reopened returns the Project to active.
                raise _fail("completed project completion intent is missing or not concluded")
        for intent_id, intent in self.intents.items():
            if intent_id != intent.id:
                raise _fail(f"intent map key {intent_id!r} does not match id {intent.id!r}")
            intent.Validate()
            if intent.project_id != self.project.id:
                raise _fail(f"intent {intent_id!r} belongs to foreign project {intent.project_id!r}")
            for ref in intent.from_:
                try:
                    self.require_reference(ref)
                except V6Error as err:
                    raise _fail(f"intent {intent_id!r}: {err}") from err
            if intent.to is not None:
                try:
                    self.require_reference(intent.to)
                except V6Error as err:
                    raise _fail(f"intent {intent_id!r}: {err}") from err
            for fact_id in intent.conclusion_fact_ids:
                if fact_id not in self.facts:
                    raise _fail(
                        f"intent {intent_id!r} references missing conclusion fact {fact_id!r}"
                    )
        for hint_id, hint in self.hints.items():
            if hint_id != hint.id:
                raise _fail(f"hint map key {hint_id!r} does not match id {hint.id!r}")
            hint.Validate()
            if hint.project_id != self.project.id:
                raise _fail(f"hint {hint_id!r} belongs to foreign project {hint.project_id!r}")

    def Digest(self) -> str:  # noqa: N802
        self.Validate()
        return "sha256:" + sha256_hex(canonical_json(self))

    def FactIDs(self) -> list[str]:  # noqa: N802
        return sorted(self.facts)

    def IntentIDs(self) -> list[str]:  # noqa: N802
        return sorted(self.intents)

    def HintIDs(self) -> list[str]:  # noqa: N802
        return sorted(self.hints)

    # -- helpers ---------------------------------------------------------------

    def require_active_project(self, operation: str) -> None:
        if not self.has_project:
            raise _fail(f"{operation} requires initialized project")
        if self.project.status != ProjectActive:
            raise _fail(f"{operation} requires active project, got {self.project.status!r}")

    def require_fact(self, fact_id: str) -> Fact:
        fact = self.facts.get(fact_id)
        if fact is None:
            raise _fail(f"fact {fact_id!r} not found")
        return copy.deepcopy(fact)

    def require_intent(self, intent_id: str) -> Intent:
        intent = self.intents.get(intent_id)
        if intent is None:
            raise _fail(f"intent {intent_id!r} not found")
        return copy.deepcopy(intent)

    def require_hint(self, hint_id: str) -> Hint:
        hint = self.hints.get(hint_id)
        if hint is None:
            raise _fail(f"hint {hint_id!r} not found")
        return copy.deepcopy(hint)

    def require_reference(self, ref: Reference) -> None:
        ref.Validate()
        if ref.kind == ReferenceFact:
            self.require_fact(ref.id)
        elif ref.kind == ReferenceIntent:
            self.require_intent(ref.id)
        else:
            raise _fail(f"unknown reference kind {ref.kind!r}")


def NewProjection() -> Projection:  # noqa: N802 - mirrors the Go constructor
    return Projection(facts={}, intents={}, hints={})


def Replay(events: list[Event]) -> Projection:  # noqa: N802
    VerifyProjectChain(events)
    projection = NewProjection()
    for event in events:
        try:
            projection.Apply(event)
        except V6Error as err:
            raise ProjectionError(
                f"apply event seq {event.seq} ({event.type}): {err}"
            ) from err
    return projection


def require_sealed_reason(reason: SealedText) -> None:
    if reason is None or reason.IsZero() or _blank(reason.String()):
        raise _fail("sealed reason is required")


def has_reference(refs: list[Reference], want: Reference) -> bool:
    return any(ref == want for ref in refs)


def has_duplicate_strings(values: list[str]) -> bool:
    seen: set[str] = set()
    for value in values:
        if value in seen:
            return True
        seen.add(value)
    return False


def same_string_set(left: list[str], right: list[str]) -> bool:
    return len(left) == len(right) and sorted(left) == sorted(right)


def _valid_chain_hash(value: str) -> bool:
    from .event import ValidChainHash

    return ValidChainHash(value)
