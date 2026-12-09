"""Complete/reopen lifecycle tests, ported from ``core/v6/lifecycle_test.go``."""

from __future__ import annotations

import unittest
from datetime import timedelta

from red_harness.v6.errors import V6Error
from red_harness.v6.event import (
    EventFactCreated,
    EventIntentClaimed,
    EventIntentSuperseded,
    EventProjectCompleted,
    EventProjectReopened,
    EventProjectStopped,
    FactCreatedPayload,
    IntentClaimedPayload,
    IntentSupersededPayload,
    ProjectCompletedPayload,
    ProjectReopenedPayload,
    ProjectStatusPayload,
    VerifyProjectChain,
)
from red_harness.v6.projection import NewProjection
from red_harness.v6.sealed import SealText
from red_harness.v6.types import (
    Fact,
    FactExternalFeedback,
    FactFinding,
    Intent,
    IntentClaimed,
    IntentComplete,
    IntentCorrection,
    IntentExplore,
    IntentOpen,
    IntentSuperseded,
    ProjectActive,
    ProjectCompleted,
    Reference,
    ReferenceFact,
    ReferenceIntent,
)

from test_v6_helpers import ChainFixture, must_replay


class LifecycleTest(unittest.TestCase):
    def test_complete_reopen_lifecycle_replays_consistently(self) -> None:
        chain = ChainFixture()
        finding = chain.add_finding("f-finding", "service is exposed")

        goal = Reference(ReferenceFact, chain.project.goal_fact_id)
        completion = chain.add_intent(
            "i-complete",
            [Reference(ReferenceFact, finding.id)],
            IntentComplete,
            "complete",
            goal,
        )
        chain.claim_intent(completion.id, "server", "lease-complete", 1)
        proof = Fact(
            id="f-completion-proof",
            project_id=chain.project.id,
            kind=FactFinding,
            description=SealText(chain.redactor, "completion proof"),
            asserted_by="server",
            created_at=chain.at,
        )
        chain.conclude_intent(completion.id, "server", "lease-complete", 1, proof)
        chain.append(
            EventProjectCompleted,
            "c-complete",
            "consumer",
            ProjectCompletedPayload(
                completion_intent_id=completion.id,
                cited_facts=[finding.id],
                reason=SealText(chain.redactor, "goal condition satisfied"),
            ),
        )

        projection = must_replay(chain.events)
        self.assertEqual(projection.project.status, ProjectCompleted)
        self.assertEqual(projection.project.completion_intent_id, completion.id)

        feedback_at = chain.next_at()
        feedback = Fact(
            id="f-feedback",
            project_id=chain.project.id,
            kind=FactExternalFeedback,
            description=SealText(chain.redactor, "external correction"),
            asserted_by="consumer",
            created_at=feedback_at,
        )
        chain.append(EventFactCreated, "c-reopen", "consumer", FactCreatedPayload(fact=feedback))
        correction = chain.add_intent(
            "i-correction",
            [
                Reference(ReferenceFact, feedback.id),
                Reference(ReferenceIntent, completion.id),
            ],
            IntentCorrection,
            "correct",
            None,
        )
        chain.append(
            EventIntentSuperseded,
            "c-reopen",
            "consumer",
            IntentSupersededPayload(
                intent_id=completion.id,
                reason=SealText(chain.redactor, "external feedback superseded completion"),
            ),
        )
        chain.append(
            EventProjectReopened,
            "c-reopen",
            "consumer",
            ProjectReopenedPayload(
                feedback_fact=feedback.id,
                superseded_completion_intent=completion.id,
                correction_intent=correction.id,
                reason=SealText(chain.redactor, "consumer reopened search"),
            ),
        )

        VerifyProjectChain(chain.events)
        replayed = must_replay(chain.events)
        self.assertEqual(replayed.project.status, ProjectActive)
        self.assertEqual(replayed.project.reopen_count, 1)
        self.assertEqual(replayed.intents[completion.id].state, IntentSuperseded)
        self.assertEqual(replayed.intents[correction.id].state, IntentOpen)

        online = NewProjection()
        for index, event in enumerate(chain.events):
            try:
                online.Apply(event)
            except V6Error as err:  # pragma: no cover - failure detail
                self.fail(f"apply {index}: {err}")
        self.assertEqual(online.Digest(), replayed.Digest())

    def test_stop_bumps_inflight_fence(self) -> None:
        chain = ChainFixture()
        intent = chain.add_intent(
            "i-explore",
            [Reference(ReferenceFact, chain.project.origin_fact_id)],
            IntentExplore,
            "scan",
            None,
        )
        chain.claim_intent(intent.id, "worker-1", "lease-1", 1)
        chain.append(
            EventProjectStopped,
            "c-stop",
            "admin",
            ProjectStatusPayload(reason=SealText(chain.redactor, "operator stop")),
        )
        projection = must_replay(chain.events)
        stopped = projection.intents[intent.id]
        self.assertEqual(stopped.state, IntentClaimed)
        self.assertEqual(stopped.fence, 2)

    def test_project_completion_requires_matching_cited_facts(self) -> None:
        chain = ChainFixture()
        finding = chain.add_finding("f-finding", "finding")
        goal = Reference(ReferenceFact, chain.project.goal_fact_id)
        completion = chain.add_intent(
            "i-complete",
            [Reference(ReferenceFact, finding.id)],
            IntentComplete,
            "complete",
            goal,
        )
        chain.claim_intent(completion.id, "server", "lease", 1)
        proof = Fact(
            id="f-proof",
            project_id=chain.project.id,
            kind=FactFinding,
            description=SealText(chain.redactor, "proof"),
            asserted_by="server",
            created_at=chain.at,
        )
        chain.conclude_intent(completion.id, "server", "lease", 1, proof)
        bad = chain.append(
            EventProjectCompleted,
            "c-complete",
            "consumer",
            ProjectCompletedPayload(
                completion_intent_id=completion.id,
                cited_facts=[chain.project.goal_fact_id],
                reason=SealText(chain.redactor, "bad completion"),
            ),
        )
        projection = NewProjection()
        for event in chain.events[: len(chain.events) - 1]:
            projection.Apply(event)
        with self.assertRaises(V6Error):
            projection.Apply(bad)

    def test_heartbeat_renews_claimed_lease_without_changing_fence(self) -> None:
        chain = ChainFixture()
        intent = chain.add_intent(
            "i-explore",
            [Reference(ReferenceFact, chain.project.origin_fact_id)],
            IntentExplore,
            "scan",
            None,
        )
        chain.claim_intent(intent.id, "worker-1", "lease-1", 1)
        at = chain.next_at()
        new_expiry = at + timedelta(minutes=5)
        chain.append(
            EventIntentClaimed,
            "c-heartbeat",
            "worker-1",
            IntentClaimedPayload(
                intent_id=intent.id,
                worker_id="worker-1",
                lease_token="lease-1",
                fence=1,
                claimed_at=at,
                expires_at=new_expiry,
            ),
        )
        projection = must_replay(chain.events)
        claimed = projection.intents[intent.id]
        self.assertEqual(claimed.state, IntentClaimed)
        self.assertEqual(claimed.fence, 1)
        self.assertEqual(claimed.heartbeat_at, at)
        self.assertEqual(claimed.expires_at, new_expiry)

    def test_intent_priority_defaults_and_round_trips_through_events(self) -> None:
        chain = ChainFixture()
        from_refs = [Reference(ReferenceFact, chain.project.origin_fact_id)]
        zero = chain.add_intent("i-zero", from_refs, IntentExplore, "scan", None)
        prioritized = chain.add_intent_with_priority(
            "i-priority", from_refs, IntentExplore, "scan", None, 42
        )

        projection = must_replay(chain.events)
        self.assertEqual(projection.intents[zero.id].priority, 0)
        self.assertEqual(projection.intents[prioritized.id].priority, 42)

        bad = Intent(
            id="i-negative",
            project_id=prioritized.project_id,
            from_=prioritized.from_,
            kind=prioritized.kind,
            action=prioritized.action,
            priority=-1,
            state=IntentOpen,
            creator=prioritized.creator,
        )
        with self.assertRaises(V6Error):
            bad.Validate()


if __name__ == "__main__":
    unittest.main()
