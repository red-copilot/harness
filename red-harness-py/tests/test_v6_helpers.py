"""Shared fixtures for the v6 tests, ported from ``test_helpers_test.go``."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone

from red_harness.v6.event import (
    Event,
    EventFactCreated,
    EventIntentClaimed,
    EventIntentConcluded,
    EventIntentCreated,
    EventProjectCreated,
    FactCreatedPayload,
    HintWithdrawnPayload,
    IntentClaimedPayload,
    IntentConcludedPayload,
    IntentCreatedPayload,
    IntentReleasedPayload,
    IntentSupersededPayload,
    NewEvent,
    ProjectCompletedPayload,
    ProjectCreatedPayload,
    ProjectReopenedPayload,
    ProjectStatusPayload,
)
from red_harness.v6.projection import Projection, Replay
from red_harness.v6.sealed import NewRedactor, SealText
from red_harness.v6.types import (
    Fact,
    FactGoal,
    FactOrigin,
    FactFinding,
    NewPackRef,
    Project,
    Intent,
    IntentOpen,
    ProjectActive,
    Reference,
    Target,
)


def timestamp(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


class ChainFixture:
    def __init__(self) -> None:
        self.at = timestamp(1_800_000_000)
        self.redactor = NewRedactor("secret-value")
        self.pack = NewPackRef("pentest", "1")
        origin = Fact(
            id="f-origin",
            project_id="p-1",
            kind=FactOrigin,
            description=SealText(self.redactor, "authorized origin"),
            asserted_by="consumer",
            created_at=self.at,
        )
        goal = Fact(
            id="f-goal",
            project_id="p-1",
            kind=FactGoal,
            description=SealText(self.redactor, "goal condition"),
            asserted_by="consumer",
            created_at=self.at,
        )
        self.project = Project(
            id="p-1",
            origin_fact_id=origin.id,
            goal_fact_id=goal.id,
            pack=self.pack,
            target=Target(id="target-1", description=SealText(self.redactor, "authorized target")),
            status=ProjectActive,
            revision=1,
            created_at=self.at,
            updated_at=self.at,
        )
        event = must_event(
            "p-1",
            1,
            EventProjectCreated,
            self.at,
            "c-create",
            "consumer",
            ProjectCreatedPayload(project=self.project, origin_fact=origin, goal_fact=goal),
            self.pack.digest,
        )
        self.facts: dict[str, Fact] = {origin.id: origin, goal.id: goal}
        self.events: list[Event] = [event]

    def next_at(self) -> datetime:
        self.at = self.at + timedelta(seconds=1)
        return self.at

    def append(self, typ: str, command_id: str, actor: str, payload) -> Event:
        at = self.next_at()
        for kind in (
            ProjectStatusPayload,
            ProjectCompletedPayload,
            ProjectReopenedPayload,
            IntentReleasedPayload,
            IntentConcludedPayload,
            IntentSupersededPayload,
            HintWithdrawnPayload,
        ):
            if isinstance(payload, kind):
                payload.at = at
                break
        prev = self.events[-1].hash
        event = must_event("p-1", len(self.events) + 1, typ, at, command_id, actor, payload, prev)
        self.events.append(event)
        return event

    def add_finding(self, fact_id: str, description: str) -> Fact:
        at = self.next_at()
        fact = Fact(
            id=fact_id,
            project_id="p-1",
            kind=FactFinding,
            description=SealText(self.redactor, description),
            asserted_by="worker-1",
            created_at=at,
        )
        self.append(EventFactCreated, "c-" + fact_id, "worker-1", FactCreatedPayload(fact=fact))
        self.facts[fact_id] = fact
        return fact

    def add_intent(
        self,
        intent_id: str,
        from_refs: list[Reference],
        kind: str,
        action: str,
        to: Reference | None,
    ) -> Intent:
        return self.add_intent_with_priority(intent_id, from_refs, kind, action, to, 0)

    def add_intent_with_priority(
        self,
        intent_id: str,
        from_refs: list[Reference],
        kind: str,
        action: str,
        to: Reference | None,
        priority: int,
    ) -> Intent:
        intent = Intent(
            id=intent_id,
            project_id="p-1",
            from_=list(from_refs),
            to=to,
            kind=kind,
            action=action,
            priority=priority,
            state=IntentOpen,
            creator="consumer",
        )
        self.append(EventIntentCreated, "c-" + intent_id, "consumer", IntentCreatedPayload(intent=intent))
        return intent

    def claim_intent(self, intent_id: str, worker: str, token: str, fence: int) -> None:
        at = self.next_at()
        self.append(
            EventIntentClaimed,
            "c-claim-" + intent_id,
            worker,
            IntentClaimedPayload(
                intent_id=intent_id,
                worker_id=worker,
                lease_token=token,
                fence=fence,
                claimed_at=at,
                expires_at=at + timedelta(minutes=1),
            ),
        )

    def conclude_intent(self, intent_id: str, worker: str, token: str, fence: int, fact: Fact) -> None:
        at = self.next_at()
        self.append(
            EventIntentConcluded,
            "c-conclude-" + intent_id,
            worker,
            IntentConcludedPayload(
                intent_id=intent_id,
                worker_id=worker,
                lease_token=token,
                fence=fence,
                conclusion_facts=[fact],
                reason=SealText(self.redactor, "completed action"),
                at=at,
            ),
        )
        self.facts[fact.id] = fact


def must_event(
    project_id: str,
    seq: int,
    typ: str,
    at: datetime,
    command_id: str,
    actor: str,
    payload,
    prev: str,
) -> Event:
    return NewEvent(project_id, seq, typ, at, command_id, actor, payload, prev)


def must_replay(events: list[Event]) -> Projection:
    return Replay(events)
