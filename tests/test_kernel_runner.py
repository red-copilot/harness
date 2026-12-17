"""Runner lifecycle/resume tests ported from engine/kernel/kernel_test.go."""

from __future__ import annotations

import tempfile
import threading
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path
from types import SimpleNamespace

from test_proof_fixtures import proof_items

from red_harness.core import (
    Claim,
    ClaimKind,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    Outcome,
    Phase,
    State,
    TargetSpec,
    Task,
    Transition,
    TransitionKind,
    Verdict,
    VerdictAuthority,
    dataclass_dict,
    default_run_policy,
)
from red_harness.journal import Board, RecordType, new_record
from red_harness.kernel.config import AgentSpec, Config, Spec, run_session_count
from red_harness.kernel.entries import Entry
from red_harness.kernel.runner import Runner
from red_harness.kernel.writer import Writer
from red_harness.redaction import Redactor
from red_harness.store import V5Store

AT = datetime(2023, 11, 14, 22, 13, 20, tzinfo=timezone.utc)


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


class FakeWorkspace:
    pass


class FakeVerifier:
    pass


def make_spec(*, verifier: object | None = None, verifier_digest: str = "") -> Spec:
    policy = default_run_policy()
    return Spec(
        task=Task(id="task-1", objective="test the authorized target"),
        target=TargetSpec(
            id="target-1",
            isolation="caller_managed",
            addresses=["10.0.0.1:80"],
        ),
        policy=policy,
        reasoner=AgentSpec(id="reasoner", runtime=object()),
        executor=AgentSpec(id="executor", runtime=object()),
        verifier=verifier,
        verifier_digest=verifier_digest,
    )


def verified_spec() -> Spec:
    return make_spec(verifier=FakeVerifier(), verifier_digest="test-verifier-digest")


# --- scripted controllers -----------------------------------------------------


class SuccessController:
    def __init__(self, context) -> None:
        self.context = context

    def drive(self) -> None:
        writer = self.context.writer
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))
        writer.append(
            None,
            *[
                Entry(typ, payload)
                for typ, payload in proof_items(writer.run_id, self.context.runner.clock.now())
            ],
        )
        writer.advance(Transition(kind=TransitionKind.GOAL_CANDIDATE, at=None))
        verdict = Verdict(authority=VerdictAuthority.VERIFIER, success=True)
        self.context.verdict = verdict
        writer.finalize(None, Outcome.SUCCEEDED, verdict=verdict)

    def cancel(self) -> None:
        pass


class CancelController:
    def __init__(self, context) -> None:
        self.context = context
        self.started = threading.Event()

    def drive(self) -> None:
        self.context.writer.advance(Transition(kind=TransitionKind.START, at=None))
        self.started.set()
        while not self.context.cancel_event.wait(0.01):
            pass
        self.context.writer.finalize(None, Outcome.CANCELLED, "cancelled")

    def cancel(self) -> None:
        pass


class ResumeCancelController:
    """Waits on a resumed (already running) Run without transitioning on start."""

    def __init__(self, context) -> None:
        self.context = context
        self.started = threading.Event()

    def drive(self) -> None:
        self.started.set()
        while not self.context.cancel_event.wait(0.01):
            pass
        self.context.writer.finalize(None, Outcome.CANCELLED, "cancelled")

    def cancel(self) -> None:
        pass


class ResumeController:
    def __init__(self, context) -> None:
        self.context = context
        self.snapshot = None

    def drive(self) -> None:
        self.context.writer.resume(None)
        self.snapshot = self.context.writer.board_snapshot()
        self.context.writer.finalize(None, Outcome.STAGNATED, "resumed")

    def cancel(self) -> None:
        pass


class CleanupController:
    def __init__(self, context) -> None:
        self.context = context

    def drive(self) -> None:
        writer = self.context.writer
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))
        writer.append(
            None,
            *[
                Entry(typ, payload)
                for typ, payload in proof_items(writer.run_id, self.context.runner.clock.now())
            ],
            Entry(RecordType.CLEANUP_FAILED, {"error": "close refused"}),
        )
        writer.advance(Transition(kind=TransitionKind.GOAL_CANDIDATE, at=None))
        verdict = Verdict(authority=VerdictAuthority.VERIFIER, success=True)
        self.context.verdict = verdict
        writer.finalize(None, Outcome.SUCCEEDED, verdict=verdict)

    def cancel(self) -> None:
        pass


class UnbufferedController:
    """Finishes nothing; used for wait-timeout coverage."""

    def __init__(self, context) -> None:
        self.context = context

    def drive(self) -> None:
        while not self.context.cancel_event.wait(0.01):
            pass
        self.context.writer.finalize(None, Outcome.CANCELLED, "cancelled")

    def cancel(self) -> None:
        pass


# --- seeding ------------------------------------------------------------------


def seed_running(store: V5Store, spec: Spec, clock: FakeClock, run_id: str = "run-1") -> None:
    now = clock.now()
    redactor = Redactor()
    manifest = redactor.seal_manifest(spec.manifest(run_id, now)).manifest
    digest = manifest.digest()
    record = new_record(
        run_id,
        1,
        RecordType.RUN_CREATED,
        now,
        {
            "task_id": manifest.task.id,
            "target_id": manifest.target.id,
            "manifest_digest": digest,
            "reasoner_id": manifest.reasoner.id,
            "executor_id": manifest.executor.id,
        },
        digest,
    )
    state = store.create(manifest, [record], state=State(run_id=run_id, phase=Phase.QUEUED))
    writer = Writer(store, redactor, clock, manifest, digest, state, Board(run_id=run_id))
    writer.advance(Transition(kind=TransitionKind.START, at=None))
    at = clock.now()
    writer.append(
        at,
        Entry(
            RecordType.CLAIM_CREATED,
            {"claim": dataclass_dict(Claim(id="origin", run_id=run_id, task_id="task-1", kind=ClaimKind.ORIGIN, description="goal", created_at=at))},
        ),
        Entry(
            RecordType.NODE_CREATED,
            {"node": dataclass_dict(Node(id="origin", run_id=run_id, kind=NodeKind.FACT, state=NodeState.CONFIRMED, created_at=at, updated_at=at))},
        ),
    )
    writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))
    at = clock.now()
    intent = Intent(
        id="intent-1",
        run_id=run_id,
        from_claim_ids=["origin"],
        description="probe",
        state=IntentState.OPEN,
        created_at=at,
    )
    attempt = IntentAttempt(
        id="attempt-1",
        run_id=run_id,
        intent_id="intent-1",
        session_id="executor",
        phase=IntentAttemptPhase.RUNNING,
        started_at=at,
    )
    writer.append(
        at,
        Entry(
            RecordType.CLAIM_CREATED,
            {"claim": dataclass_dict(Claim(id="goal", run_id=run_id, task_id="task-1", kind=ClaimKind.GOAL, description="goal", created_at=at))},
        ),
        Entry(
            RecordType.NODE_CREATED,
            {"node": dataclass_dict(Node(id="goal", run_id=run_id, kind=NodeKind.GOAL, state=NodeState.OPEN, created_at=at, updated_at=at))},
        ),
        Entry(RecordType.INTENT_PROPOSED, {"intent": dataclass_dict(intent)}),
        Entry(
            RecordType.NODE_CREATED,
            {"node": dataclass_dict(Node(id="intent-1", run_id=run_id, kind=NodeKind.INTENT, state=NodeState.RUNNING, created_at=at, updated_at=at))},
        ),
        Entry(
            RecordType.INTENT_CLAIMED,
            {"intent_id": "intent-1", "executor_id": "executor", "at": dataclass_dict(at)},
        ),
        Entry(RecordType.ATTEMPT_STARTED, {"attempt": dataclass_dict(attempt)}),
    )


class RunnerTestCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.path = Path(self.tmp.name) / "harness.db"
        self.store = V5Store.open_fresh(self.path)
        self.clock = FakeClock()
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(self._close_store)

    def _close_store(self) -> None:
        try:
            self.store.close()
        except Exception:
            pass

    def make_runner(self, factory, **overrides) -> Runner:
        defaults = dict(
            store=self.store,
            clock=self.clock,
            ids=FakeIDs(),
            secrets=FakeSecrets(),
            workspace=FakeWorkspace(),
            workspace_root=self.tmp.name,
            close_timeout=5.0,
            finalize_timeout=5.0,
            controller_factory=factory,
        )
        defaults.update(overrides)
        return Runner(Config(**defaults))


class SecretEnvironmentTests(RunnerTestCase):
    def test_start_snapshots_each_secret_name_once_for_redaction_and_sessions(self) -> None:
        class Secrets:
            def __init__(self):
                self.calls = []

            def lookup_env(self, name):
                self.calls.append(name)
                return f"value-{name}", True

        secrets = Secrets()
        runner = self.make_runner(SuccessController, secrets=secrets)
        spec = verified_spec()
        spec.secret_env = ["shared", "secret"]
        spec.reasoner.env_from = ["shared", "reasoner"]
        spec.executor.env_from = ["executor", "secret"]
        run = runner.start(spec)
        run.wait(5)
        self.assertCountEqual(secrets.calls, ["shared", "secret", "reasoner", "executor"])
        self.assertEqual(len(secrets.calls), len(set(secrets.calls)))
        self.assertTrue(run._active.writer.redactor.contains("value-shared"))
        self.assertEqual(run._active.secret_env_snapshot["secret"], "value-secret")
        runner.close()

    def test_direct_verifier_env_values_enter_the_redactor(self) -> None:
        from red_harness.adapters.verify import Command

        verifier = Command(path="/bin/true", env=["TOKEN=direct-secret"])
        spec = make_spec(verifier=verifier, verifier_digest=verifier.binding_digest())
        runner = self.make_runner(SuccessController)
        self.assertTrue(runner.redactor_for(spec).contains("direct-secret"))
        runner.close()

    def test_secret_lookup_error_fails_before_create_without_leaking_error(self) -> None:
        class Secrets:
            def lookup_env(self, _name):
                raise RuntimeError("private-secret-value")

        runner = self.make_runner(SuccessController, secrets=Secrets())
        spec = verified_spec()
        spec.secret_env = ["SECRET"]
        with self.assertRaisesRegex(HarnessError, "secret environment lookup failed") as caught:
            runner.start_with_id(spec, "safe-id")
        self.assertNotIn("private-secret-value", str(caught.exception))
        self.assertEqual(self.store.list_runs(10), [])
        runner.close()


class StartLifecycleTests(RunnerTestCase):
    def test_start_persists_run_created_and_finalizes(self) -> None:
        runner = self.make_runner(SuccessController)
        run = runner.start(verified_spec())
        result = run.wait(5)
        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertEqual(result.phase, Phase.TERMINAL)
        self.assertIsNotNone(result.verdict)
        self.assertEqual(result.verdict.authority, VerdictAuthority.VERIFIER)

        state = self.store.state(run.id)
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.SUCCEEDED))
        self.store.verify_chain(run.id)
        records = self.store.events(run.id)
        self.assertEqual(records[0].type, RecordType.RUN_CREATED)
        self.assertEqual(records[0].payload["manifest_digest"], self.store.manifest(run.id).digest())
        self.assertIn(RecordType.RUN_FINALIZED, [record.type for record in records])
        runner.close()

    def test_events_stream_publishes_writer_records(self) -> None:
        runner = self.make_runner(SuccessController)
        run = runner.start(verified_spec())
        run.wait(5)
        seen = []
        while not run.events().empty():
            seen.append(run.events().get_nowait())
        self.assertIn(RecordType.RUN_PHASE, [record.type for record in seen])
        self.assertIn(RecordType.RUN_FINALIZED, [record.type for record in seen])
        runner.close()

    def test_start_with_id_keeps_the_selected_run_id(self) -> None:
        runner = self.make_runner(SuccessController)
        run = runner.start_with_id(verified_spec(), "control-run-1")
        self.assertEqual(run.id, "control-run-1")
        result = run.wait(5)
        self.assertEqual(result.run_id, "control-run-1")
        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        runner.close()

    def test_start_with_id_rejects_unsafe_identities(self) -> None:
        runner = self.make_runner(SuccessController)
        for unsafe in ("", " run-1", "../run", "run/1", ".", ".."):
            with self.assertRaises(HarnessError):
                runner.start_with_id(verified_spec(), unsafe)
        runner.close()

    def test_start_rejects_an_invalid_spec(self) -> None:
        runner = self.make_runner(SuccessController)
        spec = verified_spec()
        spec.task = Task(id="", objective="x")
        with self.assertRaises(HarnessError):
            runner.start(spec)
        runner.close()

    def test_start_rejects_a_run_that_needs_more_sessions(self) -> None:
        spec = verified_spec()
        spec.policy.exploration.max_concurrent_attempts = 3  # 1 planner + 3
        self.assertEqual(run_session_count(spec.policy), 4)
        runner = self.make_runner(SuccessController, max_sessions=3)
        with self.assertRaises(HarnessError):
            runner.start(spec)
        runner.close()

    def test_default_stub_controller_fails_closed(self) -> None:
        runner = Runner(
            Config(
                store=self.store,
                clock=self.clock,
                ids=FakeIDs(),
                secrets=FakeSecrets(),
                workspace=FakeWorkspace(),
                workspace_root=self.tmp.name,
                close_timeout=5.0,
                finalize_timeout=5.0,
            )
        )
        run = runner.start(verified_spec())
        result = run.wait(5)
        self.assertEqual(result.outcome, Outcome.FAILED)
        self.assertEqual(self.store.state(run.id).outcome, Outcome.FAILED)
        runner.close()


class CancellationTests(RunnerTestCase):
    def test_cancel_finalizes_cancelled(self) -> None:
        created = []

        def factory(context):
            controller = CancelController(context)
            created.append(controller)
            return controller

        runner = self.make_runner(factory)
        run = runner.start(verified_spec())
        self.assertTrue(created[0].started.wait(5))
        run.cancel()
        result = run.wait(5)
        self.assertEqual(result.outcome, Outcome.CANCELLED)
        state = self.store.state(run.id)
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.CANCELLED))
        runner.close()

    def test_wait_timeout_raises_without_losing_the_run(self) -> None:
        created = []

        def factory(context):
            controller = UnbufferedController(context)
            created.append(controller)
            return controller

        runner = self.make_runner(factory)
        run = runner.start(verified_spec())
        with self.assertRaises(TimeoutError):
            run.wait(0.05)
        run.cancel()
        self.assertEqual(run.wait(5).outcome, Outcome.CANCELLED)
        runner.close()

    def test_close_cancels_live_runs(self) -> None:
        runner = self.make_runner(CancelController)
        run = runner.start(verified_spec())
        runner.close()
        self.assertTrue(run.done.is_set())
        self.assertEqual(run.wait(0).outcome, Outcome.CANCELLED)


class TerminalPersistenceTests(RunnerTestCase):
    def test_wait_raises_when_the_terminal_write_cannot_be_persisted(self) -> None:
        class BrokenFinalizeStore:
            def __init__(self, inner):
                self._inner = inner

            def __getattr__(self, name):
                return getattr(self._inner, name)

            def finalize(self, *args, **kwargs):
                raise HarnessError("disk unavailable")

        store = BrokenFinalizeStore(self.store)
        runner = self.make_runner(SuccessController, store=store)
        run = runner.start(verified_spec())

        with self.assertRaisesRegex(HarnessError, "disk unavailable"):
            run.wait(5)
        self.addCleanup(runner.close)


class ResumeTests(RunnerTestCase):
    def test_resume_normalizes_and_continues(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        created = []

        def factory(context):
            controller = ResumeController(context)
            created.append(controller)
            return controller

        runner = self.make_runner(factory)
        run = runner.resume("run-1", verified_spec())
        result = run.wait(5)
        self.assertEqual(result.outcome, Outcome.STAGNATED)

        snapshot = created[0].snapshot
        self.assertEqual(snapshot.intents[0].state, IntentState.OPEN)
        self.assertEqual(snapshot.attempts[0].phase, IntentAttemptPhase.INTERRUPTED)
        node = next(node for node in snapshot.nodes if node.id == "intent-1")
        self.assertEqual(node.state, NodeState.OPEN)

        replayed = self.store.replay("run-1")
        self.assertEqual(replayed.board.intents[0].state, IntentState.OPEN)
        self.assertEqual(replayed.board.attempts[0].phase, IntentAttemptPhase.INTERRUPTED)
        resumed = [r for r in self.store.events("run-1") if r.type == RecordType.RUN_RESUMED]
        self.assertEqual(len(resumed), 1)
        self.assertTrue(resumed[0].payload["normalizations"])
        self.store.verify_chain("run-1")
        runner.close()

    def test_resume_adopts_a_persisted_goal_candidate(self) -> None:
        """A proof batch that landed before a crash must keep the Run closed.

        ``mark_goal_candidate`` persists the candidate in the same write batch as
        the proof, while the phase stays ``running``. Resume has to adopt that
        flag, or the loop dispatches new work on a Run whose goal is met.
        """
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        state = writer.mark_goal_candidate(self.clock.now())
        self.assertTrue(state.goal_candidate)
        self.assertEqual(state.phase, Phase.RUNNING)
        self.assertTrue(self.store.state("run-1").goal_candidate)

        class Dummy:
            manifest = restored.manifest
            cached_verdict = None
            goal_candidate = False

            def _seed_rate_limiter(self) -> None:
                pass

            def _seed_pins(self) -> None:
                pass

            def _restore_objective_state(self) -> None:
                pass

            def _restore_cached_verdict(self) -> None:
                pass

        dummy = Dummy()
        _SetupMixin._adopt_persisted_state(dummy, state)
        self.assertTrue(dummy.goal_candidate)

    def test_resume_restores_the_last_integrity_checked_verifier_verdict(self) -> None:
        from red_harness.journal.verdict import verdict_digest, verdict_snapshot
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=False,
            level=1,
            message="refused before the crash",
        )
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        writer.append(
            self.clock.now(),
            Entry(
                RecordType.VERIFIER_COMPLETED,
                {
                    "verdict_sha256": verdict_digest(verdict),
                    "verdict": verdict_snapshot(verdict),
                },
            ),
        )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"
            cached_verdict = None

        dummy = Dummy()
        _SetupMixin._restore_cached_verdict(dummy)
        self.assertEqual(dummy.cached_verdict, verdict)

    def test_resume_does_not_cache_a_partial_verdict(self) -> None:
        from red_harness.journal.verdict import verdict_digest, verdict_snapshot
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            complete=False,
            progress="1/2",
            level=1,
        )
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        writer.append(
            self.clock.now(),
            Entry(
                RecordType.VERIFIER_COMPLETED,
                {
                    "verdict_sha256": verdict_digest(verdict),
                    "verdict": verdict_snapshot(verdict),
                },
            ),
        )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"
            cached_verdict = None

        dummy = Dummy()
        _SetupMixin._restore_cached_verdict(dummy)
        self.assertIsNone(dummy.cached_verdict)

    def test_resume_carries_the_partial_objective_rounds(self) -> None:
        """A restart must not hand the verifier a fresh partial allowance.

        ``ObjectiveState`` is process memory. Before this restore a crashed Run
        came back with ``rounds = 0``, so a verifier that keeps answering
        "partial" could keep the loop alive past the bound the policy set.
        """
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        for accepted, total, rounds in ((1, 3, 1), (2, 3, 2)):
            writer.append(
                self.clock.now(),
                Entry(
                    RecordType.OBJECTIVE_PARTIAL,
                    {"accepted": accepted, "total": total, "rounds": rounds},
                ),
            )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"

        dummy = Dummy()
        _SetupMixin._restore_objective_state(dummy)
        self.assertEqual(dummy.objective.rounds, 2)
        self.assertEqual(dummy.objective.accepted, 2)
        self.assertEqual(dummy.objective.total, 3)
        self.assertTrue(dummy.objective.checked)

    def test_resume_without_partial_records_starts_at_zero(self) -> None:
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"

        dummy = Dummy()
        _SetupMixin._restore_objective_state(dummy)
        self.assertEqual(dummy.objective.rounds, 0)
        self.assertFalse(dummy.objective.checked)

    def test_a_malformed_partial_record_fails_closed(self) -> None:
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        writer.append(
            self.clock.now(),
            Entry(RecordType.OBJECTIVE_PARTIAL, {"accepted": "two", "total": 3, "rounds": 1}),
        )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"

        with self.assertRaises(HarnessError):
            _SetupMixin._restore_objective_state(Dummy())

    def test_adopt_persisted_state_restores_the_objective_ledger(self) -> None:
        """The restore has to be wired into resume, not just available."""
        from red_harness.kernel.controller_setup import _SetupMixin
        from red_harness.kernel.objective import ObjectiveState

        seed_running(self.store, verified_spec(), self.clock)
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        writer.append(
            self.clock.now(),
            Entry(
                RecordType.OBJECTIVE_PARTIAL,
                {"accepted": 1, "total": 2, "rounds": 1},
            ),
        )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"
            manifest = restored.manifest
            objective = ObjectiveState()

            def _seed_rate_limiter(self) -> None:
                pass

            def _seed_pins(self) -> None:
                pass

            def _restore_objective_state(self) -> None:
                _SetupMixin._restore_objective_state(self)

            def _restore_cached_verdict(self) -> None:
                pass

        dummy = Dummy()
        _SetupMixin._adopt_persisted_state(dummy, self.store.state("run-1"))
        self.assertEqual(dummy.objective.rounds, 1)
        self.assertEqual(dummy.objective.total, 2)

    def test_resume_ignores_a_verdict_whose_digest_does_not_match(self) -> None:
        from red_harness.kernel.controller_setup import _SetupMixin

        seed_running(self.store, verified_spec(), self.clock)
        restored = self.store.replay("run-1")
        writer = Writer(
            self.store,
            Redactor(),
            self.clock,
            restored.manifest,
            restored.manifest.digest(),
            restored.state,
            restored.board,
        )
        writer.append(
            self.clock.now(),
            Entry(
                RecordType.VERIFIER_COMPLETED,
                {
                    "verdict_sha256": "0" * 64,
                    "verdict": {"success": True, "message": "forged"},
                },
            ),
        )

        class Dummy:
            runner = SimpleNamespace(store=self.store)
            id = "run-1"
            cached_verdict = None

        dummy = Dummy()
        _SetupMixin._restore_cached_verdict(dummy)
        self.assertIsNone(dummy.cached_verdict)

    def test_resume_rejects_a_terminal_run(self) -> None:
        runner = self.make_runner(SuccessController)
        run = runner.start(verified_spec())
        run.wait(5)
        with self.assertRaises(HarnessError) as raised:
            runner.resume(run.id, verified_spec())
        self.assertIn("terminal", str(raised.exception))
        runner.close()

    def test_concurrent_resume_is_exclusive(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        created = []

        def factory(context):
            controller = ResumeCancelController(context)
            created.append(controller)
            return controller

        runner = self.make_runner(factory)
        first = runner.resume("run-1", verified_spec())
        self.assertTrue(created[0].started.wait(5))
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", verified_spec())
        self.assertIn("already active", str(raised.exception))
        first.cancel()
        self.assertEqual(first.wait(5).outcome, Outcome.CANCELLED)
        runner.close()

    def test_resume_rejects_changed_agent_descriptor(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        runner = self.make_runner(SuccessController)
        changed = verified_spec()
        changed.reasoner.image = "other-image"
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", changed)
        self.assertIn("binding changed", str(raised.exception))
        runner.close()

    def test_resume_rejects_changed_verifier_digest(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        runner = self.make_runner(SuccessController)
        changed = verified_spec()
        changed.verifier_digest = "different-digest"
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", changed)
        self.assertIn("digest", str(raised.exception))
        runner.close()

    def test_resume_rejects_a_missing_verifier(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        runner = self.make_runner(SuccessController)
        changed = make_spec()
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", changed)
        self.assertIn("requires the same verifier", str(raised.exception))
        runner.close()

    def test_resume_rejects_a_verifier_added_to_an_unbound_manifest(self) -> None:
        seed_running(self.store, make_spec(), self.clock)
        runner = self.make_runner(SuccessController)
        changed = verified_spec()
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", changed)
        self.assertIn("cannot be added", str(raised.exception))
        runner.close()

    def test_resume_uses_the_persisted_manifest(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        overridden = verified_spec()
        overridden.task = Task(id="caller-task", objective="caller override")
        overridden.target = TargetSpec(id="caller-target", isolation="caller_managed")
        runner = self.make_runner(ResumeController)
        run = runner.resume("run-1", overridden)
        run.wait(5)
        manifest = self.store.manifest("run-1")
        self.assertEqual(manifest.task.id, "task-1")
        self.assertEqual(manifest.target.id, "target-1")
        runner.close()

    def test_damaged_snapshot_fails_closed(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        # Corrupt the persisted board revision so replay rejects the snapshot
        # instead of silently resuming from a mismatched one.
        self.store._conn.execute(
            "UPDATE run_state SET board_revision=999 WHERE run_id='run-1'",
        )
        runner = self.make_runner(SuccessController)
        with self.assertRaises(HarnessError) as raised:
            runner.resume("run-1", verified_spec())
        self.assertIn("replay run run-1", str(raised.exception))
        runner.close()


class CleanupAndRecoveryTests(RunnerTestCase):
    def test_cleanup_failure_is_recorded_but_does_not_mask_the_verdict(self) -> None:
        runner = self.make_runner(CleanupController)
        run = runner.start(verified_spec())
        result = run.wait(5)
        self.assertEqual(result.outcome, Outcome.SUCCEEDED)
        self.assertNotIn("close refused", result.error)
        records = self.store.events(run.id)
        cleanup = [record for record in records if record.type == RecordType.CLEANUP_FAILED]
        self.assertEqual(len(cleanup), 1)
        self.assertIn("refused", cleanup[0].payload["error"])
        runner.close()

    def test_recovery_guard_interrupts_non_terminal_runs(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        self.store.close()

        store = V5Store.open_writer(self.path)
        self.addCleanup(store.close)
        runner = Runner(
            Config(
                store=store,
                clock=self.clock,
                ids=FakeIDs(),
                secrets=FakeSecrets(),
                workspace=FakeWorkspace(),
                workspace_root=self.tmp.name,
                close_timeout=5.0,
                finalize_timeout=5.0,
                recovery_guard=lambda state: True,
            )
        )
        state = store.state("run-1")
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.INTERRUPTED))
        self.assertEqual(store.events("run-1")[-1].type, RecordType.RUN_INTERRUPTED)
        runner.close()

    def test_recovery_guard_veto_leaves_the_run_untouched(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        self.store.close()

        store = V5Store.open_writer(self.path)
        self.addCleanup(store.close)
        runner = Runner(
            Config(
                store=store,
                clock=self.clock,
                ids=FakeIDs(),
                secrets=FakeSecrets(),
                workspace=FakeWorkspace(),
                workspace_root=self.tmp.name,
                close_timeout=5.0,
                finalize_timeout=5.0,
                recovery_guard=lambda state: False,
            )
        )
        self.assertEqual(store.state("run-1").phase, Phase.RUNNING)
        runner.close()

    def test_abandoned_run_guard_interrupts_orphans_but_not_the_resume_target(self) -> None:
        """A killed batch left ``running`` Runs; a new process must close them.

        The live-bench symptom was seven databases stuck at ``phase=running``
        with no terminal record: the process holding the writer lock was killed,
        and nothing in the CLI ever passed a recovery guard, so the next start
        left them alone. Resuming is the one case where a non-terminal Run is
        intentional.
        """
        from red_harness.cli.main import _abandoned_run_guard

        guard = _abandoned_run_guard("run-1")

        class _State:
            def __init__(self, run_id: str) -> None:
                self.run_id = run_id

        self.assertFalse(guard(_State("run-1")))
        self.assertTrue(guard(_State("run-2")))

    def test_abandoned_run_guard_closes_an_orphan_in_the_store(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        self.store.close()

        from red_harness.cli.main import _abandoned_run_guard

        store = V5Store.open_writer(self.path)
        self.addCleanup(store.close)
        runner = Runner(
            Config(
                store=store,
                clock=self.clock,
                ids=FakeIDs(),
                secrets=FakeSecrets(),
                workspace=FakeWorkspace(),
                workspace_root=self.tmp.name,
                close_timeout=5.0,
                finalize_timeout=5.0,
                recovery_guard=_abandoned_run_guard("some-other-run"),
            )
        )
        self.assertEqual(
            (store.state("run-1").phase, store.state("run-1").outcome),
            (Phase.TERMINAL, Outcome.INTERRUPTED),
        )
        runner.close()

    def test_abandoned_run_guard_leaves_the_resume_target(self) -> None:
        seed_running(self.store, verified_spec(), self.clock)
        self.store.close()

        from red_harness.cli.main import _abandoned_run_guard

        store = V5Store.open_writer(self.path)
        self.addCleanup(store.close)
        runner = Runner(
            Config(
                store=store,
                clock=self.clock,
                ids=FakeIDs(),
                secrets=FakeSecrets(),
                workspace=FakeWorkspace(),
                workspace_root=self.tmp.name,
                close_timeout=5.0,
                finalize_timeout=5.0,
                recovery_guard=_abandoned_run_guard("run-1"),
            )
        )
        self.assertEqual(store.state("run-1").phase, Phase.RUNNING)
        runner.close()


if __name__ == "__main__":
    unittest.main()
