"""Contract tests reconciling ``red_harness.core`` with the Go ``core`` package.

Ported from ``core/manifest_test.go``, ``core/state_test.go``,
``core/types_scope_test.go`` and ``core/manifest_compat_test.go``. The Go tests
are the oracle: a case that the Go contract rejects must be rejected here even
when the Python dataclass happens to accept the value.
"""

import unittest
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone

from red_harness.core import (
    CHECKPOINT_SCHEMA_VERSION,
    CURRENT_SCHEMA_VERSION,
    MANIFEST_SCHEMA_VERSION,
    SCOPE_REASON_APPROVAL_UNSUPPORTED,
    SCOPE_REASON_CLASS_NOT_ALLOWED,
    SCOPE_REASON_CLASS_REQUIRED,
    SCOPE_REASON_EXCLUDED,
    SCOPE_REASON_INVALID_TARGET,
    SCOPE_REASON_NO_MANIFEST,
    SCOPE_REASON_OUT_OF_SCOPE,
    SCOPE_REASON_OUTSIDE_WINDOW,
    SCOPE_REASON_PORT_NOT_ALLOWED,
    SCOPE_REASON_PORT_REQUIRED,
    AgentDescriptor,
    Artifact,
    Checkpoint,
    ClaimVerdict,
    Completion,
    EvidenceArchiveRequest,
    HarnessError,
    IntentClass,
    Manifest,
    Mount,
    Outcome,
    Phase,
    ProvisionRequest,
    ResourceSpec,
    RunDescriptor,
    RunPolicy,
    ScopeManifest,
    State,
    TargetBinding,
    TargetSpec,
    Task,
    TerminalRun,
    Transition,
    TransitionKind,
    Usage,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
    VerifyRequest,
    advance,
    authorize_target,
    canonical_json,
    dataclass_dict,
    default_run_policy,
    normalize_run_policy,
    parse_scope_target,
    scope_check,
    validate_descriptor,
    validate_run_policy,
    validate_success_verdict,
    validate_success_verdict_with_policy,
    validate_target_binding,
)


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def sample_manifest(**overrides) -> Manifest:
    base = dict(
        schema_version=MANIFEST_SCHEMA_VERSION,
        run_id="run-1",
        task=Task(id="task-1", objective="prove the target is reachable"),
        target=TargetSpec(id="target-1", isolation="caller_managed", addresses=["10.0.0.1:80"]),
        policy=default_run_policy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=dict(id="verifier", config_digest="config-v1"),
        created_at=datetime(2026, 1, 1, tzinfo=timezone.utc),
    )
    base.update(overrides)
    verifier = base.pop("verifier")
    if isinstance(verifier, dict):
        from red_harness.core import VerifierDescriptor

        verifier = VerifierDescriptor(**verifier)
    return Manifest(verifier=verifier, **base)


class ManifestContractTests(unittest.TestCase):
    def test_valid_fixture_and_digest(self):
        manifest = sample_manifest()
        manifest.validate()
        digest = manifest.digest()
        self.assertEqual(len(digest), 64)
        int(digest, 16)

    def test_validate_rejects_invalid_manifests(self):
        cases = [
            ("schema", lambda m: setattr(m, "schema_version", 4)),
            ("run id", lambda m: setattr(m, "run_id", "")),
            ("task id", lambda m: setattr(m.task, "id", "")),
            ("objective", lambda m: setattr(m.task, "objective", " ")),
            ("target", lambda m: setattr(m.target, "id", "")),
            ("isolation", lambda m: setattr(m.target, "isolation", "host")),
            ("reasoner", lambda m: setattr(m.reasoner, "id", "")),
            ("executor", lambda m: setattr(m.executor, "id", "")),
            ("verifier", lambda m: setattr(m.verifier, "id", "")),
            ("created at", lambda m: setattr(m, "created_at", None)),
            (
                "policy",
                lambda m: setattr(m.policy.exploration, "max_total_intents", -1),
            ),
            ("budget", lambda m: setattr(m.policy.budget, "max_tokens", -1)),
        ]
        for name, mutate in cases:
            with self.subTest(name=name):
                manifest = sample_manifest()
                mutate(manifest)
                with self.assertRaises(HarnessError):
                    manifest.validate()
                with self.assertRaises(HarnessError):
                    manifest.digest()

    def test_manifest_rejects_non_finite_budgets_and_durations(self):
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
                    manifest = sample_manifest()
                    setattr(getattr(manifest.policy, section), name, value)
                    with self.assertRaises(HarnessError):
                        manifest.validate()
                    with self.assertRaises(HarnessError):
                        manifest.digest()

    def test_normalization_is_digest_stable(self):
        explicit = sample_manifest()
        defaulted = sample_manifest(
            target=TargetSpec(id="target-1", isolation="", addresses=["10.0.0.1:80"]),
            policy=RunPolicy(),
        )
        self.assertEqual(explicit.digest(), defaulted.normalized().digest())
        self.assertEqual(defaulted.normalized().target.isolation, "caller_managed")

    def test_scope_is_an_optional_extending_field(self):
        legacy = sample_manifest()
        encoded = legacy.canonical_dict()
        self.assertNotIn("scope", encoded)
        self.assertNotIn("scope", encoded["policy"])
        self.assertNotIn("verification", encoded["policy"])

        not_after = datetime(2026, 12, 9, tzinfo=timezone.utc)
        scoped = sample_manifest(
            scope=ScopeManifest(
                id="scope-1",
                authorization_ref="LAB-1",
                cidrs=["10.0.0.0/24"],
                ports=[80],
                allowed_classes=[IntentClass.INFO],
                not_after=not_after,
            )
        )
        scoped.policy.scope = field_scope_policy(required=True)
        scoped.policy.verification = field_verification_policy()
        scoped.validate()
        self.assertNotEqual(scoped.digest(), legacy.digest())
        self.assertEqual(scoped.canonical_dict()["scope"]["id"], "scope-1")
        self.assertEqual(scoped.policy.min_level_for_success(), VerificationLevel.OBSERVED)

    def test_normalized_does_not_mutate_receiver(self):
        manifest = sample_manifest(
            target=TargetSpec(id="target-1", isolation="", addresses=[]),
            policy=RunPolicy(),
        )
        normalized = manifest.normalized()
        self.assertEqual(normalized.target.isolation, "caller_managed")
        self.assertEqual(manifest.target.isolation, "")
        self.assertIsNot(normalized, manifest)

    def test_canonical_json_is_deterministic_and_unescaped(self):
        first = canonical_json({"b": "<two>", "a": "one"})
        second = canonical_json({"a": "one", "b": "<two>"})
        self.assertEqual(first, second)
        self.assertIn(b"<two>", first)
        self.assertFalse(first.startswith(b"{\n"))
        self.assertFalse(first.endswith(b"\n"))

    def test_manifest_json_keys(self):
        encoded = sample_manifest().canonical_dict()
        self.assertEqual(
            set(encoded),
            {
                "schema_version",
                "run_id",
                "task",
                "target",
                "policy",
                "reasoner",
                "executor",
                "verifier",
                "created_at",
            },
        )
        self.assertEqual(encoded["created_at"], "2026-01-01T00:00:00Z")


def field_scope_policy(*, required: bool):
    from red_harness.core import ScopePolicy

    return ScopePolicy(required=required)


def field_verification_policy():
    from red_harness.core import VerificationPolicy

    return VerificationPolicy(min_level_for_success=VerificationLevel.OBSERVED)


class StateAdvanceContractTests(unittest.TestCase):
    def test_happy_path(self):
        state = State(run_id="run-1", phase=Phase.QUEUED, head_seq=1)
        state = advance(state, Transition(kind=TransitionKind.START, at=at(1)))
        self.assertEqual(state.phase, Phase.PROVISIONING)
        self.assertIsNotNone(state.started_at)

        state = advance(state, Transition(kind=TransitionKind.PROVISIONED, at=at(2), head_seq=2))
        self.assertEqual(state.phase, Phase.RUNNING)

        state = advance(
            state,
            Transition(
                kind=TransitionKind.BOARD_ROUND,
                at=at(3),
                head_seq=3,
                board_revision=4,
                usage=Usage(total_tokens=10),
                non_growth_rounds=1,
                reason_failures=1,
            ),
        )
        self.assertEqual((state.board_revision, state.non_growth_rounds, state.usage.total_tokens), (4, 1, 10))

        state = advance(state, Transition(kind=TransitionKind.GOAL_CANDIDATE, at=at(4), head_seq=5))
        self.assertEqual(state.phase, Phase.VERIFYING)
        self.assertTrue(state.goal_candidate)

        state = advance(
            state,
            Transition(
                kind=TransitionKind.FINALIZE,
                at=at(5),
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
        queued = State(run_id="run-1", phase=Phase.QUEUED, head_seq=1)
        running = State(
            run_id="run-1",
            phase=Phase.RUNNING,
            head_seq=2,
            started_at=at(1),
            usage=Usage(total_tokens=10),
        )
        verifying = State(
            run_id="run-1",
            phase=Phase.VERIFYING,
            head_seq=3,
            goal_candidate=True,
            started_at=at(1),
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
            ("start from running", running, Transition(kind=TransitionKind.START, at=at(1))),
            ("provision from queued", queued, Transition(kind=TransitionKind.PROVISIONED, at=at(1))),
            ("board round from verifying", verifying, Transition(kind=TransitionKind.BOARD_ROUND, at=at(1))),
            ("goal candidate from queued", queued, Transition(kind=TransitionKind.GOAL_CANDIDATE, at=at(1))),
            ("goal candidate from stagnated", stagnated, Transition(kind=TransitionKind.GOAL_CANDIDATE, at=at(1))),
            (
                "success from running",
                running,
                Transition(
                    kind=TransitionKind.FINALIZE,
                    at=at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=True),
                ),
            ),
            (
                "success without verdict",
                verifying,
                Transition(kind=TransitionKind.FINALIZE, at=at(1), outcome=Outcome.SUCCEEDED),
            ),
            (
                "success with failed verdict",
                verifying,
                Transition(
                    kind=TransitionKind.FINALIZE,
                    at=at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=False),
                ),
            ),
            (
                "success without authority",
                verifying,
                Transition(
                    kind=TransitionKind.FINALIZE,
                    at=at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(success=True),
                ),
            ),
            (
                "success with unknown authority",
                verifying,
                Transition(
                    kind=TransitionKind.FINALIZE,
                    at=at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(authority="bogus", success=True),
                ),
            ),
            (
                "backend authority",
                verifying,
                Transition(
                    kind=TransitionKind.FINALIZE,
                    at=at(1),
                    outcome=Outcome.SUCCEEDED,
                    verdict=Verdict(authority=VerdictAuthority.BACKEND, success=True),
                ),
            ),
            (
                "terminal is immutable",
                terminal,
                Transition(kind=TransitionKind.FINALIZE, at=at(1), outcome=Outcome.FAILED),
            ),
            (
                "outcome on non-finalize",
                running,
                Transition(kind=TransitionKind.BOARD_ROUND, at=at(1), outcome=Outcome.FAILED),
            ),
            (
                "usage decreases",
                running,
                Transition(kind=TransitionKind.BOARD_ROUND, at=at(1), usage=Usage(total_tokens=1)),
            ),
            (
                "head does not advance",
                running,
                Transition(kind=TransitionKind.BOARD_ROUND, at=at(1), head_seq=2),
            ),
        ]
        for name, state, transition in cases:
            with self.subTest(name=name):
                with self.assertRaises(HarnessError):
                    advance(state, transition)

    def test_terminal_run_raises_terminal_run(self):
        terminal = State(
            run_id="run-1",
            phase=Phase.TERMINAL,
            outcome=Outcome.FAILED,
            head_seq=1,
            finished_at=at(2),
        )
        with self.assertRaises(TerminalRun):
            advance(terminal, Transition(kind=TransitionKind.FINALIZE, at=at(3), outcome=Outcome.FAILED))

    def test_validate_success_verdict_authorities(self):
        cases = [
            ("nil", None, True),
            ("failed", Verdict(success=False), True),
            ("empty authority", Verdict(success=True), True),
            ("unknown authority", Verdict(authority="bogus", success=True), True),
            ("backend authority", Verdict(authority=VerdictAuthority.BACKEND, success=True), True),
            ("verifier authority", Verdict(authority=VerdictAuthority.VERIFIER, success=True), False),
            ("graph authority", Verdict(authority=VerdictAuthority.GRAPH, success=True), False),
        ]
        for name, verdict, want_error in cases:
            with self.subTest(name=name):
                if want_error:
                    with self.assertRaises(HarnessError):
                        validate_success_verdict(verdict)
                else:
                    validate_success_verdict(verdict)

    def test_stagnation_is_sticky(self):
        state = State(run_id="run-1", phase=Phase.RUNNING, head_seq=2, stagnated=True)
        following = advance(
            state,
            Transition(kind=TransitionKind.BOARD_ROUND, at=at(1), non_growth_rounds=0),
        )
        self.assertTrue(following.stagnated)
        with self.assertRaises(HarnessError):
            advance(following, Transition(kind=TransitionKind.GOAL_CANDIDATE, at=at(2)))

    def test_state_validate_rejects_illegal_states(self):
        cases = [
            State(),
            State(run_id="run-1", phase=Phase.RUNNING, head_seq=1, outcome=Outcome.FAILED),
            State(run_id="run-1", phase=Phase.TERMINAL, outcome=Outcome.FAILED, head_seq=1),
            State(run_id="run-1", phase=Phase.QUEUED, head_seq=1, stagnated=True, goal_candidate=True),
            State(run_id="run-1", phase=Phase.RUNNING, head_seq=1, usage=Usage(total_tokens=-1)),
        ]
        for index, state in enumerate(cases):
            with self.subTest(index=index):
                with self.assertRaises(HarnessError):
                    state.validate()

    def test_transition_time_required(self):
        state = State(run_id="run-1", phase=Phase.QUEUED, head_seq=1)
        with self.assertRaises(HarnessError):
            advance(state, Transition(kind=TransitionKind.START, at=None))  # type: ignore[arg-type]


class ScopeContractTests(unittest.TestCase):
    def scope(self) -> ScopeManifest:
        scope = ScopeManifest(
            id="scope-demo-001",
            customer="internal",
            engagement="mcl-fixture",
            authorization_ref="LAB-2026-12-08",
            cidrs=["127.0.0.1/32", "10.10.0.0/24"],
            domains=["example.test"],
            ports=[8080],
            exclusions=["10.10.0.9"],
            not_before=datetime(2026, 12, 8, 0, tzinfo=timezone.utc),
            not_after=datetime(2026, 12, 8, 2, tzinfo=timezone.utc),
            allowed_classes=[IntentClass.INFO, IntentClass.EXPLOIT],
        )
        scope.validate()
        return scope

    def test_check(self):
        inside = datetime(2026, 12, 8, 1, tzinfo=timezone.utc)
        before = datetime(2026, 12, 7, 23, tzinfo=timezone.utc)
        cases = [
            ("in scope ip and port", "127.0.0.1:8080", IntentClass.INFO, inside, ""),
            ("in scope url", "http://127.0.0.1:8080/login?next=/", IntentClass.INFO, inside, ""),
            ("in scope ip without port", "10.10.0.5", IntentClass.INFO, inside, SCOPE_REASON_PORT_REQUIRED),
            ("in scope domain", "api.example.test:8080", IntentClass.INFO, inside, ""),
            ("localhost is loopback", "localhost:8080", IntentClass.INFO, inside, ""),
            ("out of scope ip", "10.0.0.5:22", IntentClass.INFO, inside, SCOPE_REASON_OUT_OF_SCOPE),
            ("port not allowed", "127.0.0.1:22", IntentClass.INFO, inside, SCOPE_REASON_PORT_NOT_ALLOWED),
            ("excluded host", "10.10.0.9:8080", IntentClass.INFO, inside, SCOPE_REASON_EXCLUDED),
            (
                "class not allowed",
                "127.0.0.1:8080",
                IntentClass.DESTRUCTIVE,
                inside,
                SCOPE_REASON_APPROVAL_UNSUPPORTED,
            ),
            ("outside window", "127.0.0.1:8080", IntentClass.INFO, before, SCOPE_REASON_OUTSIDE_WINDOW),
            ("invalid target", "http://", IntentClass.INFO, inside, SCOPE_REASON_INVALID_TARGET),
            ("unknown class", "127.0.0.1:8080", "lateral", inside, SCOPE_REASON_CLASS_NOT_ALLOWED),
        ]
        for name, target, class_, now, want in cases:
            with self.subTest(name=name):
                decision = self.scope().check(target, class_, now)
                if want == "":
                    self.assertTrue(decision.allow, decision.reason)
                else:
                    self.assertFalse(decision.allow)
                    self.assertEqual(decision.reason, want)

    def test_class_required_when_classes_declared(self):
        decision = self.scope().check(
            "127.0.0.1:8080", "", datetime(2026, 12, 8, 1, tzinfo=timezone.utc)
        )
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_CLASS_REQUIRED)

    def test_without_manifest_denies(self):
        decision = scope_check(None, "127.0.0.1:8080", IntentClass.INFO, at(1))
        self.assertFalse(decision.allow)
        self.assertEqual(decision.reason, SCOPE_REASON_NO_MANIFEST)

    def test_targets_in_scope_requires_every_address(self):
        scope = self.scope()
        self.assertTrue(scope.targets_in_scope(["127.0.0.1:8080"]).allow)
        self.assertFalse(scope.targets_in_scope(["127.0.0.1:8080", "10.0.0.5:22"]).allow)
        empty = scope.targets_in_scope([])
        self.assertFalse(empty.allow)
        self.assertEqual(empty.reason, SCOPE_REASON_OUT_OF_SCOPE)

    def test_validate_rejects_invalid_scopes(self):
        cases = [
            ("missing id", lambda s: setattr(s, "id", "")),
            ("missing authorization ref", lambda s: setattr(s, "authorization_ref", " ")),
            ("missing ranges", lambda s: (setattr(s, "cidrs", []), setattr(s, "domains", []))),
            ("bad cidr", lambda s: setattr(s, "cidrs", ["10.0.0.0/33"])),
            ("host bits in cidr", lambda s: setattr(s, "cidrs", ["10.0.0.1/8"])),
            ("bad domain", lambda s: setattr(s, "domains", ["http://example.test"])),
            ("bad exclusion", lambda s: setattr(s, "exclusions", [""])),
            ("bad port", lambda s: setattr(s, "ports", [70000])),
            ("negative rate", lambda s: setattr(s, "max_rate_per_minute", -1)),
            ("unknown class", lambda s: setattr(s, "allowed_classes", ["lateral"])),
            (
                "window ends before starts",
                lambda s: setattr(s, "not_after", s.not_before - timedelta(hours=1)),
            ),
            ("window ends when it starts", lambda s: setattr(s, "not_after", s.not_before)),
        ]
        for name, mutate in cases:
            with self.subTest(name=name):
                scope = self.scope()
                mutate(scope)
                with self.assertRaises(HarnessError):
                    scope.validate()

    def test_digest_is_stable_and_sensitive(self):
        first = self.scope().digest()
        second = self.scope().digest()
        self.assertEqual(first, second)
        self.assertEqual(len(first), 64)
        changed = self.scope()
        changed.ports = [8081]
        self.assertNotEqual(changed.digest(), first)

    def test_check_window(self):
        scope = self.scope()
        scope.check_window(datetime(2026, 12, 8, 1, tzinfo=timezone.utc))
        with self.assertRaises(HarnessError):
            scope.check_window(datetime(2026, 12, 9, 1, tzinfo=timezone.utc))
        # The window is a creation-time check; an expired scope must stay
        # structurally valid so a finished Run remains readable.
        scope.validate()

    def test_parse_scope_target(self):
        cases = [
            ("http://localhost:8080/path", ("127.0.0.1", 8080)),
            ("10.0.0.5", ("10.0.0.5", 0)),
            ("[::1]:8080", ("::1", 8080)),
            ("api.example.test:443", ("api.example.test", 443)),
            ("example.test.", ("example.test", 0)),
        ]
        for target, want in cases:
            with self.subTest(target=target):
                self.assertEqual(parse_scope_target(target), want)
        for bad in ("", "http://", "[::1"):
            with self.subTest(target=bad):
                with self.assertRaises(HarnessError):
                    parse_scope_target(bad)


class TargetContractTests(unittest.TestCase):
    def test_mount_and_resource_json_keys(self):
        mount = Mount(source="/host", destination="/container", read_only=True)
        self.assertEqual(
            dataclass_dict(mount),
            {"source": "/host", "destination": "/container", "read_only": True},
        )
        readonly_false = Mount(source="/host", destination="/container")
        self.assertNotIn("read_only", dataclass_dict(readonly_false))
        spec = ResourceSpec(cpus="1", memory="512m", pids_limit=64)
        self.assertEqual(
            dataclass_dict(spec), {"cpus": "1", "memory": "512m", "pids_limit": 64}
        )

    def test_target_spec_json_keys(self):
        spec = TargetSpec(id="target-1", isolation="caller_managed", addresses=["10.0.0.1:80"])
        self.assertEqual(
            dataclass_dict(spec),
            {"id": "target-1", "isolation": "caller_managed", "addresses": ["10.0.0.1:80"]},
        )

    def test_binding_cannot_change_identity_or_isolation(self):
        spec = TargetSpec(id="web", isolation="caller_managed", addresses=["10.0.0.5"])
        validate_target_binding(spec, TargetBinding(target_id="web", isolation="caller_managed"))
        # An empty binding isolation inherits the authorized isolation.
        validate_target_binding(spec, TargetBinding(target_id="web", isolation=""))
        with self.assertRaises(HarnessError):
            validate_target_binding(spec, TargetBinding(target_id="other", isolation="caller_managed"))
        with self.assertRaises(HarnessError):
            validate_target_binding(spec, TargetBinding(target_id="web", isolation="shared"))
        with self.assertRaises(HarnessError):
            validate_target_binding(TargetSpec(id=" ", isolation="caller_managed"), TargetBinding(target_id="web"))

    def test_authorize_target(self):
        binding = TargetBinding(
            target_id="web", isolation="caller_managed", addresses=["http://10.0.0.5:80"]
        )
        self.assertTrue(authorize_target("http://10.0.0.5/x", binding))
        self.assertTrue(authorize_target("WEB", binding))
        self.assertTrue(authorize_target("10.0.0.5", binding))
        self.assertFalse(authorize_target("10.0.0.6", binding))
        self.assertFalse(authorize_target("", binding))


class PolicyContractTests(unittest.TestCase):
    def test_defaults_match_go(self):
        policy = default_run_policy()
        exploration = policy.exploration
        self.assertEqual(exploration.max_total_intents, 20)
        self.assertEqual(exploration.max_attempts_per_intent, 3)
        self.assertEqual(exploration.max_tool_calls_per_attempt, 20)
        self.assertEqual(exploration.max_wall_time_per_attempt, 600)
        self.assertEqual(exploration.max_concurrent_attempts, 1)
        self.assertEqual(exploration.max_proposals, 0)
        self.assertEqual(exploration.conclude_timeout, 90)
        self.assertEqual(exploration.stagnation_rounds, 3)
        self.assertEqual(exploration.max_reasoner_tool_calls, 4)
        self.assertEqual(exploration.max_reasoner_wall_time, 120)
        self.assertEqual(exploration.max_reasoner_failures, 3)
        self.assertEqual(exploration.max_authority_observe_failures, 3)
        self.assertEqual(exploration.planner_heartbeat, 90)
        self.assertEqual(exploration.settle_grace, 20)
        self.assertEqual(exploration.engine_poll_interval, 0.020)
        self.assertEqual(exploration.drain_timeout, 3)
        self.assertEqual(exploration.abort_timeout, 5)
        context = policy.context
        self.assertEqual(context.max_board_items, 64)
        self.assertEqual(context.max_board_bytes, 64 << 10)
        self.assertEqual(context.max_claim_bytes, 2 << 10)
        self.assertEqual(context.max_intent_bytes, 2 << 10)
        self.assertEqual(context.max_assistant_bytes, 1 << 20)
        evidence = policy.evidence
        self.assertEqual(evidence.max_report_bytes, 1 << 20)
        self.assertEqual(evidence.max_evidence_files_per_attempt, 16)
        self.assertEqual(evidence.max_artifact_bytes, 10 << 20)
        self.assertEqual(evidence.max_attempt_artifact_bytes, 50 << 20)
        self.assertIsNone(policy.scope)
        self.assertIsNone(policy.verification)

    def test_normalize_fills_only_zero_values(self):
        self.assertEqual(normalize_run_policy(RunPolicy()), default_run_policy())
        custom = RunPolicy()
        custom.exploration.max_total_intents = 5
        custom.exploration.planner_heartbeat = 7
        custom.context.max_board_items = 9
        normalized = normalize_run_policy(custom)
        self.assertEqual(normalized.exploration.max_total_intents, 5)
        self.assertEqual(normalized.exploration.planner_heartbeat, 7)
        self.assertEqual(normalized.context.max_board_items, 9)
        self.assertEqual(normalized.exploration.settle_grace, 20)

    def test_normalize_does_not_fill_max_proposals(self):
        self.assertEqual(normalize_run_policy(RunPolicy()).exploration.max_proposals, 0)

    def test_negative_values_stay_visible(self):
        policy = RunPolicy()
        policy.exploration.max_total_intents = -1
        normalized = normalize_run_policy(policy)
        self.assertEqual(normalized.exploration.max_total_intents, -1)
        with self.assertRaises(HarnessError):
            validate_run_policy(normalized)

    def test_validate_limits(self):
        def with_exploration(**kwargs) -> RunPolicy:
            policy = default_run_policy()
            for key, value in kwargs.items():
                setattr(policy.exploration, key, value)
            return policy

        for name in (
            "max_total_intents",
            "max_attempts_per_intent",
            "max_tool_calls_per_attempt",
            "stagnation_rounds",
            "max_reasoner_tool_calls",
            "max_reasoner_failures",
            "max_authority_observe_failures",
            "max_proposals",
        ):
            with self.subTest(name=name):
                with self.assertRaises(HarnessError):
                    validate_run_policy(with_exploration(**{name: -1}))

        with self.assertRaises(HarnessError):
            validate_run_policy(with_exploration(max_concurrent_attempts=9))
        with self.assertRaises(HarnessError):
            validate_run_policy(with_exploration(max_proposals=33))
        with self.assertRaises(HarnessError):
            validate_run_policy(with_exploration(max_concurrent_attempts=0))
        for name in (
            "max_wall_time_per_attempt",
            "max_reasoner_wall_time",
            "conclude_timeout",
            "engine_poll_interval",
            "drain_timeout",
            "abort_timeout",
        ):
            with self.subTest(name=name):
                with self.assertRaises(HarnessError):
                    validate_run_policy(with_exploration(**{name: -1}))

        policy = default_run_policy()
        policy.budget.max_cost_usd = -1
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)
        policy = default_run_policy()
        policy.budget.wall_time = -1
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)

        policy = default_run_policy()
        policy.verification = field_verification_policy()
        policy.verification.min_level_for_success = 5
        with self.assertRaises(HarnessError):
            validate_run_policy(policy)

    def test_ceilings_are_inclusive(self):
        policy = default_run_policy()
        policy.exploration.max_concurrent_attempts = 8
        policy.exploration.max_proposals = 32
        validate_run_policy(policy)

    def test_policy_accessors(self):
        policy = default_run_policy()
        self.assertFalse(policy.scope_required())
        self.assertEqual(policy.min_level_for_success(), VerificationLevel.NONE)
        policy.scope = field_scope_policy(required=True)
        self.assertTrue(policy.scope_required())
        policy.verification = field_verification_policy()
        self.assertEqual(policy.min_level_for_success(), VerificationLevel.OBSERVED)


class DescriptorContractTests(unittest.TestCase):
    def descriptor(self, **overrides) -> RunDescriptor:
        base = dict(
            schema_version=CURRENT_SCHEMA_VERSION,
            task=Task(id="task-1", objective="prove it"),
            target=TargetSpec(id="target-1", isolation="caller_managed"),
            reasoner=AgentDescriptor(id="reasoner"),
            executor=AgentDescriptor(id="executor"),
            policy=RunPolicy(),
        )
        base.update(overrides)
        return RunDescriptor(**base)

    def test_valid_descriptor(self):
        validate_descriptor(self.descriptor())

    def test_rejects_unknown_schema_and_blank_fields(self):
        cases = [
            ("schema", self.descriptor(schema_version=5)),
            ("task id", self.descriptor(task=Task(id="", objective="x"))),
            ("objective", self.descriptor(task=Task(id="t", objective=" "))),
            ("target", self.descriptor(target=TargetSpec(id="", isolation="caller_managed"))),
            ("reasoner", self.descriptor(reasoner=AgentDescriptor(id=""))),
            ("executor", self.descriptor(executor=AgentDescriptor(id=""))),
        ]
        for name, descriptor in cases:
            with self.subTest(name=name):
                with self.assertRaises(HarnessError):
                    validate_descriptor(descriptor)

    def test_policy_is_validated_after_normalization(self):
        descriptor = self.descriptor(policy=RunPolicy())
        validate_descriptor(descriptor)
        descriptor.policy.exploration.max_concurrent_attempts = 0
        validate_descriptor(descriptor)
        descriptor = self.descriptor()
        descriptor.policy.exploration.max_concurrent_attempts = 9
        with self.assertRaises(HarnessError):
            validate_descriptor(descriptor)


@dataclass
class _BoardStub:
    run_id: str
    revision: int = 0

    def validate(self) -> None:
        if not self.run_id:
            raise HarnessError("board run_id is required")


class CheckpointContractTests(unittest.TestCase):
    def state(self, **overrides) -> State:
        base = dict(
            run_id="run-1",
            phase=Phase.RUNNING,
            head_seq=2,
            head_hash="a" * 64,
        )
        base.update(overrides)
        return State(**base)

    def test_valid_checkpoint(self):
        checkpoint = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(),
            board=_BoardStub(run_id="run-1", revision=4),
        )
        checkpoint.validate()
        self.assertEqual(len(checkpoint.digest()), 64)

    def test_rejects_bad_schema(self):
        checkpoint = Checkpoint(
            schema_version=0,
            state=self.state(),
            board=_BoardStub(run_id="run-1"),
        )
        with self.assertRaises(HarnessError):
            checkpoint.validate()
        with self.assertRaises(HarnessError):
            checkpoint.digest()

    def test_requires_head_hash(self):
        checkpoint = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(head_hash=""),
            board=_BoardStub(run_id="run-1"),
        )
        with self.assertRaises(HarnessError):
            checkpoint.validate()

    def test_board_must_match_state(self):
        checkpoint = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(),
            board=_BoardStub(run_id="run-2"),
        )
        with self.assertRaises(HarnessError):
            checkpoint.validate()

    def test_digest_is_stable_and_sensitive(self):
        first = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(),
            board=_BoardStub(run_id="run-1", revision=4),
        ).digest()
        second = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(),
            board=_BoardStub(run_id="run-1", revision=4),
        ).digest()
        third = Checkpoint(
            schema_version=CHECKPOINT_SCHEMA_VERSION,
            state=self.state(),
            board=_BoardStub(run_id="run-1", revision=5),
        ).digest()
        self.assertEqual(first, second)
        self.assertNotEqual(first, third)


class EvidenceContractTests(unittest.TestCase):
    def test_verification_level_vocabulary(self):
        names = {
            VerificationLevel.NONE: "none",
            VerificationLevel.EXECUTED: "executed",
            VerificationLevel.OBSERVED: "observed",
            VerificationLevel.REPLAYED: "replayed",
            VerificationLevel.DIFFERENTIAL: "differential",
        }
        for level, name in names.items():
            with self.subTest(level=level):
                self.assertTrue(VerificationLevel.valid(level))
                self.assertEqual(VerificationLevel.name(level), name)
        self.assertFalse(VerificationLevel.valid(-1))
        self.assertFalse(VerificationLevel.valid(5))
        self.assertEqual(VerificationLevel.name(9), "unknown(9)")

    def test_claim_verdict_json_keys(self):
        self.assertEqual(
            dataclass_dict(ClaimVerdict(claim_id="c1", level=2, note="seen")),
            {"claim_id": "c1", "level": 2, "note": "seen"},
        )

    def test_verdict_json_keys(self):
        encoded = dataclass_dict(
            Verdict(
                authority=VerdictAuthority.VERIFIER,
                success=True,
                level=VerificationLevel.OBSERVED,
                complete=True,
                progress="1/1",
                message="ok",
                claims=[ClaimVerdict("c1", VerificationLevel.EXECUTED)],
            )
        )
        self.assertEqual(encoded["authority"], "verifier")
        self.assertTrue(encoded["success"])
        self.assertEqual(encoded["level"], 2)
        self.assertTrue(encoded["complete"])
        self.assertEqual(encoded["claims"][0]["claim_id"], "c1")

    def test_validate_success_verdict_with_policy(self):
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
        duplicate = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            claims=[ClaimVerdict("c1"), ClaimVerdict("c1")],
        )
        with self.assertRaises(HarnessError):
            validate_success_verdict_with_policy(duplicate, VerificationLevel.NONE)

    def test_artifact_json_keys(self):
        encoded = dataclass_dict(
            Artifact(
                id="art-1",
                run_id="run-1",
                attempt_id="att-1",
                session_id="sess-1",
                name="proof.txt",
                media_type="text/plain",
                size=12,
                sha256="b" * 64,
                redacted=True,
                created_at=at(1),
            )
        )
        self.assertEqual(
            set(encoded),
            {
                "id",
                "run_id",
                "attempt_id",
                "session_id",
                "name",
                "media_type",
                "size",
                "sha256",
                "redacted",
                "created_at",
            },
        )

    def test_request_shapes(self):
        request = VerifyRequest(
            run_id="run-1",
            task=Task(id="task-1", objective="x"),
            target=TargetBinding(target_id="target-1", isolation="caller_managed"),
            evidence_dir="/tmp/evidence",
        )
        self.assertEqual(request.claims, [])
        archive = EvidenceArchiveRequest(
            now=at(1),
            run_id="run-1",
            intent_id="intent-1",
            attempt_id="att-1",
            session_id="sess-1",
            workspace_dir="/work",
            target=TargetBinding(target_id="target-1", isolation="caller_managed"),
            observations=[],
            max_files=16,
            max_file_bytes=1024,
            max_total_bytes=4096,
        )
        self.assertEqual(archive.max_files, 16)
        provision = ProvisionRequest(
            run_id="run-1",
            task=Task(id="task-1", objective="x"),
            target=TargetSpec(id="target-1", isolation="caller_managed"),
        )
        self.assertEqual(provision.metadata, {})
        self.assertEqual(dataclass_dict(Completion()), {})


if __name__ == "__main__":
    unittest.main()
