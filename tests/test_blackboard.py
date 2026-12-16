"""Blackboard contract tests ported from core/types_blackboard_test.go and
core/types_facts_test.go, plus coverage for the request/strategy types that
core.py did not previously expose."""

import unittest

from red_harness import blackboard
from red_harness.core import (
    Artifact,
    AttemptReport,
    Claim,
    ClaimKind,
    ClaimProposal,
    ExplorationPolicy,
    Fact,
    FactProposal,
    FactProvenanceError,
    GoalCandidate,
    HarnessError,
    IntentAttemptPhase,
    IntentProposal,
    IntentState,
    ObservationProposal,
    ReasonReport,
    RunPolicy,
    Taint,
    TargetBinding,
    Task,
    canonical_json,
    default_run_policy,
    validate_run_policy,
)


class ClaimEvidenceTests(unittest.TestCase):
    def test_finding_claim_requires_observation(self):
        claim = Claim(
            id="claim-1",
            run_id="run-1",
            task_id="task-1",
            kind=ClaimKind.FINDING,
            description="found an exposed service",
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_claim(claim)
        claim.observation_ids = ["observation-1"]
        blackboard.validate_claim(claim)

    def test_negative_claim_requires_observation(self):
        claim = Claim(
            id="claim-1",
            run_id="run-1",
            task_id="task-1",
            kind=ClaimKind.NEGATIVE,
            description="nothing found",
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_claim(claim)
        claim.observation_ids = ["observation-1"]
        blackboard.validate_claim(claim)


class ReasonReportValidationTests(unittest.TestCase):
    def test_cannot_exceed_free_slots(self):
        report = ReasonReport(
            intents=[
                IntentProposal(["claim-origin"], "first"),
                IntentProposal(["claim-origin"], "second"),
            ]
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, True, 1)
        report.intents = report.intents[:1]
        blackboard.validate_reason_report(report, True, 1)
        blackboard.validate_reason_report(report, True, 3)
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, False, 1)

    def test_admits_up_to_free_slots(self):
        report = ReasonReport(
            intents=[
                IntentProposal(["claim-1"], "one"),
                IntentProposal(["claim-1"], "two"),
                IntentProposal(["claim-1"], "three"),
            ]
        )
        blackboard.validate_reason_report(report, True, 3)
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, True, 2)
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, True, -1)

    def test_rejects_intents_and_goal_candidate_together(self):
        report = ReasonReport(
            intents=[IntentProposal(["claim-1"], "explore")],
            goal_candidate=GoalCandidate(["claim-1"], "goal"),
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, True, 1)

    def test_goal_candidate_and_proofs_are_exclusive(self):
        report = ReasonReport(
            proofs=[blackboard.GoalProof("goal-1", "evidence-1")],
            goal_candidate=GoalCandidate(["claim-1"], "goal"),
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_reason_report(report, True, 0)


class IntentTransitionTests(unittest.TestCase):
    def test_intent_transitions(self):
        valid = [
            ("", IntentState.OPEN),
            (IntentState.OPEN, IntentState.CLAIMED),
            (IntentState.CLAIMED, IntentState.OPEN),
            (IntentState.CLAIMED, IntentState.CONCLUDED),
            (IntentState.CLAIMED, IntentState.ABANDONED),
        ]
        for from_state, to_state in valid:
            blackboard.validate_intent_transition(from_state, to_state)

        invalid = [
            (IntentState.CONCLUDED, IntentState.CLAIMED),
            (IntentState.ABANDONED, IntentState.OPEN),
            (IntentState.OPEN, IntentState.CONCLUDED),
        ]
        for from_state, to_state in invalid:
            with self.assertRaises(HarnessError):
                blackboard.validate_intent_transition(from_state, to_state)


class AttemptReportValidationTests(unittest.TestCase):
    def test_only_produces_finding_or_negative(self):
        base = AttemptReport(intent_id="intent-1", phase=IntentAttemptPhase.CONCLUDED)

        for kind in (ClaimKind.ORIGIN, ClaimKind.GOAL, ""):
            report = AttemptReport(
                intent_id=base.intent_id,
                phase=base.phase,
                claim=ClaimProposal(kind, "result"),
            )
            with self.assertRaises(HarnessError):
                blackboard.validate_attempt_report(report)

        base.claim = ClaimProposal(ClaimKind.FINDING, "result")
        with self.assertRaises(HarnessError):
            blackboard.validate_attempt_report(base)

        base.claim.observation_refs = ["obs-1"]
        base.observations = [ObservationProposal("obs-1", kind="test", summary="observed")]
        blackboard.validate_attempt_report(base)

        base.claim.observation_refs = ["missing"]
        with self.assertRaises(HarnessError):
            blackboard.validate_attempt_report(base)

        base.claim.observation_refs = ["obs-1"]
        base.observations.append(base.observations[0])
        with self.assertRaises(HarnessError):
            blackboard.validate_attempt_report(base)

        base.observations = base.observations[:1]
        base.claim = ClaimProposal(ClaimKind.NEGATIVE, "nothing found")
        with self.assertRaises(HarnessError):
            blackboard.validate_attempt_report(base)

        base.claim.observation_refs = ["obs-1"]
        blackboard.validate_attempt_report(base)

    def test_failed_report_without_claim_is_allowed(self):
        blackboard.validate_attempt_report(
            AttemptReport(intent_id="intent-1", phase=IntentAttemptPhase.FAILED, error="boom")
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_attempt_report(
                AttemptReport(intent_id="intent-1", phase=IntentAttemptPhase.CONCLUDED)
            )


class PolicyDefaultsTests(unittest.TestCase):
    def test_blackboard_policy_defaults(self):
        policy = default_run_policy().exploration
        self.assertGreater(policy.max_authority_observe_failures, 0)
        self.assertGreater(policy.max_total_intents, 0)
        self.assertGreater(policy.max_attempts_per_intent, 0)
        self.assertGreater(policy.conclude_timeout, 0)
        self.assertGreater(policy.engine_poll_interval, 0)
        self.assertGreater(policy.drain_timeout, 0)
        self.assertGreater(policy.abort_timeout, 0)
        self.assertEqual(policy.max_proposals, 0)

        for knob in ("engine_poll_interval", "drain_timeout", "abort_timeout"):
            with self.subTest(knob=knob):
                with self.assertRaises(HarnessError):
                    validate_run_policy(
                        RunPolicy(exploration=ExplorationPolicy(**{knob: -1.0}))
                    )

    def test_max_proposals_ceiling(self):
        policy = default_run_policy()
        policy.exploration.max_proposals = -1
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)
        policy.exploration.max_proposals = blackboard.MAX_PROPOSALS_CEILING + 1
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)
        policy.exploration.max_proposals = blackboard.MAX_PROPOSALS_CEILING
        validate_run_policy(policy)
        encoded = canonical_json(default_run_policy())
        self.assertNotIn(b"max_proposals", encoded)


def _fact_fixture() -> Fact:
    return Fact(
        kind="endpoint",
        subject="http://127.0.0.1:8080/login",
        predicate="method",
        value="POST",
        confidence=0.99,
        taint=Taint.CLEAN,
        source=blackboard.FactSource.OBSERVATION,
        observation_id="attempt-1:obs:obs-1",
        artifact_ids=["sha-1"],
    )


class ValidateFactTests(unittest.TestCase):
    def test_validate_fact(self):
        blackboard.validate_fact(_fact_fixture())

        cases = {
            "no kind": lambda f: setattr(f, "kind", ""),
            "no subject": lambda f: setattr(f, "subject", " "),
            "no predicate": lambda f: setattr(f, "predicate", ""),
            "no value": lambda f: setattr(f, "value", ""),
            "oversized value": lambda f: setattr(
                f, "value", "a" * (blackboard.MAX_FACT_VALUE_BYTES + 1)
            ),
            "bad confidence": lambda f: setattr(f, "confidence", 1.5),
            "unknown taint": lambda f: setattr(f, "taint", "trusted"),
            "wrong source": lambda f: setattr(f, "source", "memory"),
            "no observation": lambda f: setattr(f, "observation_id", ""),
            "no artifacts": lambda f: setattr(f, "artifact_ids", []),
            "partial graph edge": lambda f: setattr(f, "edge_source", "app"),
        }
        for name, mutate in cases.items():
            with self.subTest(case=name):
                fact = _fact_fixture()
                mutate(fact)
                with self.assertRaises(HarnessError):
                    blackboard.validate_fact(fact)

    def test_proposal_requires_evidence_files(self):
        with self.assertRaises(FactProvenanceError):
            blackboard.validate_fact_proposal(FactProposal("k", "s", "p", "v"))

    def test_graph_edge_proposal_requires_all_fields(self):
        proposal = FactProposal(
            "endpoint", "app", "surface", "/login",
            evidence_files=["probe/login.txt"], edge_source="app",
        )
        with self.assertRaises(HarnessError):
            blackboard.validate_fact_proposal(proposal)

    def test_optional_graph_edge_fields_keep_legacy_encoding(self):
        encoded = canonical_json(_fact_fixture())
        self.assertNotIn(b"edge_source", encoded)
        self.assertNotIn(b"edge_relation", encoded)
        self.assertNotIn(b"edge_target", encoded)

    def test_taint_defaults_to_untrusted(self):
        self.assertEqual(Taint.effective(""), Taint.UNTRUSTED)
        self.assertEqual(Taint.effective(Taint.CLEAN), Taint.CLEAN)


class MaterializeFactsTests(unittest.TestCase):
    def test_materialize(self):
        files = ["probe/login.txt", "probe/headers.txt"]
        artifacts = [Artifact("sha-a"), Artifact("sha-b")]
        proposals = [
            FactProposal(
                "endpoint",
                "http://127.0.0.1:8080/login",
                "method",
                "POST",
                taint=Taint.CLEAN,
                evidence_files=["probe/login.txt"],
                edge_source="app",
                edge_relation="exposes",
                edge_target="login",
            )
        ]
        facts = blackboard.materialize_facts(proposals, "attempt-1:obs:obs-1", files, artifacts)
        self.assertEqual(len(facts), 1)
        fact = facts[0]
        self.assertEqual(fact.source, blackboard.FactSource.OBSERVATION)
        self.assertEqual(fact.observation_id, "attempt-1:obs:obs-1")
        self.assertEqual(fact.artifact_ids, ["sha-a"])
        self.assertEqual((fact.edge_source, fact.edge_relation, fact.edge_target), ("app", "exposes", "login"))

        # A proposal without an explicit taint must land as untrusted.
        untainted = [
            FactProposal("page", "s", "p", "v", evidence_files=["probe/headers.txt"])
        ]
        facts = blackboard.materialize_facts(untainted, "obs", files, artifacts)
        self.assertEqual(facts[0].taint, Taint.UNTRUSTED)

    def test_materialize_strips_leading_dot_slash(self):
        facts = blackboard.materialize_facts(
            [FactProposal("k", "s", "p", "v", evidence_files=["./probe/login.txt"])],
            "obs",
            ["probe/login.txt"],
            [Artifact("sha-a")],
        )
        self.assertEqual(facts[0].artifact_ids, ["sha-a"])

    def test_rejects_borrowed_provenance(self):
        files = ["probe/login.txt"]
        artifacts = [Artifact("sha-a")]
        cases = {
            "no evidence files": [FactProposal("page", "s", "p", "v")],
            "file of another observation": [
                FactProposal("page", "s", "p", "v", evidence_files=["probe/other.txt"])
            ],
        }
        for name, proposals in cases.items():
            with self.subTest(case=name):
                with self.assertRaises(FactProvenanceError):
                    blackboard.materialize_facts(proposals, "obs", files, artifacts)

        # No proposals is a no-op even when the archive is misaligned.
        self.assertEqual(
            blackboard.materialize_facts(
                [], "obs", files, [Artifact("a"), Artifact("b")]
            ),
            [],
        )
        with self.assertRaises(FactProvenanceError):
            blackboard.materialize_facts(
                [FactProposal("k", "s", "p", "v", evidence_files=["probe/login.txt"])],
                "obs",
                files,
                [Artifact("a"), Artifact("b")],
            )

    def test_lenient_keeps_the_good_ones(self):
        artifacts = [Artifact("art-1")]
        proposals = [
            FactProposal(
                "endpoint", "s", "method", "POST", taint=Taint.CLEAN,
                evidence_files=["evidence.txt"],
            ),
            FactProposal(
                "endpoint", "s", "status", "200", taint=Taint.CLEAN,
                evidence_files=["missing.txt"],
            ),
        ]
        facts, rejected = blackboard.materialize_facts_lenient(
            proposals, "obs-1", "attempt:obs:obs-1", ["evidence.txt"], artifacts
        )
        self.assertEqual([f.predicate for f in facts], ["method"])
        self.assertEqual(len(rejected), 1)
        self.assertEqual(rejected[0].index, 1)
        self.assertIn("missing.txt", rejected[0].reason)
        self.assertEqual(rejected[0].observation, "obs-1")

        # The strict form still refuses the whole set.
        with self.assertRaises(FactProvenanceError):
            blackboard.materialize_facts(
                proposals, "attempt:obs:obs-1", ["evidence.txt"], artifacts
            )

    def test_lenient_still_fails_structurally(self):
        proposals = [
            FactProposal(
                "endpoint", "s", "p", "v", taint=Taint.CLEAN, evidence_files=["e"]
            )
        ]
        with self.assertRaises(FactProvenanceError):
            blackboard.materialize_facts_lenient(
                proposals, "obs-1", "", ["e"], [Artifact("a")]
            )
        with self.assertRaises(FactProvenanceError):
            blackboard.materialize_facts_lenient(
                proposals, "obs-1", "attempt:obs:obs-1", ["e"], []
            )


class RequestTypeTests(unittest.TestCase):
    def _request(self) -> blackboard.ReasonRequest:
        return blackboard.ReasonRequest(
            task=Task("task-1", "objective"),
            target=TargetBinding("target-1"),
            policy=default_run_policy(),
        )

    def test_objective_status_defaults(self):
        status = blackboard.ObjectiveStatus()
        self.assertEqual((status.accepted, status.total), (0, 0))
        self.assertFalse(status.complete)
        self.assertEqual(
            blackboard.ObjectiveStatus(1, 2, False),
            blackboard.ObjectiveStatus(accepted=1, total=2, complete=False),
        )

    def test_completion_defaults(self):
        completion = blackboard.Completion()
        self.assertEqual(completion.metadata, {})
        self.assertFalse(completion.done)

    def test_attempt_budget_defaults(self):
        budget = blackboard.AttemptBudget()
        self.assertEqual(budget.max_tool_calls, 0)
        self.assertEqual(budget.max_wall_time, 0.0)

    def test_reason_request_projection_drops_policy(self):
        request = self._request()
        request.free_slots = 2
        request.recent_failures = ["timed out"]
        data = request.to_dict()
        self.assertNotIn("policy", data)
        self.assertEqual(data["free_slots"], 2)
        self.assertEqual(data["recent_failures"], ["timed out"])
        self.assertEqual(data["task"]["id"], "task-1")

    def test_explore_request_projection(self):
        request = blackboard.ExploreRequest(
            task=Task("task-1", "objective"),
            target=TargetBinding("target-1"),
            intent=blackboard.Intent("i", "r", ["c"], "do", IntentState.OPEN),
            workspace_dir="/tmp/ws",
            max_report_bytes=1024,
        )
        data = request.to_dict()
        self.assertEqual(data["workspace_dir"], "/tmp/ws")
        self.assertEqual(data["max_report_bytes"], 1024)
        self.assertEqual(data["intent"]["id"], "i")

    def test_strategies_are_protocols(self):
        self.assertTrue(hasattr(blackboard.ReasonStrategy, "prompt"))
        self.assertTrue(hasattr(blackboard.ReasonStrategy, "parse"))
        self.assertTrue(hasattr(blackboard.ExploreStrategy, "execute_prompt"))
        self.assertTrue(hasattr(blackboard.ExploreStrategy, "conclude_prompt"))
        self.assertTrue(hasattr(blackboard.ExploreStrategy, "parse"))

    def test_reexports_are_the_core_objects(self):
        from red_harness import core

        for name in (
            "Claim",
            "ClaimKind",
            "ClaimProposal",
            "Intent",
            "IntentState",
            "IntentProposal",
            "ReasonReport",
            "validate_reason_report",
            "Fact",
            "FactProposal",
            "FactRejection",
            "Taint",
            "FactSource",
            "materialize_facts",
            "materialize_facts_lenient",
        ):
            with self.subTest(name=name):
                self.assertIs(getattr(blackboard, name), getattr(core, name))


if __name__ == "__main__":
    unittest.main()
