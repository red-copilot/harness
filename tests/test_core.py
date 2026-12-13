"""Domain contract tests ported from core/*_test.go semantics."""

import unittest
from datetime import datetime, timezone

from red_harness.core import (
    REDACTED_VALUE,
    Artifact,
    AttemptReport,
    Claim,
    ClaimKind,
    ClaimProposal,
    ClaimVerdict,
    FactProposal,
    FactProvenanceError,
    GoalCandidate,
    HarnessError,
    Intent,
    IntentAttemptPhase,
    IntentClass,
    IntentProposal,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    ObservationProposal,
    Outcome,
    Phase,
    ReasonReport,
    Redactor,
    RunPhase,
    RunPolicy,
    ScopeManifest,
    State,
    Taint,
    TargetBinding,
    TargetSpec,
    TerminalRun,
    Transition,
    TransitionKind,
    Usage,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
    advance,
    authorize_target,
    default_run_policy,
    materialize_facts,
    materialize_facts_lenient,
    normalize_run_policy,
    parse_scope_target,
    scope_check,
    validate_attempt_report,
    validate_claim,
    validate_intent,
    validate_intent_transition,
    validate_node_transition,
    validate_reason_report,
    validate_run_policy,
    validate_run_state,
    validate_run_transition,
    validate_success_verdict,
    validate_success_verdict_with_policy,
    validate_target_binding,
)


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def valid_state() -> State:
    return State(run_id="run-1", phase=Phase.QUEUED, head_seq=1)


class AdvanceTests(unittest.TestCase):
    def test_happy_path(self):
        state = valid_state()
        state = advance(state, Transition(TransitionKind.START, at(1)))
        self.assertEqual(state.phase, Phase.PROVISIONING)
        self.assertIsNotNone(state.started_at)
        state = advance(state, Transition(TransitionKind.PROVISIONED, at(2), head_seq=2))
        self.assertEqual(state.phase, Phase.RUNNING)
        state = advance(
            state,
            Transition(
                TransitionKind.BOARD_ROUND,
                at(3),
                head_seq=3,
                board_revision=4,
                usage=Usage(total_tokens=10),
                non_growth_rounds=1,
                reason_failures=1,
            ),
        )
        self.assertEqual(state.board_revision, 4)
        self.assertEqual(state.non_growth_rounds, 1)
        self.assertEqual(state.usage.total_tokens, 10)
        state = advance(state, Transition(TransitionKind.GOAL_CANDIDATE, at(4), head_seq=5))
        self.assertEqual(state.phase, Phase.VERIFYING)
        self.assertTrue(state.goal_candidate)
        state = advance(
            state,
            Transition(
                TransitionKind.FINALIZE,
                at(5),
                head_seq=6,
                outcome=Outcome.SUCCEEDED,
                verdict=Verdict(authority=VerdictAuthority.VERIFIER, success=True),
            ),
        )
        self.assertEqual(state.phase, Phase.TERMINAL)
        self.assertEqual(state.outcome, Outcome.SUCCEEDED)
        self.assertIsNotNone(state.finished_at)
        state.validate()

    def test_rejects_invalid_transitions(self):
        queued = valid_state()
        running = State(
            run_id="run-1",
            phase=Phase.RUNNING,
            head_seq=2,
            started_at=at(1),
            usage=Usage(total_tokens=10),
        )
        verifying = State(
            run_id="run-1", phase=Phase.VERIFYING, head_seq=3, goal_candidate=True, started_at=at(1)
        )
        terminal = State(
            run_id="run-1",
            phase=Phase.TERMINAL,
            outcome=Outcome.FAILED,
            head_seq=3,
            finished_at=at(2),
        )
        stagnated = State(run_id="run-1", phase=Phase.RUNNING, head_seq=2, stagnated=True)
        cases = [
            (running, Transition(TransitionKind.START, at(1))),
            (queued, Transition(TransitionKind.PROVISIONED, at(1))),
            (verifying, Transition(TransitionKind.BOARD_ROUND, at(1))),
            (queued, Transition(TransitionKind.GOAL_CANDIDATE, at(1))),
            (stagnated, Transition(TransitionKind.GOAL_CANDIDATE, at(1))),
            (
                running,
                Transition(
                    TransitionKind.FINALIZE,
                    at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=True),
                ),
            ),
            (verifying, Transition(TransitionKind.FINALIZE, at(1), outcome=Outcome.SUCCEEDED)),
            (
                verifying,
                Transition(
                    TransitionKind.FINALIZE,
                    at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=False),
                ),
            ),
            (
                verifying,
                Transition(
                    TransitionKind.FINALIZE,
                    at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=True),
                ),
            ),
            (
                verifying,
                Transition(
                    TransitionKind.FINALIZE,
                    at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(authority="bogus", success=True),
                ),
            ),
            (
                verifying,
                Transition(
                    TransitionKind.FINALIZE,
                    at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(authority=VerdictAuthority.BACKEND, success=True),
                ),
            ),
            (terminal, Transition(TransitionKind.FINALIZE, at(1), outcome=Outcome.FAILED)),
            (running, Transition(TransitionKind.BOARD_ROUND, at(1), outcome=Outcome.FAILED)),
            (running, Transition(TransitionKind.BOARD_ROUND, at(1), usage=Usage(total_tokens=1))),
            (running, Transition(TransitionKind.BOARD_ROUND, at(1), head_seq=2)),
        ]
        for state, transition in cases:
            with self.subTest(kind=transition.kind, phase=state.phase):
                with self.assertRaises((HarnessError, TerminalRun)):
                    advance(state, transition)

    def test_success_authorities(self):
        accepted = [
            Verdict(authority=VerdictAuthority.VERIFIER, success=True),
            Verdict(authority=VerdictAuthority.GRAPH, success=True),
        ]
        rejected = [
            None,
            Verdict(success=False),
            Verdict(success=True),
            Verdict(authority="bogus", success=True),
            Verdict(authority=VerdictAuthority.BACKEND, success=True),
        ]
        for verdict in accepted:
            validate_success_verdict(verdict)
        for verdict in rejected:
            with self.assertRaises(HarnessError):
                validate_success_verdict(verdict)

    def test_stagnation_is_sticky(self):
        state = State(run_id="run-1", phase=Phase.RUNNING, head_seq=2, stagnated=True)
        nxt = advance(state, Transition(TransitionKind.BOARD_ROUND, at(1), non_growth_rounds=0))
        self.assertTrue(nxt.stagnated)
        with self.assertRaises(HarnessError):
            advance(nxt, Transition(TransitionKind.GOAL_CANDIDATE, at(2)))

    def test_validate_rejects_illegal_states(self):
        cases = [
            State(),
            State(run_id="run-1", phase=Phase.RUNNING, head_seq=1, outcome=Outcome.FAILED),
            State(run_id="run-1", phase=Phase.TERMINAL, outcome=Outcome.FAILED, head_seq=1),
            State(run_id="run-1", phase=Phase.QUEUED, head_seq=1, stagnated=True, goal_candidate=True),
            State(run_id="run-1", phase=Phase.RUNNING, head_seq=1, usage=Usage(total_tokens=-1)),
        ]
        for state in cases:
            with self.assertRaises(HarnessError):
                state.validate()

    def test_failed_finalize_from_running(self):
        running = State(run_id="run-1", phase=Phase.RUNNING, head_seq=2)
        nxt = advance(
            running, Transition(TransitionKind.FINALIZE, at(1), outcome=Outcome.FAILED, error="boom")
        )
        self.assertEqual(nxt.outcome, Outcome.FAILED)
        self.assertEqual(nxt.error, "boom")


class GraphTests(unittest.TestCase):
    def test_goal_terminal_cannot_reenter(self):
        validate_node_transition(NodeKind.GOAL, "", NodeState.OPEN)
        validate_node_transition(NodeKind.GOAL, NodeState.OPEN, NodeState.MET)
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.GOAL, NodeState.MET, NodeState.OPEN)
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.INTENT, NodeState.DONE, NodeState.RUNNING)
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.FACT, NodeState.DISMISSED, NodeState.CONFIRMED)
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.HINT, NodeState.CONSUMED, NodeState.ACTIVE)
        # A verified fact is immutable: it is the only state an Intent may use
        # as a trigger, so it cannot fall back to candidate or dismissed.
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.FACT, NodeState.CONFIRMED, NodeState.DISMISSED)
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.FINDING, NodeState.CONFIRMED, NodeState.CANDIDATE)

    def test_intent_goal_terminal_transition(self):
        # Intentest FSM: open/claimed/concluded -> completed on a proven goal.
        validate_intent_transition(IntentState.OPEN, IntentState.COMPLETED)
        validate_intent_transition(IntentState.CLAIMED, IntentState.COMPLETED)
        validate_intent_transition(IntentState.CONCLUDED, IntentState.COMPLETED)
        with self.assertRaises(HarnessError):
            validate_intent_transition(IntentState.COMPLETED, IntentState.OPEN)
        with self.assertRaises(HarnessError):
            validate_intent_transition(IntentState.COMPLETED, IntentState.CLAIMED)

    def test_kind_state_pairing(self):
        with self.assertRaises(HarnessError):
            validate_node_transition(NodeKind.GOAL, "", NodeState.RUNNING)
        node = Node("n1", "run-1", NodeKind.GOAL, NodeState.OPEN, at(1), payload="{")
        with self.assertRaises(HarnessError):
            node.validate()
        Node("n1", "run-1", NodeKind.HINT, NodeState.ACTIVE, at(1), payload=b'{"ok":true}').validate()


class ClaimIntentTests(unittest.TestCase):
    def test_finding_requires_observation(self):
        with self.assertRaises(HarnessError):
            validate_claim(Claim("c", "r", "t", ClaimKind.FINDING, "saw it"))
        validate_claim(Claim("c", "r", "t", ClaimKind.FINDING, "saw it", observation_ids=["o"]))
        validate_claim(Claim("c", "r", "t", ClaimKind.ORIGIN, "start"))

    def test_intent_transitions(self):
        validate_intent_transition("", IntentState.OPEN)
        validate_intent_transition(IntentState.OPEN, IntentState.CLAIMED)
        validate_intent_transition(IntentState.CLAIMED, IntentState.OPEN)
        validate_intent_transition(IntentState.CLAIMED, IntentState.CONCLUDED)
        with self.assertRaises(HarnessError):
            validate_intent_transition(IntentState.CONCLUDED, IntentState.OPEN)
        with self.assertRaises(HarnessError):
            validate_intent_transition(IntentState.OPEN, IntentState.CONCLUDED)

    def test_reason_report_slot_ceiling(self):
        report = ReasonReport(
            intents=[IntentProposal(["c"], "look"), IntentProposal(["c"], "look again")]
        )
        with self.assertRaises(HarnessError):
            validate_reason_report(report, True, 1)
        validate_reason_report(ReasonReport(intents=[IntentProposal(["c"], "look")]), True, 1)
        with self.assertRaises(HarnessError):
            validate_reason_report(
                ReasonReport(
                    intents=[IntentProposal(["c"], "look")],
                    goal_candidate=GoalCandidate(["c"], "done"),
                ),
                True,
                1,
            )
        with self.assertRaises(HarnessError):
            validate_reason_report(ReasonReport(intents=[IntentProposal(["c"], "look")]), False, 1)

    def test_attempt_report_only_finding_or_negative(self):
        good = AttemptReport(
            "i",
            IntentAttemptPhase.CONCLUDED,
            ClaimProposal(ClaimKind.FINDING, "found", ["obs"]),
            [ObservationProposal("obs")],
        )
        validate_attempt_report(good)
        with self.assertRaises(HarnessError):
            validate_attempt_report(
                AttemptReport(
                    "i",
                    IntentAttemptPhase.CONCLUDED,
                    ClaimProposal(ClaimKind.ORIGIN, "nope", ["obs"]),
                    [ObservationProposal("obs")],
                )
            )
        validate_attempt_report(AttemptReport("i", IntentAttemptPhase.FAILED, error="nope"))
        with self.assertRaises(HarnessError):
            validate_attempt_report(AttemptReport("i", IntentAttemptPhase.CONCLUDED))

    def test_concluded_intent_needs_result(self):
        with self.assertRaises(HarnessError):
            validate_intent(Intent("i", "r", ["c"], "do", IntentState.CONCLUDED))
        validate_intent(Intent("i", "r", ["c"], "do", IntentState.CONCLUDED, result_claim_id="claim"))


class PolicyTests(unittest.TestCase):
    def test_defaults_fill_zeros_only(self):
        policy = normalize_run_policy(RunPolicy())
        default = default_run_policy()
        self.assertEqual(policy.exploration.max_total_intents, default.exploration.max_total_intents)
        self.assertEqual(policy.exploration.max_proposals, 0)
        self.assertEqual(policy.context.max_board_items, 64)
        policy.exploration.max_total_intents = 7
        policy.exploration.max_proposals = 4
        filled = normalize_run_policy(policy)
        self.assertEqual(filled.exploration.max_total_intents, 7)
        self.assertEqual(filled.exploration.max_proposals, 4)
        validate_run_policy(filled)

    def test_rejects_non_finite_budgets_and_durations(self):
        fields = (
            ("budget", "wall_time"),
            ("budget", "max_cost_usd"),
            ("exploration", "max_wall_time_per_attempt"),
            ("exploration", "max_reasoner_wall_time"),
            ("exploration", "conclude_timeout"),
            ("exploration", "planner_heartbeat"),
            ("exploration", "settle_grace"),
            ("exploration", "engine_poll_interval"),
            ("exploration", "drain_timeout"),
            ("exploration", "abort_timeout"),
        )
        for section, name in fields:
            for value in (float("nan"), float("inf"), float("-inf")):
                with self.subTest(section=section, name=name, value=value):
                    policy = default_run_policy()
                    setattr(getattr(policy, section), name, value)
                    with self.assertRaises(HarnessError):
                        validate_run_policy(policy)

    def test_rejects_negative_and_ceiling(self):
        policy = default_run_policy()
        policy.exploration.max_concurrent_attempts = 9
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)
        policy = default_run_policy()
        policy.budget.max_tokens = -1
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)
        policy = default_run_policy()
        policy.verification = type(policy.verification)(min_level_for_success=9) if False else __import__(
            "red_harness.core", fromlist=["VerificationPolicy"]
        ).VerificationPolicy(9)
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)

    def test_v4_phase_rules(self):
        validate_run_state(RunPhase.RUNNING, "")
        validate_run_state(RunPhase.TERMINAL, Outcome.STAGNATED)
        with self.assertRaises(HarnessError):
            validate_run_state(RunPhase.RUNNING, Outcome.FAILED)
        validate_run_transition(RunPhase.RUNNING, RunPhase.VERIFYING)
        validate_run_transition(RunPhase.RUNNING, RunPhase.RUNNING)
        with self.assertRaises(HarnessError):
            validate_run_transition(RunPhase.TERMINAL, RunPhase.RUNNING)
        with self.assertRaises(HarnessError):
            validate_run_transition(RunPhase.QUEUED, RunPhase.RUNNING)


class ScopeTests(unittest.TestCase):
    def manifest(self) -> ScopeManifest:
        return ScopeManifest(
            id="eng-1",
            authorization_ref="ticket-9",
            cidrs=["10.0.0.0/8"],
            domains=["example.test"],
            ports=[80, 443],
            exclusions=["10.1.0.0/16"],
            allowed_classes=[IntentClass.INFO, IntentClass.EXPLOIT],
        )

    def test_check(self):
        scope = self.manifest()
        now = at(1_700_000_000)
        self.assertTrue(scope.check("https://app.example.test:443/x", IntentClass.INFO, now).allow)
        self.assertTrue(scope.check("10.2.0.5:80", IntentClass.EXPLOIT, now).allow)
        self.assertEqual(scope.check("10.1.2.3", IntentClass.INFO, now).reason, "excluded")
        self.assertEqual(scope.check("10.2.0.5:22", IntentClass.INFO, now).reason, "port_not_allowed")
        self.assertEqual(scope.check("other.test", IntentClass.INFO, now).reason, "out_of_scope")
        self.assertEqual(scope.check("10.2.0.5", "", now).reason, "class_required")
        self.assertEqual(
            scope.check("10.2.0.5", IntentClass.DESTRUCTIVE, now).reason, "approval_unsupported"
        )
        self.assertEqual(scope_check(None, "10.2.0.5", IntentClass.INFO, now).reason, "no_scope_manifest")
        self.assertFalse(scope.targets_in_scope([]).allow)
        self.assertTrue(scope.targets_in_scope(["10.2.0.5:80", "app.example.test:443"]).allow)

    def test_a_declared_port_allowlist_requires_an_explicit_port(self):
        """A host with no port is wider than the manifest, so it is denied.

        Regression: the check only compared the port when one was present, so
        ``scope.ports = [80]`` allowed ``10.0.0.5`` and every port on it.
        """
        scope = self.manifest()
        now = at(1_700_000_000)
        for target in ("10.2.0.5", "http://10.2.0.5/", "app.example.test"):
            with self.subTest(target=target):
                decision = scope.check(target, IntentClass.INFO, now)
                self.assertFalse(decision.allow)
                self.assertEqual(decision.reason, "port_required")
        self.assertTrue(scope.check("http://10.2.0.5:80/", IntentClass.INFO, now).allow)

    def test_without_a_port_allowlist_any_port_is_allowed(self):
        scope = self.manifest()
        scope.ports = []
        now = at(1_700_000_000)
        self.assertTrue(scope.check("10.2.0.5", IntentClass.INFO, now).allow)
        self.assertTrue(scope.check("10.2.0.5:2222", IntentClass.INFO, now).allow)

    def test_window_and_localhost(self):
        scope = self.manifest()
        scope.not_before = at(100)
        scope.not_after = at(200)
        self.assertEqual(scope.check("10.2.0.5", IntentClass.INFO, at(50)).reason, "outside_window")
        self.assertEqual(scope.check("10.2.0.5", IntentClass.INFO, at(250)).reason, "outside_window")
        host, port = parse_scope_target("http://localhost:8080/path")
        self.assertEqual((host, port), ("127.0.0.1", 8080))
        with self.assertRaises(HarnessError):
            ScopeManifest(id="", authorization_ref="x", cidrs=["10.0.0.0/8"]).validate()

    def test_digest_changes_with_content(self):
        left = self.manifest().digest()
        other = self.manifest()
        other.ports = [80]
        self.assertNotEqual(left, other.digest())
        self.assertEqual(left, self.manifest().digest())


class FactTests(unittest.TestCase):
    def test_materialize(self):
        proposal = FactProposal("service", "host", "port", "80", evidence_files=["./nmap.txt"])
        artifacts = [Artifact(id="art-1")]
        facts = materialize_facts([proposal], "obs-1", ["nmap.txt"], artifacts)
        self.assertEqual(facts[0].artifact_ids, ["art-1"])
        self.assertEqual(facts[0].taint, Taint.UNTRUSTED)
        self.assertEqual(facts[0].source, "observation")
        clean = FactProposal("service", "host", "banner", "ok", taint=Taint.CLEAN, evidence_files=["nmap.txt"])
        self.assertEqual(materialize_facts([clean], "obs-1", ["nmap.txt"], artifacts)[0].taint, Taint.CLEAN)

    def test_lenient_keeps_good_ones(self):
        good = FactProposal("service", "host", "port", "80", evidence_files=["nmap.txt"])
        bad = FactProposal("service", "host", "port", "81", evidence_files=["missing.txt"])
        facts, rejected = materialize_facts_lenient([good, bad], "obs", "obs-1", ["nmap.txt"], [Artifact("art-1")])
        self.assertEqual(len(facts), 1)
        self.assertEqual(len(rejected), 1)
        self.assertIn("missing.txt", rejected[0].reason)

    def test_structural_failure(self):
        with self.assertRaises(FactProvenanceError):
            materialize_facts_lenient(
                [FactProposal("k", "s", "p", "v", evidence_files=["a"])],
                "obs",
                "",
                ["a"],
                [Artifact("art")],
            )


class RedactorTests(unittest.TestCase):
    def test_keeps_flag_and_redacts_registered_secret(self):
        redactor = Redactor("s3cret-value")
        self.assertEqual(redactor.redact("flag{abc} and s3cret-value"), f"flag{{abc}} and {REDACTED_VALUE}")
        self.assertFalse(redactor.contains("flag{abc}"))
        self.assertTrue(redactor.contains("password=hunter2"))
        self.assertTrue(redactor.contains("see s3cret-value"))

    def test_json_key_collision(self):
        redactor = Redactor("token")
        raw = redactor.redact_json(b'{"token":"token","other":1}')
        decoded = __import__("json").loads(raw)
        self.assertEqual(decoded[REDACTED_VALUE], REDACTED_VALUE)
        self.assertEqual(decoded["other"], 1)


class TargetTests(unittest.TestCase):
    def test_binding_cannot_change_identity(self):
        spec = TargetSpec("web", "caller_managed", ["10.0.0.5"])
        validate_target_binding(spec, TargetBinding("web", "caller_managed", ["10.0.0.9"]))
        with self.assertRaises(HarnessError):
            validate_target_binding(spec, TargetBinding("other", "caller_managed"))
        with self.assertRaises(HarnessError):
            validate_target_binding(spec, TargetBinding("web", "something_else"))
        binding = TargetBinding("web", "caller_managed", ["http://10.0.0.5:80"])
        self.assertTrue(authorize_target("http://10.0.0.5/x", binding))
        self.assertTrue(authorize_target("WEB", binding))
        self.assertFalse(authorize_target("10.0.0.6", binding))


class VerificationPolicyTests(unittest.TestCase):
    def test_level_ceiling(self):
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=VerificationLevel.OBSERVED,
            claims=[ClaimVerdict("c1", VerificationLevel.EXECUTED)],
        )
        validate_success_verdict_with_policy(verdict, VerificationLevel.EXECUTED)
        with self.assertRaises(HarnessError):
            validate_success_verdict_with_policy(verdict, VerificationLevel.REPLAYED)
        too_strong = Verdict(
            authority=VerdictAuthority.GRAPH,
            success=True,
            level=VerificationLevel.EXECUTED,
            claims=[ClaimVerdict("c1", VerificationLevel.OBSERVED)],
        )
        with self.assertRaises(HarnessError):
            validate_success_verdict_with_policy(too_strong, VerificationLevel.NONE)

    def test_incomplete_verdict_is_not_success(self):
        """``complete=false`` is not a success claim.

        A multi-part objective reports ``success=true`` as soon as one part is
        accepted; ``complete`` is what says the whole objective is done. The
        contract must refuse the verdict before it can reach a terminal state.
        """
        partial = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=VerificationLevel.OBSERVED,
            complete=False,
            progress="1/3",
        )
        with self.assertRaises(HarnessError) as ctx:
            validate_success_verdict(partial)
        self.assertIn("not complete", str(ctx.exception))

    def test_non_boolean_success_is_not_success(self):
        """Any success value that is not a boolean fails closed.

        Verifiers are external processes; ``"false"`` is a truthy string and
        must never be mistaken for an affirmative verdict.
        """
        for value in ("false", 1, [], {}):
            with self.subTest(value=value):
                with self.assertRaises(HarnessError):
                    validate_success_verdict(
                        Verdict(
                            authority=VerdictAuthority.VERIFIER,
                            success=value,
                            level=VerificationLevel.OBSERVED,
                        )
                    )

    def test_non_integer_level_is_rejected(self):
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level="3",
        )
        with self.assertRaises(HarnessError) as ctx:
            validate_success_verdict_with_policy(verdict, VerificationLevel.NONE)
        self.assertIn("must be an integer", str(ctx.exception))


if __name__ == "__main__":
    unittest.main()
