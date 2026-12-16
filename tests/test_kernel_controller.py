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
    SCOPE_REASON_RESOLVED_OUT_OF_SCOPE,
    SCOPE_REASON_TARGET_REBOUND,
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


class CountingIDs(FakeIDs):
    def __init__(self) -> None:
        super().__init__()
        self.entity_kinds: list[str] = []

    def new_entity_id(self, run_id: str, kind: str) -> str:
        with self._lock:
            self._next += 1
            self.entity_kinds.append(kind)
            return f"{run_id}:{kind}:{self._next}"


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


def propose_from_goal(request, call):
    """Propose one Intent sourced from the goal, which the DAG gate refuses."""
    from red_harness.core import IntentProposal, ReasonReport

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


def stagnating_policy():
    """A policy that retries an unusable proposal until the Run stagnates."""
    policy = make_policy()
    policy.exploration.stagnation_rounds = 2
    policy.exploration.planner_heartbeat = 0.01
    policy.exploration.max_reasoner_failures = 20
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
    accept_pattern: str = "",
) -> Spec:
    return Spec(
        task=Task(
            id="task-1",
            objective="test the authorized target",
            accept_pattern=accept_pattern,
        ),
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

    def run_spec(self, spec: Spec, timeout: float = 15.0, **runner_overrides):
        runner = self.make_runner(**runner_overrides)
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

    # -- scope fixtures ----------------------------------------------------
    def mcl_target(self) -> TargetSpec:
        return TargetSpec(
            id="target-1",
            isolation="caller_managed",
            addresses=["127.0.0.1:8080"],
        )

    def mcl_scope(self, classes=None, rate=0) -> ScopeManifest:
        scope = ScopeManifest(
            id="scope-mcl",
            authorization_ref="LAB-MCL",
            cidrs=["127.0.0.1/32"],
            ports=[8080],
            allowed_classes=classes or ["info"],
            max_rate_per_minute=rate,
        )
        scope.validate()
        return scope

    def dns_target(self) -> TargetSpec:
        return TargetSpec(
            id="target-1",
            isolation="caller_managed",
            addresses=["rebind.test:8080"],
        )

    def dns_scope(self, *, cidrs=None, rate=0) -> ScopeManifest:
        scope = ScopeManifest(
            id="scope-dns",
            authorization_ref="LAB-DNS",
            cidrs=cidrs or ["127.0.0.1/32"],
            domains=["rebind.test"],
            ports=[8080],
            allowed_classes=["info"],
            max_rate_per_minute=rate,
        )
        scope.validate()
        return scope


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
        """A DAG-rejected proposal must not consume an Intent identity."""
        policy = stagnating_policy()
        reason = ScriptedReason(propose_from_goal)
        ids = CountingIDs()
        run, result = self.run_spec(
            make_spec(reason, NegativeExplore(), policy=policy), ids=ids
        )

        self.assertEqual(result.outcome, Outcome.STAGNATED)
        self.assertNotIn("intent", ids.entity_kinds)
        self.assertEqual(self.events_of(run.id, RecordType.INTENT_PROPOSED), [])
        retired = self.events_of(run.id, RecordType.REASON_REJECTED)
        self.assertTrue(retired)
        self.assertTrue(
            any(
                "confirmed fact" in decode_record(record).get("error", "")
                for record in retired
            )
        )

    def test_a_rejected_report_is_shown_to_the_next_round(self) -> None:
        """The refusal, not just the board, reaches the next Reason turn.

        A rejected report does not change the board, so a planner woken on the
        same situation repeats the same mistake. Feeding the error into
        ``recent_failures`` is what lets the retry differ.
        """
        policy = stagnating_policy()
        reason = ScriptedReason(propose_from_goal)
        run, result = self.run_spec(
            make_spec(reason, NegativeExplore(), policy=policy)
        )

        self.assertEqual(result.outcome, Outcome.STAGNATED)
        self.assertGreaterEqual(len(reason.seen), 2)
        later = reason.seen[1]
        self.assertTrue(
            any("report rejected" in item for item in later.recent_failures),
            later.recent_failures,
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

    def test_verifier_rejection_is_not_reasked_at_finalization(self) -> None:
        """The first refusal must stand: no second verdict on the same evidence.

        The objective check stops exploration on a refusal. Finalization used
        to call the verifier again because only complete acceptances were
        cached, so a flaky verifier could flip one Run from failed to
        succeeded without any new evidence.
        """

        class RefuseThenAccept:
            def __init__(self) -> None:
                self.calls = 0

            def verify(self, _request):
                self.calls += 1
                if self.calls == 1:
                    return Verdict(
                        success=False,
                        level=VerificationLevel.NONE,
                        message="not confirmed",
                    )
                return Verdict(
                    success=True,
                    level=VerificationLevel.OBSERVED,
                    message="confirmed on retry",
                )

        verifier = RefuseThenAccept()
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
        self.assertEqual(verifier.calls, 1)
        self.assertEqual(len(self.events_of(run.id, RecordType.VERIFIER_COMPLETED)), 1)
        completed = self.events_of(run.id, RecordType.VERIFIER_COMPLETED)[0]
        self.assertFalse(completed.payload["verdict"].get("success", False))
        self.store.verify_chain(run.id)

    def test_harvest_reasks_a_stale_verifier_refusal(self) -> None:
        """Harvested evidence invalidates a cached refusal from the objective check.

        The executor writes flag.txt but its finding archives only evidence.txt,
        so the objective check's verifier sees no flag and refuses. Harvest runs
        during finalization; the refusal was reached on the older evidence and
        must not decide the Run once the harvested artefact is archived.
        """

        class FlagAwareVerifier:
            def __init__(self) -> None:
                self.calls = 0
                self.saw_flag: list[bool] = []

            def verify(self, request):
                self.calls += 1
                found = False
                for root, _dirs, files in os.walk(request.evidence_dir):
                    for name in files:
                        try:
                            with open(os.path.join(root, name), "rb") as handle:
                                data = handle.read()
                        except OSError:
                            continue
                        if b"flag{" in data:
                            found = True
                self.saw_flag.append(found)
                if found:
                    return Verdict(
                        success=True,
                        level=VerificationLevel.OBSERVED,
                        complete=True,
                        message="flag accepted",
                    )
                return Verdict(
                    success=False,
                    level=VerificationLevel.NONE,
                    message="no flag-shaped string found",
                )

        def flag_executor_session(request):
            def build(session: ScriptedSession) -> None:
                write_file(session.workspace_dir, "evidence.txt", "no signal")
                write_file(session.workspace_dir, "flag.txt", "flag{harvested-at-finish}\n")
                write_file(session.workspace_dir, "report.json", "{}")

            return ScriptedSession(request.workspace_dir, on_prompt=build)

        verifier = FlagAwareVerifier()
        spec = make_spec(
            ScriptedReason(intent_then_proof),
            FoundExplore(),
            verifier=verifier,
            verifier_digest="test-verifier-digest",
            accept_pattern=r"flag\{[^}]+\}",
        )
        spec.executor = AgentSpec(
            id="executor", runtime=FakeRuntime(flag_executor_session)
        )
        run, result = self.run_spec(spec)

        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertIsNotNone(result.verdict)
        self.assertTrue(result.verdict.success)
        self.assertEqual(verifier.calls, 2)
        self.assertEqual(verifier.saw_flag, [False, True])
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


class EnforcementPointTests(ControllerTestCase):
    """I9/I10/I11 must fail closed at the point they claim to enforce."""

    def propose(self, *targets):
        """Propose one Intent per planner turn.

        A report carrying more Intents than the free slot is rejected as a
        whole, so a rate-limit test has to queue the second proposal behind
        the first attempt rather than send both at once.
        """
        from red_harness.core import IntentProposal, ReasonReport

        def respond(request, call):
            if call > len(targets):
                return ReasonReport(board_revision=request.board_revision)
            return ReasonReport(
                board_revision=request.board_revision,
                intents=[
                    IntentProposal(
                        from_ids=["origin"],
                        description=f"probe {targets[call - 1]}",
                        class_="info",
                        target=targets[call - 1],
                    )
                ],
            )

        return ScriptedReason(respond)

    def start_and_cancel(self, spec, resolver, wait_for: str, timeout: float = 8.0):
        runner = self.make_runner(resolver=resolver)
        self.addCleanup(runner.close)
        run = runner.start(spec)
        deadline = time.time() + timeout
        while time.time() < deadline:
            if self.events_of(run.id, wait_for):
                break
            time.sleep(0.01)
        run.cancel()
        return run, run.wait(timeout)

    def test_resolved_name_outside_the_envelope_is_denied(self) -> None:
        policy = make_policy()
        policy.exploration.stagnation_rounds = 1
        run, result = self.run_spec(
            make_spec(
                self.propose("rebind.test:8080"),
                NegativeExplore(),
                policy=policy,
                target=self.dns_target(),
                scope=self.dns_scope(cidrs=["127.0.0.1/32"]),
            ),
            resolver=lambda host, port: ("10.0.0.5",),
        )

        # The resolver answers with an address the manifest never authorised.
        denials = self.events_of(run.id, RecordType.INTENT_DENIED)
        self.assertEqual(len(denials), 1, denials)
        self.assertEqual(denials[0].payload["reason"], SCOPE_REASON_RESOLVED_OUT_OF_SCOPE)
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_STARTED), [])
        self.assertEqual(self.events_of(run.id, RecordType.INTENT_PINNED), [])
        self.assertEqual(result.intents, [])

    def test_pinned_name_is_recorded_before_dispatch(self) -> None:
        policy = make_policy()
        run, _result = self.run_spec(
            make_spec(
                self.propose("rebind.test:8080"),
                NegativeExplore(),
                policy=policy,
                target=self.dns_target(),
                scope=self.dns_scope(),
            ),
            resolver=lambda host, port: ("127.0.0.1",),
        )

        pinned = self.events_of(run.id, RecordType.INTENT_PINNED)
        self.assertEqual(len(pinned), 1, pinned)
        target = pinned[0].payload["targets"][0]
        self.assertEqual(target["host"], "rebind.test")
        self.assertEqual(target["port"], 8080)
        self.assertEqual(target["addresses"], ["127.0.0.1"])
        self.assertTrue(target["resolved_at"])
        self.assertEqual(len(self.events_of(run.id, RecordType.ATTEMPT_STARTED)), 1)

    def test_rebound_name_is_refused_at_dispatch(self) -> None:
        answers = iter([("127.0.0.1",), ("127.0.0.2",)])

        def resolver(host, port):
            try:
                return next(answers)
            except StopIteration:
                return ("127.0.0.2",)

        policy = make_policy()
        policy.exploration.stagnation_rounds = 2
        policy.exploration.planner_heartbeat = 0.01
        run, _result = self.run_spec(
            make_spec(
                self.propose("rebind.test:8080"),
                NegativeExplore(),
                policy=policy,
                target=self.dns_target(),
                scope=self.dns_scope(cidrs=["127.0.0.0/24"]),
            ),
            resolver=resolver,
        )

        denials = self.events_of(run.id, RecordType.INTENT_DENIED)
        self.assertEqual(len(denials), 1, denials)
        self.assertEqual(denials[0].payload["reason"], SCOPE_REASON_TARGET_REBOUND)
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_STARTED), [])
        self.assertEqual(len(self.events_of(run.id, RecordType.INTENT_ABANDONED)), 1)

    def test_rate_limit_refuses_a_second_dispatch(self) -> None:
        policy = make_policy()
        policy.exploration.max_total_intents = 2
        policy.exploration.stagnation_rounds = 1
        run, _result = self.start_and_cancel(
            make_spec(
                self.propose("127.0.0.1:8080", "127.0.0.1:8080"),
                NegativeExplore(),
                policy=policy,
                target=self.mcl_target(),
                scope=self.mcl_scope(rate=1),
            ),
            resolver=None,
            wait_for=RecordType.SCOPE_RATE_LIMITED,
        )

        self.assertEqual(len(self.events_of(run.id, RecordType.ATTEMPT_STARTED)), 1)
        limited = self.events_of(run.id, RecordType.SCOPE_RATE_LIMITED)
        self.assertGreaterEqual(len(limited), 1)
        self.assertEqual(limited[0].payload["limit"], 1)
        self.assertGreater(limited[0].payload["retry_after"], 0)

    def test_budget_preflight_refuses_before_any_call(self) -> None:
        policy = make_policy()
        policy.budget.max_tokens = 100
        policy.budget.max_tokens_per_call = 200
        reason = self.propose("127.0.0.1:8080")
        run, result = self.run_spec(
            make_spec(
                reason,
                NegativeExplore(),
                policy=policy,
                target=self.mcl_target(),
                scope=self.mcl_scope(),
            )
        )

        refused = self.events_of(run.id, RecordType.BUDGET_REFUSED)
        self.assertEqual(len(refused), 1, refused)
        self.assertIn("per-call 200", refused[0].payload["error"])
        self.assertEqual(result.outcome, Outcome.FAILED)
        self.assertEqual(reason.calls, 0)
        self.assertEqual(self.events_of(run.id, RecordType.ATTEMPT_STARTED), [])


class PinRestoreTests(unittest.TestCase):
    """A pin recorded before a restart must still refuse a rebound name."""

    def _record(self, payload):
        from types import SimpleNamespace

        return SimpleNamespace(type=RecordType.INTENT_PINNED, payload=payload)

    def test_journal_pin_refuses_a_rebind(self) -> None:
        from types import SimpleNamespace

        from red_harness.core import ResolvedTarget
        from red_harness.kernel.controller_attempts import (
            _AttemptsMixin,
            pins_from_journal,
        )

        pins = pins_from_journal(
            [
                self._record(
                    {
                        "intent_id": "intent-1",
                        "targets": [
                            {
                                "host": "rebind.test",
                                "port": 8080,
                                "addresses": ["127.0.0.1"],
                                "resolved_at": "2026-12-13T00:00:00Z",
                            }
                        ],
                    }
                )
            ]
        )
        rebound = (
            ResolvedTarget(
                host="rebind.test",
                port=8080,
                addresses=("10.0.0.9",),
                resolved_at=datetime(2026, 12, 13, tzinfo=timezone.utc),
            ),
        )
        reason = _AttemptsMixin._rebind_reason(
            SimpleNamespace(_pins=pins),
            SimpleNamespace(id="intent-1"),
            rebound,
        )
        self.assertEqual(reason, SCOPE_REASON_TARGET_REBOUND)

    def test_omitted_port_restores_as_zero(self) -> None:
        from red_harness.kernel.controller_attempts import pins_from_journal

        pins = pins_from_journal(
            [
                self._record(
                    {
                        "intent_id": "intent-1",
                        "targets": [
                            {
                                "host": "rebind.test",
                                "addresses": ["127.0.0.1"],
                                "resolved_at": "2026-12-13T00:00:00Z",
                            }
                        ],
                    }
                )
            ]
        )
        self.assertEqual(pins["intent-1"][0].port, 0)

    def test_malformed_pin_fails_closed(self) -> None:
        from red_harness.kernel.controller_attempts import pins_from_journal
        from red_harness.kernel.controller_types import ControllerError

        with self.assertRaises(ControllerError):
            pins_from_journal(
                [self._record({"intent_id": "intent-1", "targets": [{}]})]
            )


class SchedulingParityTests(ControllerTestCase):
    """The paper's three task kinds must be visible in the journal."""

    def test_bootstrap_then_reason_and_explore_are_recorded(self) -> None:
        reason = ScriptedReason(intent_then_proof)
        run, _result = self.run_spec(make_spec(reason, FoundExplore()))

        started = self.events_of(run.id, RecordType.REASON_STARTED)
        self.assertGreaterEqual(len(started), 2, started)
        # The first planning round has only the origin fact: bootstrap.
        self.assertEqual(started[0].payload["task_kind"], "bootstrap")
        # Once an attempt has yielded a fact, later rounds are Reason.
        self.assertEqual(started[1].payload["task_kind"], "reason")

        claimed = self.events_of(run.id, RecordType.INTENT_CLAIMED)
        self.assertEqual(len(claimed), 1, claimed)
        self.assertEqual(claimed[0].payload["task_kind"], "explore")


class TimeoutDecisionTests(unittest.TestCase):
    """``_decide`` must return the same 4-tuple shape on every branch.

    The timed-out branch used to hand back ``judge_on_timeout``'s three-value
    result unchanged, so the unpack in ``_finish`` raised ValueError and a Run
    whose late verifier verdict was a success finalized as ``failed``. The live
    bench hit it: a flag was recovered and the Run still reported failure.
    """

    def _controller(self, judged, phase="running", advance_error=None, policy=None):
        from unittest import mock

        from red_harness.core import State
        from red_harness.kernel.controller_finish import _FinishMixin

        state = State(run_id="run-1", phase=phase)
        writer = mock.Mock()
        writer.state_snapshot.return_value = state
        if advance_error is not None:
            writer.advance.side_effect = advance_error

        controller = _FinishMixin.__new__(_FinishMixin)
        controller.timed_out = True
        controller.writer = writer
        controller.stop = mock.Mock()
        controller.stop.is_set.return_value = False
        controller._now = lambda: AT
        controller.policy = policy or default_run_policy()
        controller.control_error = lambda: None
        controller.budget_error = lambda: None
        with mock.patch(
            "red_harness.kernel.controller_finish.objective_module.judge_on_timeout",
            return_value=judged,
        ):
            return controller._decide(), writer

    def test_judged_timeout_is_widened_to_four_values(self):
        from red_harness.core import Verdict

        verdict = Verdict(success=True, authority="verifier")
        result, writer = self._controller(("succeeded", verdict, ""))
        self.assertEqual(len(result), 4)
        outcome, got, message, error = result
        self.assertEqual(outcome, "succeeded")
        self.assertIs(got, verdict)
        self.assertEqual(message, "")
        self.assertIsNone(error)

    def test_a_judged_success_advances_the_phase(self):
        """A success verdict cannot finalize from ``running``.

        The deadline exits the loop before the goal-candidate transition runs,
        so the timeout path has to cross into ``verifying`` itself.
        """
        from red_harness.core import Verdict

        verdict = Verdict(success=True, authority="verifier")
        result, writer = self._controller(("succeeded", verdict, ""))
        self.assertEqual(result[0], "succeeded")
        self.assertEqual(writer.advance.call_count, 1)

    def test_an_already_verifying_run_is_not_advanced_again(self):
        from red_harness.core import Verdict

        verdict = Verdict(success=True, authority="verifier")
        result, writer = self._controller(
            ("succeeded", verdict, ""), phase="verifying"
        )
        self.assertEqual(result[0], "succeeded")
        writer.advance.assert_not_called()

    def test_a_judged_success_below_the_required_level_fails_closed(self):
        """The deadline path must not bypass ``min_level_for_success``."""
        from red_harness.core import Verdict, VerificationLevel, VerificationPolicy

        policy = default_run_policy()
        policy.verification = VerificationPolicy(
            min_level_for_success=VerificationLevel.OBSERVED
        )
        verdict = Verdict(
            success=True, authority="verifier", level=VerificationLevel.NONE
        )
        result, _writer = self._controller(("succeeded", verdict, ""), policy=policy)
        self.assertEqual(result[0], "failed")
        self.assertFalse(verdict.success)
        self.assertIn("below the required", str(result[2]))

    def test_a_refused_transition_fails_closed(self):
        from red_harness.core import HarnessError, Verdict

        verdict = Verdict(success=True, authority="verifier")
        result, _writer = self._controller(
            ("succeeded", verdict, ""),
            advance_error=HarnessError("stagnated run cannot request verification"),
        )
        self.assertEqual(result[0], "failed")
        self.assertIn("stagnated", str(result[3]))

    def test_unjudged_timeout_still_times_out(self):
        outcome, verdict, message, error = self._controller(None)[0]
        self.assertEqual(outcome, "timed_out")
        self.assertIsNone(verdict)
        self.assertIn("wall time", message)
        self.assertIsNotNone(error)


class TeardownBoundTests(unittest.TestCase):
    """Finalization must not block on an adapter that never answers.

    A settled pi process can sit idle on stdin and never acknowledge ``abort``.
    An unbounded wait there hangs ``_finish`` forever: the wall-clock guard runs
    in the controller loop, which has already exited, so nothing releases the
    container or finalizes the journal.
    """

    class _Session:
        def __init__(self, error=None, close_error=None) -> None:
            self.abort_calls = []
            self.closed = 0
            self._error = error
            self._close_error = close_error

        def abort(self, timeout=None):
            self.abort_calls.append(timeout)
            if self._error is not None:
                raise self._error

        def close(self):
            self.closed += 1
            if self._close_error is not None:
                raise self._close_error

    class _LegacySession:
        """A session implementing the older no-argument ``abort`` contract."""

        def __init__(self) -> None:
            self.aborted = 0
            self.closed = 0

        def abort(self):
            self.aborted += 1

        def close(self):
            self.closed += 1

    def _controller(self, sessions, abort_timeout=5.0):
        from red_harness.core import default_run_policy
        from red_harness.kernel.controller_finish import _FinishMixin

        controller = _FinishMixin.__new__(_FinishMixin)
        controller.sessions = sessions
        controller.session_ids = list(sessions)
        controller.policy = default_run_policy()
        controller.policy.exploration.abort_timeout = abort_timeout
        return controller

    def test_a_no_argument_abort_is_still_called(self):
        """A protocol-conforming session must not fail teardown with TypeError."""
        session = self._LegacySession()
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(errors, [])
        self.assertEqual(session.aborted, 1)
        self.assertEqual(session.closed, 1)

    def test_a_builtin_timeout_is_not_a_cleanup_failure(self):
        session = self._Session(error=TimeoutError())
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(errors, [])
        self.assertEqual(session.closed, 1)

    def test_abort_is_bounded(self):
        session = self._Session()
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(session.abort_calls, [5.0])
        self.assertEqual(session.closed, 1)
        self.assertEqual(errors, [])

    def test_a_timed_out_abort_is_not_a_cleanup_failure(self):
        """The abort timeout is expected; close() still releases the process."""
        session = self._Session(error=RuntimeError("pi command 'abort' timed out"))
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(errors, [])
        self.assertEqual(session.closed, 1)

    def test_other_abort_errors_are_recorded_and_close_still_runs(self):
        session = self._Session(error=RuntimeError("pipe is broken"))
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(len(errors), 1)
        self.assertIn("abort session s1", str(errors[0]))
        self.assertEqual(session.closed, 1)

    def test_policy_abort_timeout_sets_the_bound(self):
        session = self._Session()
        self._controller({"s1": session}, abort_timeout=2.5)._cleanup_sessions()
        self.assertEqual(session.abort_calls, [2.5])

    def test_close_errors_are_reported(self):
        session = self._Session(close_error=RuntimeError("kill failed"))
        errors = self._controller({"s1": session})._cleanup_sessions()
        self.assertEqual(len(errors), 1)
        self.assertIn("close session s1", str(errors[0]))


class ClaimIdNormalizationTests(unittest.TestCase):
    """A prefixed reference to a real fact must not burn the failure budget.

    The prompt lists the origin fact as bare ``origin`` but shows every other
    entity as ``<run-id>:...`` in the graph section, so a planner can write
    ``<run-id>:origin``. That id names nothing; a naive check rejected it three
    times and stagnated a Run holding a usable proposal.
    """

    def _controller(self, run_id="run-1"):
        from red_harness.core import Claim, ClaimKind
        from red_harness.journal import Board
        from red_harness.kernel.controller_setup import _SetupMixin

        board = Board(run_id=run_id)
        board.claims = [
            Claim(id="origin", run_id=run_id, task_id="t", kind=ClaimKind.ORIGIN, description="objective", created_at=AT),
            Claim(id=f"{run_id}:claim:7", run_id=run_id, task_id="t", kind=ClaimKind.FINDING, description="finding", created_at=AT),
        ]
        controller = _SetupMixin.__new__(_SetupMixin)
        controller.id = run_id
        return controller, board

    def test_prefixed_origin_is_rewritten_to_the_stored_id(self):
        controller, board = self._controller()
        self.assertEqual(controller._canonical_claim_id(board, "run-1:origin"), "origin")

    def test_prefixed_finding_is_unchanged(self):
        controller, board = self._controller()
        self.assertEqual(
            controller._canonical_claim_id(board, "run-1:claim:7"), "run-1:claim:7"
        )

    def test_unknown_id_is_not_invented(self):
        controller, board = self._controller()
        for raw in ("run-1:origin-missing", "other-run-1:origin", "goal"):
            with self.subTest(raw=raw):
                self.assertEqual(controller._canonical_claim_id(board, raw), raw)


if __name__ == "__main__":
    unittest.main()
