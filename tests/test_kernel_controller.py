"""End-to-end kernel controller tests.

Ported (focused) from the Go kernel suite: ``kernel_test.go``,
``concurrent_test.go``, ``scope_gate_test.go``, ``fact_gate_test.go`` and
``evidence_shared_test.go``. They drive the real :class:`Controller` through
the real :class:`Runner` with a temp SQLite ``V5Store`` and scripted agent
sessions; only the agent runtime, workspace session transport and artifact
blob port are fakes. No Docker is required.
"""

from __future__ import annotations

import hashlib
import io
import os
import queue
import tempfile
import threading
import time
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from red_harness.agent import AgentEvent, AgentEventKind
from red_harness.core import (
    Artifact,
    FactProposal,
    HarnessError,
    Outcome,
    Phase,
    ScopeManifest,
    TargetSpec,
    Task,
    Usage,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
    default_run_policy,
)
from red_harness.journal import RecordType, decode_record
from red_harness.kernel.config import AgentSpec, Config, Spec
from red_harness.kernel.runner import Runner
from red_harness.runtime import OSWorkspace
from red_harness.store import V5Store

AT = datetime(2023, 11, 14, 22, 13, 20, tzinfo=timezone.utc)


# --- fakes --------------------------------------------------------------------


class FakeClock:
    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._tick = 0

    def now(self) -> datetime:
        with self._lock:
            self._tick += 1
            return AT + timedelta(milliseconds=self._tick)


class FakeIDs:
    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._next = 0

    def new_run_id(self) -> str:
        with self._lock:
            self._next += 1
            return f"run-{self._next}"


class FakeSecrets:
    def lookup_env(self, name: str) -> tuple[str, bool]:
        return "", False


class ArtifactStore:
    """Test artifact store: content-addressed blobs over a real V5Store.

    The Python ``V5Store`` does not yet implement the artifact-writer port, so
    the kernel tests wrap one. Every other method is delegated unchanged.
    """

    def __init__(self, store: V5Store) -> None:
        self._store = store
        self.blobs: dict[str, bytes] = {}
        self.tamper = False

    def __getattr__(self, name: str):
        return getattr(self._store, name)

    def put(self, artifact_input) -> Artifact:
        content = artifact_input.content
        if hasattr(content, "read"):
            content = content.read()
        data = bytes(content)
        sha = hashlib.sha256(data).hexdigest()
        self.blobs[sha] = data
        return Artifact(
            id=sha,
            run_id=artifact_input.run_id,
            attempt_id=artifact_input.attempt_id,
            session_id=artifact_input.session_id,
            name=artifact_input.name,
            media_type=artifact_input.media_type,
            size=len(data),
            sha256=sha,
            redacted=False,
        )

    def open_artifact(self, sha: str):
        data = self.blobs.get(sha)
        if data is None:
            raise HarnessError(f"missing artifact {sha}")
        if self.tamper:
            data = b"tampered evidence"
        return io.BytesIO(data)

    def list_artifacts(self, run_id: str) -> list[Artifact]:
        return self._store.artifacts(run_id)


class ScriptedSession:
    """Minimal AgentSession: runs a prompt action, then settles."""

    def __init__(self, workspace_dir: str, on_prompt=None, delay: float = 0.0) -> None:
        self.workspace_dir = workspace_dir
        self.on_prompt = on_prompt
        self.delay = delay
        self._events: "queue.Queue[object]" = queue.Queue()
        self._lock = threading.Lock()
        self.calls = 0

    def prompt(self, text: str) -> None:
        with self._lock:
            self.calls += 1
        if self.on_prompt is not None:
            self.on_prompt(self)
        if self.delay > 0:
            time.sleep(self.delay)
        self._events.put(
            AgentEvent(type="turn_end", kind=AgentEventKind.MESSAGE, text="")
        )
        self._events.put(
            AgentEvent(type="agent_settled", kind=AgentEventKind.SETTLED)
        )

    def reset(self) -> None:
        return None

    def events(self):
        return self._events

    def logs(self):
        return None

    def usage(self) -> Usage:
        with self._lock:
            calls = self.calls
        return Usage(
            input_tokens=10 * calls,
            output_tokens=5 * calls,
            total_tokens=15 * calls,
            model_calls=calls,
            tool_calls=2 * calls,
            cost_usd=0.01 * calls,
        )

    def abort(self) -> None:
        return None

    def close(self) -> None:
        return None


class FakeRuntime:
    def __init__(self, factory) -> None:
        self._factory = factory

    def new_session(self, request):
        return self._factory(request)


def write_file(workspace: str, name: str, text: str) -> None:
    os.makedirs(workspace, mode=0o700, exist_ok=True)
    with open(os.path.join(workspace, name), "w", encoding="utf-8") as handle:
        handle.write(text)


def reason_session(request) -> ScriptedSession:
    return ScriptedSession(
        request.workspace_dir,
        on_prompt=lambda session: write_file(session.workspace_dir, "report.json", "{}"),
    )


def executor_session(request) -> ScriptedSession:
    def build(session: ScriptedSession) -> None:
        write_file(session.workspace_dir, "evidence.txt", "no signal")
        write_file(session.workspace_dir, "report.json", "{}")

    return ScriptedSession(request.workspace_dir, on_prompt=build)


# --- scripted strategies ------------------------------------------------------


def observed_claim_id(claims):
    for claim in claims:
        if claim.observation_ids or claim.artifact_ids:
            return claim.id
    return ""


class ScriptedReason:
    def __init__(self, respond) -> None:
        self._lock = threading.Lock()
        self.calls = 0
        self.seen = []
        self.respond = respond

    def prompt(self, request) -> str:
        return "reason"

    def parse(self, request, turn):
        with self._lock:
            self.calls += 1
            call = self.calls
        self.seen.append(request)
        return self.respond(request, call)


def intent_then_candidate(request, call):
    """Propose one Intent, then ask for verification once evidence exists."""
    from red_harness.core import GoalCandidate, IntentProposal, ReasonReport

    if call == 1:
        return ReasonReport(
            board_revision=request.board_revision,
            intents=[
                IntentProposal(
                    from_ids=["origin"],
                    description="probe the target",
                    class_="info",
                )
            ],
        )
    evidence = observed_claim_id(request.claims)
    if not evidence:
        return ReasonReport(board_revision=request.board_revision)
    return ReasonReport(
        board_revision=request.board_revision,
        goal_candidate=GoalCandidate(
            from_ids=[evidence], description="the evidence satisfies the goal"
        ),
    )


def intent_then_proof(request, call):
    """Propose one Intent, then prove the goal from the archived claim."""
    from red_harness.core import GoalProof, IntentProposal, ReasonReport

    if call == 1:
        return ReasonReport(
            board_revision=request.board_revision,
            intents=[
                IntentProposal(
                    from_ids=["origin"],
                    description="probe the target",
                    class_="info",
                )
            ],
        )
    evidence = observed_claim_id(request.claims)
    if not evidence:
        return ReasonReport(board_revision=request.board_revision)
    return ReasonReport(
        board_revision=request.board_revision,
        proofs=[
            GoalProof(
                goal_id="goal",
                evidence_id=evidence,
                reason="the finding proves the goal",
            )
        ],
    )


class FoundExplore:
    """Conclude a finding claim backed by evidence.txt.

    A negative claim cannot prove a goal (``_validate_evidence_node`` refuses
    it), so the proof fixtures need an affirmative observation. This class
    keeps ``NegativeExplore`` available for the tests that specifically cover
    the negative-claim rules.
    """

    def execute_prompt(self, request) -> str:
        return "explore"

    def conclude_prompt(self, request) -> str:
        return "conclude"

    def parse(self, request, turn):
        from red_harness.core import AttemptReport, ClaimProposal, ObservationProposal

        return AttemptReport(
            intent_id=request.intent.id,
            phase="concluded",
            claim=ClaimProposal(
                kind="finding",
                description="the target returned a distinctive response",
                observation_refs=["obs-1"],
            ),
            observations=[
                ObservationProposal(
                    local_id="obs-1",
                    kind="test.result",
                    summary="distinctive response",
                    target=request.target.target_id,
                    evidence_files=["evidence.txt"],
                )
            ],
        )


class NegativeExplore:
    """Conclude a negative claim backed by evidence.txt."""

    def execute_prompt(self, request) -> str:
        return "explore"

    def conclude_prompt(self, request) -> str:
        return "conclude"

    def parse(self, request, turn):
        from red_harness.core import AttemptReport, ClaimProposal, ObservationProposal

        return AttemptReport(
            intent_id=request.intent.id,
            phase="concluded",
            claim=ClaimProposal(
                kind="negative",
                description="no signal",
                observation_refs=["obs-1"],
            ),
            observations=[
                ObservationProposal(
                    local_id="obs-1",
                    kind="test.result",
                    summary="no signal",
                    target=request.target.target_id,
                    evidence_files=["evidence.txt"],
                )
            ],
        )


class FactExplore(FoundExplore):
    def __init__(self, fact: FactProposal) -> None:
        self.fact = fact

    def parse(self, request, turn):
        report = super().parse(request, turn)
        report.observations[0].facts = [self.fact]
        return report


class SharedEvidenceExplore(FoundExplore):
    def parse(self, request, turn):
        from red_harness.core import (
            AttemptReport,
            ClaimProposal,
            FactProposal,
            ObservationProposal,
        )

        return AttemptReport(
            intent_id=request.intent.id,
            phase="concluded",
            claim=ClaimProposal(
                kind="finding",
                description="the same response proves two things",
                observation_refs=["obs-1", "obs-2"],
            ),
            observations=[
                ObservationProposal(
                    local_id="obs-1",
                    kind="http_probe",
                    summary="status",
                    target=request.target.target_id,
                    evidence_files=["evidence.txt"],
                    facts=[
                        FactProposal(
                            kind="endpoint",
                            subject="10.0.0.1:80",
                            predicate="status",
                            value="200",
                            taint="clean",
                            evidence_files=["evidence.txt"],
                        )
                    ],
                ),
                ObservationProposal(
                    local_id="obs-2",
                    kind="http_probe",
                    summary="body",
                    target=request.target.target_id,
                    evidence_files=["evidence.txt"],
                ),
            ],
        )


class FakeVerifier:
    def __init__(self, verdict: Verdict) -> None:
        self._lock = threading.Lock()
        self.calls = 0
        self.verdict = verdict

    def verify(self, request) -> Verdict:
        with self._lock:
            self.calls += 1
        return self.verdict


# --- spec / runner fixtures ---------------------------------------------------


def make_policy():
    policy = default_run_policy()
    policy.exploration.max_attempts_per_intent = 1
    policy.exploration.max_total_intents = 8
    policy.exploration.engine_poll_interval = 0.005
    policy.exploration.max_reasoner_wall_time = 5.0
    policy.exploration.max_wall_time_per_attempt = 5.0
    policy.exploration.conclude_timeout = 1.0
    policy.exploration.drain_timeout = 0.5
    policy.exploration.max_reasoner_failures = 2
    return policy


def make_spec(
    reason,
    explore,
    *,
    verifier=None,
    verifier_digest="",
    policy=None,
    target: TargetSpec | None = None,
    scope: ScopeManifest | None = None,
) -> Spec:
    return Spec(
        task=Task(id="task-1", objective="test the authorized target"),
        target=target
        or TargetSpec(
            id="target-1",
            isolation="caller_managed",
            addresses=["10.0.0.1:80"],
        ),
        policy=policy or make_policy(),
        scope=scope,
        reasoner=AgentSpec(id="reasoner", runtime=FakeRuntime(reason_session)),
        executor=AgentSpec(id="executor", runtime=FakeRuntime(executor_session)),
        reason_strategy=reason,
        explore_strategy=explore,
        verifier=verifier,
        verifier_digest=verifier_digest,
    )


class ControllerTestCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.path = Path(self.tmp.name) / "harness.db"
        self.base_store = V5Store.open_fresh(self.path)
        self.store = ArtifactStore(self.base_store)
        self.clock = FakeClock()
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(self._close_store)

    def _close_store(self) -> None:
        try:
            self.base_store.close()
        except Exception:
            pass

    def make_runner(self, **overrides) -> Runner:
        defaults = dict(
            store=self.store,
            clock=self.clock,
            ids=FakeIDs(),
            secrets=FakeSecrets(),
            workspace=OSWorkspace(),
            workspace_root=self.tmp.name,
            max_sessions=8,
            close_timeout=5.0,
            finalize_timeout=5.0,
        )
        defaults.update(overrides)
        return Runner(Config(**defaults))

    def run_spec(self, spec: Spec, timeout: float = 15.0):
        runner = self.make_runner()
        # Close the runner only after the test has inspected the journal; the
        # cleanup order (LIFO) puts this before the store close added in setUp.
        self.addCleanup(runner.close)
        run = runner.start(spec)
        try:
            result = run.wait(timeout)
        except TimeoutError:
            run.cancel()
            self.fail(f"run {run.id} did not finish within {timeout}s")
        return run, result

    def events_of(self, run_id: str, record_type: str) -> list:
        return [
            record
            for record in self.store.events(run_id)
            if record.type == record_type
        ]


# --- tests --------------------------------------------------------------------


class KernelLifecycleTests(ControllerTestCase):
    def test_graph_authority_succeeds_without_verifier(self) -> None:
        reason = ScriptedReason(intent_then_proof)
        run, result = self.run_spec(make_spec(reason, FoundExplore()))

        self.assertEqual(result.phase, Phase.TERMINAL)
        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertIsNotNone(result.verdict)
        self.assertTrue(result.verdict.success)
        self.assertEqual(result.verdict.authority, VerdictAuthority.GRAPH)
        self.assertEqual(result.verdict.level, VerificationLevel.OBSERVED)
        self.assertEqual(len(result.claims), 3)  # origin, goal, negative
        self.assertEqual(len(result.intents), 1)
        self.assertEqual(len(result.attempts), 1)
        self.assertEqual(len(result.observations), 1)
        self.assertEqual(len(result.artifacts), 1)
        self.assertGreater(result.usage.total_tokens, 0)
        self.assertEqual(self.event_types(run.id).count("graph.goal.met"), 1)
        self.assertFalse(self.events_of(run.id, RecordType.VERIFIER_COMPLETED))
        self.assertGreaterEqual(reason.calls, 2)
        self.store.verify_chain(run.id)

        from red_harness.review import review_run

        review = review_run(self.path, run.id)
        self.assertEqual(review["proof_artifacts"], 1)
        self.assertIn("proof_artifact_invalid", review["issues"])
        with self.base_store._conn as conn:
            conn.executemany(
                "INSERT INTO artifact_blobs(sha256,size,data,created_at) VALUES(?,?,?,0)",
                [(digest, len(data), data) for digest, data in self.store.blobs.items()],
            )
        self.assertEqual(review_run(self.path, run.id)["issues"], [])
        with self.base_store._conn as conn:
            conn.execute("DROP TRIGGER artifact_blobs_no_update")
            conn.execute("UPDATE artifact_blobs SET data=?", (b"altered",))
        self.assertIn("proof_artifact_invalid", review_run(self.path, run.id)["issues"])

    def test_intent_triggered_by_a_non_fact_is_rejected(self) -> None:
        """Intentest DAG gate: the goal node is not a verified fact."""
        from red_harness.core import IntentProposal, ReasonReport

        def propose_from_goal(request, call):
            return ReasonReport(
                board_revision=request.board_revision,
                intents=[
                    IntentProposal(
                        from_ids=["goal"],
                        description="probe the target",
                        class_="info",
                    )
                ],
            )

        policy = make_policy()
        policy.exploration.stagnation_rounds = 2
        policy.exploration.planner_heartbeat = 0.01
        policy.exploration.max_reasoner_failures = 20
        reason = ScriptedReason(propose_from_goal)
        run, result = self.run_spec(
            make_spec(reason, NegativeExplore(), policy=policy)
        )

        self.assertEqual(result.outcome, Outcome.STAGNATED)
        self.assertEqual(self.events_of(run.id, RecordType.INTENT_PROPOSED), [])
        retired = self.events_of(run.id, RecordType.REASON_REJECTED)
        self.assertTrue(retired)
        self.assertTrue(
            any(
                "confirmed fact" in decode_record(record).get("error", "")
                for record in retired
            )
        )

    def test_verify_rejects_a_partial_verifier_verdict(self) -> None:
        """``complete=false`` blocks the graph authority's success.

        The arena bridge answers ``success=true`` plus ``progress=1/3`` for a
        multi-flag task: one flag landed, two did not. A proven graph plus a
        satisfied verifier is normally enough to close the Run, but the
        verifier still says the objective is unfinished.

        ``check_objective`` normally consumes a partial verdict and sends the
        planner back to work; setting the partial-round ceiling to zero makes
        the loop exit straight into ``_verify``, which is the branch that turns
        a proven graph into a terminal success.
        """
        from red_harness.kernel import objective as objective_module

        previous = objective_module.DEFAULT_MAX_PARTIAL_ROUNDS
        objective_module.DEFAULT_MAX_PARTIAL_ROUNDS = 0
        self.addCleanup(
            setattr, objective_module, "DEFAULT_MAX_PARTIAL_ROUNDS", previous
        )

        verifier = FakeVerifier(
            Verdict(
                success=True,
                level=VerificationLevel.OBSERVED,
                complete=False,
                progress="1/3",
                message="accepted 1 of 3",
            )
        )
        policy = make_policy()
        policy.exploration.planner_heartbeat = 0.01
        policy.exploration.max_reasoner_failures = 20
        policy.exploration.max_total_intents = 20
        run, result = self.run_spec(
            make_spec(
                ScriptedReason(intent_then_proof),
                FoundExplore(),
                verifier=verifier,
                verifier_digest="test-verifier-digest",
                policy=policy,
            )
        )

        self.assertEqual(result.outcome, Outcome.FAILED)
        self.assertIn("partial 1/3", result.error)
        self.assertIsNone(result.verdict)
        # The verifier really answered; the Run failed because the objective
        # was incomplete, not because the check was skipped.
        self.assertEqual(verifier.calls, 1)
        self.store.verify_chain(run.id)

    def test_partial_verdict_wakes_the_planner_without_heartbeat(self) -> None:
        """A partial verdict must not idle when ``planner_heartbeat`` is off.

        ``check_objective`` clears ``goal_candidate``; with the heartbeat
        disabled and no new observation the situation signature never changes,
        so without an explicit wake the loop would wait forever.
        """
        verifier = FakeVerifier(
            Verdict(
                success=True,
                level=VerificationLevel.OBSERVED,
                complete=False,
                progress="1/3",
                message="accepted 1 of 3",
            )
        )
        policy = make_policy()
        policy.exploration.planner_heartbeat = 0
        policy.exploration.stagnation_rounds = 2
        policy.exploration.max_reasoner_failures = 20
        reason = ScriptedReason(intent_then_candidate)
        run, result = self.run_spec(
            make_spec(
                reason,
                NegativeExplore(),
                verifier=verifier,
                verifier_digest="test-verifier-digest",
                policy=policy,
            )
        )

        self.assertIn(result.outcome, (Outcome.FAILED, Outcome.STAGNATED))
        self.assertNotEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertGreaterEqual(len(self.events_of(run.id, RecordType.OBJECTIVE_PARTIAL)), 1)

    def test_verifier_authority_succeeds_when_graph_has_no_proof(self) -> None:
        verifier = FakeVerifier(
            Verdict(
                success=True,
                level=VerificationLevel.OBSERVED,
                message="verified",
            )
        )
        reason = ScriptedReason(intent_then_candidate)
        run, result = self.run_spec(
            make_spec(
                reason,
                NegativeExplore(),
                verifier=verifier,
                verifier_digest="test-verifier-digest",
            )
        )

        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertIsNotNone(result.verdict)
        self.assertTrue(result.verdict.success)
        self.assertEqual(result.verdict.authority, VerdictAuthority.VERIFIER)
        self.assertEqual(verifier.calls, 1)
        self.assertEqual(len(self.events_of(run.id, RecordType.VERIFIER_STARTED)), 1)
        self.assertEqual(len(self.events_of(run.id, RecordType.VERIFIER_COMPLETED)), 1)
        self.store.verify_chain(run.id)

    def test_verifier_rejection_fails_the_run(self) -> None:
        verifier = FakeVerifier(
            Verdict(success=False, message="not confirmed", level=VerificationLevel.NONE)
        )
        reason = ScriptedReason(intent_then_candidate)
        run, result = self.run_spec(
            make_spec(
                reason,
                NegativeExplore(),
                verifier=verifier,
                verifier_digest="test-verifier-digest",
            )
        )

        self.assertEqual(result.outcome, Outcome.FAILED)
        self.assertIsNotNone(result.verdict)
        self.assertFalse(result.verdict.success)
        self.assertIn("not confirmed", result.error)
        self.assertGreaterEqual(verifier.calls, 1)
        self.store.verify_chain(run.id)

    def event_types(self, run_id: str) -> list[str]:
        return [record.type for record in self.store.events(run_id)]


class StagnationTests(ControllerTestCase):
    def test_empty_planner_stagnates_without_verifying(self) -> None:
        from red_harness.core import ReasonReport

        reason = ScriptedReason(
            lambda request, call: ReasonReport(board_revision=request.board_revision)
        )
        policy = make_policy()
        policy.exploration.stagnation_rounds = 2
        policy.exploration.planner_heartbeat = 0.01
        verifier = FakeVerifier(Verdict(success=True))
        _, result = self.run_spec(
            make_spec(
                reason,
                NegativeExplore(),
                verifier=verifier,
                verifier_digest="test-verifier-digest",
                policy=policy,
            )
        )

        self.assertEqual(result.outcome, Outcome.STAGNATED)
        self.assertEqual(verifier.calls, 0)
        self.assertGreaterEqual(reason.calls, 2)


class ScopeGateTests(ControllerTestCase):
    def mcl_scope(self, classes=None) -> ScopeManifest:
        scope = ScopeManifest(
            id="scope-mcl",
            authorization_ref="LAB-MCL",
            cidrs=["127.0.0.1/32"],
            ports=[8080],
            allowed_classes=classes or ["info"],
        )
        scope.validate()
        return scope

    def mcl_target(self) -> TargetSpec:
        return TargetSpec(
            id="target-1",
            isolation="caller_managed",
            addresses=["127.0.0.1:8080"],
        )

    def test_out_of_scope_intent_is_denied_before_it_gets_an_identity(self) -> None:
        from red_harness.core import GoalCandidate, IntentProposal, ReasonReport

        def respond(request, call):
            if call > 1:
                return ReasonReport(
                    board_revision=request.board_revision,
                    goal_candidate=GoalCandidate(
                        from_ids=["origin"], description="no further direction"
                    ),
                )
            return ReasonReport(
                board_revision=request.board_revision,
                intents=[
                    IntentProposal(
                        from_ids=["origin"],
                        description="ssh into 10.0.0.5",
                        class_="info",
                        target="10.0.0.5:22",
                    )
                ],
            )

        policy = make_policy()
        policy.exploration.stagnation_rounds = 1
        run, result = self.run_spec(
            make_spec(
                ScriptedReason(respond),
                NegativeExplore(),
                policy=policy,
                target=self.mcl_target(),
                scope=self.mcl_scope(),
            )
        )

        self.assertEqual(result.outcome, Outcome.STAGNATED)
        denials = self.events_of(run.id, RecordType.INTENT_DENIED)
        self.assertEqual(len(denials), 1)
        payload = denials[0].payload
        self.assertEqual(payload["reason"], "out_of_scope")
        self.assertEqual(payload["target"], "10.0.0.5:22")
        self.assertEqual(payload["class"], "info")
        self.assertTrue(payload["scope_digest"])
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_STARTED), [])
        self.assertEqual(self.events_of(run.id, RecordType.INTENT_PROPOSED), [])
        self.assertEqual(result.intents, [])
        self.store.verify_chain(run.id)

    def test_disallowed_class_is_denied(self) -> None:
        from red_harness.core import GoalCandidate, IntentProposal, ReasonReport

        def respond(request, call):
            if call > 1:
                return ReasonReport(
                    board_revision=request.board_revision,
                    goal_candidate=GoalCandidate(
                        from_ids=["origin"], description="stop"
                    ),
                )
            return ReasonReport(
                board_revision=request.board_revision,
                intents=[
                    IntentProposal(
                        from_ids=["origin"],
                        description="exploit the login form",
                        class_="exploit",
                        target="http://127.0.0.1:8080/login",
                    )
                ],
            )

        policy = make_policy()
        policy.exploration.stagnation_rounds = 1
        run, _ = self.run_spec(
            make_spec(
                ScriptedReason(respond),
                NegativeExplore(),
                policy=policy,
                target=self.mcl_target(),
                scope=self.mcl_scope(classes=["info"]),
            )
        )
        denials = self.events_of(run.id, RecordType.INTENT_DENIED)
        self.assertEqual(len(denials), 1)
        self.assertEqual(denials[0].payload["reason"], "class_not_allowed")
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_STARTED), [])


class EvidenceTests(ControllerTestCase):
    def test_fact_without_provenance_is_dropped_not_fatal(self) -> None:
        explore = FactExplore(
            FactProposal(
                kind="endpoint",
                subject="http://127.0.0.1:8080/login",
                predicate="method",
                value="POST",
                evidence_files=["not-archived.txt"],
            )
        )
        reason = ScriptedReason(intent_then_proof)
        run, result = self.run_spec(
            make_spec(reason, explore, verifier=None)
        )

        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_FAILED), [])
        rejections = self.events_of(run.id, RecordType.FACT_REJECTED)
        self.assertEqual(len(rejections), 1)
        self.assertIn("not-archived.txt", rejections[0].payload["reason"])
        self.assertEqual(len(result.observations), 1)
        self.assertEqual(result.observations[0].facts, [])

    def test_shared_evidence_is_archived_once(self) -> None:
        reason = ScriptedReason(intent_then_proof)
        run, result = self.run_spec(
            make_spec(reason, SharedEvidenceExplore(), verifier=None)
        )

        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertNotIn("duplicate artifact", result.error)
        self.assertEqual(len(self.events_of(run.id, RecordType.ARTIFACT_STORED)), 1)
        self.assertEqual(len(self.events_of(run.id, RecordType.OBSERVATION_CREATED)), 2)
        self.assertEqual(len(result.observations), 2)
        first, second = result.observations
        self.assertEqual(len(first.evidence), 1)
        self.assertEqual(len(second.evidence), 1)
        self.assertEqual(first.evidence[0].id, second.evidence[0].id)

    def test_tampered_proof_artifact_fails_closed(self) -> None:
        self.store.tamper = True
        reason = ScriptedReason(intent_then_proof)
        run, result = self.run_spec(make_spec(reason, FoundExplore()))

        self.assertEqual(result.outcome, Outcome.FAILED)
        self.assertTrue(result.verdict is None or not result.verdict.success)
        self.assertIn("content hash", result.error)
        self.store.tamper = False
        self.store.verify_chain(run.id)


class HintAndCancelTests(ControllerTestCase):
    def test_hint_file_becomes_a_graph_node_seen_by_the_planner(self) -> None:
        reason = ScriptedReason(intent_then_proof)
        spec = make_spec(reason, FoundExplore())
        spec.policy.exploration.hint_file = "hint.txt"

        hint_written = threading.Event()

        def hint_runtime_factory(request):
            run_root = os.path.dirname(request.workspace_dir)
            if not hint_written.is_set():
                write_file(run_root, "hint.txt", "try the /admin path")
                hint_written.set()
            return reason_session(request)

        spec.reasoner = AgentSpec(
            id="reasoner", runtime=FakeRuntime(hint_runtime_factory)
        )
        run, result = self.run_spec(spec)

        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        hints = self.events_of(run.id, RecordType.NODE_CREATED)
        hint_nodes = [r for r in hints if r.payload["node"]["kind"] == "hint"]
        self.assertEqual(len(hint_nodes), 1)
        self.assertIn("/admin", hint_nodes[0].payload["node"]["payload"]["description"])
        self.assertTrue(reason.seen)
        self.assertIn("hint", [node.kind for node in reason.seen[0].nodes])

    def test_cancel_finalizes_cancelled(self) -> None:
        reason = ScriptedReason(intent_then_proof)
        spec = make_spec(reason, FoundExplore())
        runner = self.make_runner()
        try:
            run = runner.start(spec)
            deadline = time.monotonic() + 10
            saw_reason = False
            while time.monotonic() < deadline:
                try:
                    record = run.events().get(timeout=0.05)
                except queue.Empty:
                    continue
                if record.type == RecordType.REASON_STARTED:
                    saw_reason = True
                    break
            self.assertTrue(saw_reason, "reason.started was not observed")
            run.cancel()
            result = run.wait(10)
            self.assertEqual(result.outcome, Outcome.CANCELLED)
            state = self.store.state(run.id)
            self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.CANCELLED))
        finally:
            runner.close()


if __name__ == "__main__":
    unittest.main()
