"""Single-writer kernel tests ported from engine/kernel/{atomic,concurrent,budget,cleanup}_test.go."""

from __future__ import annotations

import tempfile
import threading
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from test_proof_fixtures import proof_items

from red_harness.core import (
    Artifact,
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
    Observation,
    Outcome,
    Phase,
    State,
    TargetSpec,
    Task,
    Transition,
    TransitionKind,
    Usage,
    dataclass_dict,
    default_run_policy,
)
from red_harness.journal import (
    RESUME_NORMALIZATIONS,
    Board,
    RecordType,
    new_record,
)
from red_harness.kernel.config import AgentSpec, Spec
from red_harness.kernel.entries import Entry, observation_entries
from red_harness.kernel.safego import PanicError, is_panic, run_safely
from red_harness.kernel.writer import (
    ErrRunClosed,
    Writer,
    add_usage,
    clone_board,
    usage_at_least,
    usage_delta,
)
from red_harness.redaction import Redactor
from red_harness.store import StaleHead, TerminalRun, V5Store

AT = datetime(2023, 11, 14, 22, 13, 20, tzinfo=timezone.utc)


class FakeClock:
    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._tick = 0

    def now(self) -> datetime:
        with self._lock:
            self._tick += 1
            return AT + timedelta(milliseconds=self._tick)


def run_spec(known_secrets: list[str] | None = None) -> Spec:
    return Spec(
        task=Task(id="task-1", objective="test the authorized target"),
        target=TargetSpec(id="target-1", isolation="caller_managed", addresses=["10.0.0.1:80"]),
        policy=default_run_policy(),
        reasoner=AgentSpec(id="reasoner", runtime=object()),
        executor=AgentSpec(id="executor", runtime=object()),
        verifier=object(),
        verifier_digest="test-verifier-digest",
        known_secrets=list(known_secrets or []),
    )


def claim_dict(claim_id: str, kind: str = ClaimKind.ORIGIN, description: str = "goal") -> dict:
    return {
        "claim": dataclass_dict(
            Claim(
                id=claim_id,
                run_id="run-1",
                task_id="task-1",
                kind=kind,
                description=description,
                created_at=AT,
            )
        )
    }


def node_entry(node_id: str, kind: str, state: str, at: datetime) -> Entry:
    node = Node(
        id=node_id,
        run_id="run-1",
        kind=kind,
        state=state,
        created_at=at,
        updated_at=at,
    )
    return Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)})


def edge_entry(src: str, rel: str, dst: str, at: datetime) -> Entry:
    # Edges are not used in these seeds: the SQLite read model in this tree
    # cannot reload an Edge (store.decode_edge reads "from" while the dataclass
    # encoder emits "from_id"), which is a store-side defect outside this
    # task's write scope. See the task report.
    return Entry(
        RecordType.EDGE_CREATED,
        {
            "edge": {
                "run_id": "run-1",
                "from": src,
                "rel": rel,
                "to": dst,
                "created_at": dataclass_dict(at),
            }
        },
    )


def create_writer(store: V5Store, spec: Spec, clock: FakeClock, run_id: str = "run-1"):
    now = clock.now()
    redactor = Redactor(*spec.known_secrets)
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
    state = store.create(
        manifest,
        [record],
        state=State(run_id=run_id, phase=Phase.QUEUED),
    )
    writer = Writer(store, redactor, clock, manifest, digest, state, Board(run_id=run_id))
    return writer, manifest, digest


def seed_running(store: V5Store, spec: Spec, clock: FakeClock, run_id: str = "run-1") -> None:
    """Write a crashed Run whose intent is claimed by an in-flight attempt."""
    writer, _manifest, _digest = create_writer(store, spec, clock, run_id)
    writer.advance(Transition(kind=TransitionKind.START, at=None))
    at = clock.now()
    writer.append(
        at,
        Entry(RecordType.CLAIM_CREATED, claim_dict("origin")),
        node_entry("origin", NodeKind.FACT, NodeState.CONFIRMED, at),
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
            claim_dict("goal", ClaimKind.GOAL),
        ),
        node_entry("goal", NodeKind.GOAL, NodeState.OPEN, at),
        Entry(RecordType.INTENT_PROPOSED, {"intent": dataclass_dict(intent)}),
        node_entry("intent-1", NodeKind.INTENT, NodeState.RUNNING, at),
        Entry(
            RecordType.INTENT_CLAIMED,
            {"intent_id": "intent-1", "executor_id": "executor", "at": dataclass_dict(at)},
        ),
        Entry(
            RecordType.ATTEMPT_STARTED,
            {"attempt": dataclass_dict(attempt)},
        ),
    )


class WriterTestCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.path = Path(self.tmp.name) / "harness.db"
        self.store = V5Store.open_fresh(self.path)
        self.clock = FakeClock()
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(self.store.close)

    def writer(self, spec: Spec | None = None) -> Writer:
        writer, _manifest, _digest = create_writer(
            self.store, spec or run_spec(), self.clock
        )
        return writer

    def prove_goal(self, writer: Writer) -> None:
        at = self.clock.now()
        writer.append(
            at,
            *[Entry(typ, payload) for typ, payload in proof_items(writer.run_id, at)],
        )


class AtomicBatchTests(WriterTestCase):
    def test_failed_projection_leaves_state_and_board_unchanged(self) -> None:
        writer = self.writer()
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        state_before = writer.state_snapshot()
        board_before = writer.board_snapshot()
        head_before = self.store.state("run-1").head_seq
        events_before = len(self.store.events("run-1"))

        with self.assertRaises(HarnessError):
            writer.append(
                self.clock.now(),
                Entry(RecordType.CLAIM_CREATED, claim_dict("origin")),
                # Missing kind/description; the projection must reject it and
                # the earlier record in the batch must not be committed.
                Entry(RecordType.CLAIM_CREATED, {"claim": {"id": "broken"}}),
            )

        self.assertEqual(writer.state_snapshot(), state_before)
        self.assertEqual(len(writer.board_snapshot().claims), len(board_before.claims))
        self.assertEqual(self.store.state("run-1").head_seq, head_before)
        self.assertEqual(len(self.store.events("run-1")), events_before)

    def test_stale_head_fails_closed_without_adopting_state(self) -> None:
        writer = self.writer()
        stale_state = writer.state_snapshot()
        stale_board = writer.board_snapshot()
        stale = Writer(
            self.store,
            Redactor(),
            self.clock,
            writer.manifest,
            writer.digest,
            stale_state,
            stale_board,
        )

        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))

        with self.assertRaises(StaleHead):
            stale.advance(Transition(kind=TransitionKind.START, at=None))
        self.assertEqual(stale.state_snapshot().head_seq, stale_state.head_seq)
        self.assertEqual(self.store.state("run-1").head_seq, 3)

    def test_terminal_guard_rejects_append_and_second_finalize(self) -> None:
        writer = self.writer()
        writer.finalize(None, Outcome.FAILED, "boom")
        self.assertTrue(writer.closed_now())
        with self.assertRaises(ErrRunClosed):
            writer.append(self.clock.now(), Entry(RecordType.CONTEXT_TRUNCATED, {"dropped": 1}))
        with self.assertRaises(ErrRunClosed):
            writer.finalize(None, Outcome.FAILED, "again")

        state = self.store.state("run-1")
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.FAILED))
        late = new_record(
            "run-1",
            state.head_seq + 1,
            RecordType.RUN_STATE,
            self.clock.now(),
            {"usage": Usage()},
            state.head_hash,
        )
        with self.assertRaises(TerminalRun):
            self.store.append([late], expected_head=state.head_seq)

    def test_interrupted_finalize_writes_run_interrupted(self) -> None:
        writer = self.writer()
        writer.finalize(None, Outcome.INTERRUPTED, "operator")
        records = self.store.events("run-1")
        self.assertEqual(records[-1].type, RecordType.RUN_INTERRUPTED)
        self.assertEqual(records[-1].payload["reason"], "operator")
        self.assertEqual(self.store.state("run-1").outcome, Outcome.INTERRUPTED)


class LifecycleRecordTests(WriterTestCase):
    def test_advance_emits_phase_record_in_the_same_batch(self) -> None:
        writer = self.writer()
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        records = self.store.events("run-1")
        self.assertEqual([record.type for record in records[1:]], [RecordType.RUN_PHASE])
        self.assertEqual(records[-1].payload["from"], Phase.QUEUED)
        self.assertEqual(records[-1].payload["to"], Phase.PROVISIONING)
        self.assertEqual(self.store.state("run-1").phase, Phase.PROVISIONING)

    def test_success_finalize_persists_verdict_atomically(self) -> None:
        from red_harness.core import ClaimVerdict, Verdict, VerdictAuthority

        writer = self.writer()
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))
        self.prove_goal(writer)
        writer.advance(Transition(kind=TransitionKind.GOAL_CANDIDATE, at=None))
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER, success=True, score=100, level=2,
            complete=True, progress="3/3", claims=[ClaimVerdict("claim-a", 2, "observed")],
            evidence={"count": 3},
        )
        writer.finalize(None, Outcome.SUCCEEDED, verdict=verdict)

        state = self.store.state("run-1")
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, Outcome.SUCCEEDED))
        stored = self.store.verdict("run-1")
        self.assertIsNotNone(stored)
        self.assertTrue(stored.success)
        self.assertEqual(stored, verdict)
        self.assertIs(type(stored.score), int)
        self.assertEqual(self.store.final_verdict("run-1").digest, "verified")
        self.assertEqual(self.store.events("run-1")[-1].type, RecordType.RUN_FINALIZED)
        self.store.verify_chain("run-1")


    def test_mark_goal_candidate_is_persisted_without_entering_verification(self) -> None:
        writer = self.writer()
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))

        state = writer.mark_goal_candidate(self.clock.now())

        self.assertTrue(state.goal_candidate)
        self.assertEqual(state.phase, Phase.RUNNING)
        self.assertEqual(self.store.state("run-1").goal_candidate, True)
        self.assertIn(
            RecordType.RUN_GOAL_CANDIDATE,
            [record.type for record in self.store.events("run-1")],
        )
        replayed = writer.state_snapshot()
        self.assertTrue(replayed.goal_candidate)
        self.store.verify_chain("run-1")

    def test_clear_goal_candidate_retracts_it_durably(self) -> None:
        writer = self.writer()
        writer.advance(Transition(kind=TransitionKind.START, at=None))
        writer.advance(Transition(kind=TransitionKind.PROVISIONED, at=None))
        writer.mark_goal_candidate(self.clock.now())
        self.assertTrue(self.store.state("run-1").goal_candidate)

        state = writer.clear_goal_candidate(self.clock.now())

        self.assertFalse(state.goal_candidate)
        self.assertFalse(self.store.state("run-1").goal_candidate)
        replayed = self.store.replay("run-1")
        self.assertFalse(replayed.state.goal_candidate)
        self.store.verify_chain("run-1")

    def test_mark_goal_candidate_requires_running_phase(self) -> None:
        writer = self.writer()
        with self.assertRaises(HarnessError):
            writer.mark_goal_candidate(self.clock.now())


class UsageTests(WriterTestCase):
    def test_usage_must_not_decrease(self) -> None:
        writer = self.writer()
        start = Usage(input_tokens=10, output_tokens=5, total_tokens=15, model_calls=1, tool_calls=2, cost_usd=0.5)
        writer.round(None, start, 0, 0, False)
        self.assertEqual(writer.state_snapshot().usage, start)

        lower = Usage(input_tokens=9, output_tokens=5, total_tokens=15, model_calls=1, tool_calls=2, cost_usd=0.5)
        with self.assertRaises(HarnessError):
            writer.round(None, lower, 0, 0, False)
        self.assertEqual(writer.state_snapshot().usage, start)

    def test_add_usage_clamps_and_delta(self) -> None:
        base = Usage(input_tokens=10, output_tokens=5, total_tokens=15, model_calls=1, tool_calls=2, cost_usd=1.0)
        delta = Usage(input_tokens=-100, output_tokens=3, total_tokens=3, model_calls=1, tool_calls=-1, cost_usd=-2.0)
        combined = add_usage(base, delta)
        self.assertEqual(combined.input_tokens, 10)
        self.assertEqual(combined.output_tokens, 8)
        self.assertEqual(combined.tool_calls, 2)
        self.assertEqual(combined.cost_usd, 1.0)
        self.assertEqual(base.input_tokens, 10)  # value semantics

        self.assertTrue(usage_at_least(combined, base))
        self.assertFalse(usage_at_least(base, combined))
        self.assertEqual(usage_delta(base, combined), Usage(
            input_tokens=0, output_tokens=3, total_tokens=3, model_calls=1, tool_calls=0, cost_usd=0.0
        ))


class ResumeTests(WriterTestCase):
    def test_resume_normalizes_claimed_intents_and_running_attempts(self) -> None:
        seed_running(self.store, run_spec(), self.clock)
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
        writer.resume(None)

        board = writer.board_snapshot()
        self.assertEqual(board.intents[0].state, IntentState.OPEN)
        self.assertEqual(board.attempts[0].phase, IntentAttemptPhase.INTERRUPTED)
        self.assertIsNotNone(board.attempts[0].finished_at)
        intent_node = next(node for node in board.nodes if node.id == "intent-1")
        self.assertEqual(intent_node.state, NodeState.OPEN)

        resumed = [r for r in self.store.events("run-1") if r.type == RecordType.RUN_RESUMED]
        self.assertEqual(len(resumed), 1)
        self.assertEqual(resumed[0].payload["normalizations"], RESUME_NORMALIZATIONS)
        self.assertIn("at", resumed[0].payload)

        replayed = self.store.replay("run-1")
        self.assertEqual(replayed.board.revision, self.store.state("run-1").board_revision)
        self.assertEqual(replayed.state.phase, Phase.RUNNING)
        self.store.verify_chain("run-1")


class SealingTests(WriterTestCase):
    def test_registered_secret_never_reaches_the_journal(self) -> None:
        secret = "oc_sk_writer_secret"
        writer = self.writer(run_spec([secret]))
        writer.append(
            self.clock.now(),
            Entry(
                RecordType.CLAIM_CREATED,
                claim_dict("origin", ClaimKind.ORIGIN, f"leaked {secret}"),
            ),
        )
        record = self.store.events("run-1")[-1]
        self.assertEqual(record.payload["claim"]["description"], "leaked [REDACTED]")
        self.assertNotIn(secret, str(record.payload))
        self.store.verify_chain("run-1")

    def test_append_log_redacts_text(self) -> None:
        secret = "oc_sk_log_secret"
        writer = self.writer(run_spec([secret]))
        writer.append_log(
            {
                "run_id": "run-1",
                "session_id": "s",
                "stream": "stdout",
                "time": self.clock.now(),
                "text": f"token {secret}",
            }
        )
        logs = self.store.logs("run-1")
        self.assertEqual(len(logs), 1)
        self.assertEqual(logs[0]["text"], "token [REDACTED]")


class ObservationEntryTests(unittest.TestCase):
    def test_observation_entries_archive_each_artifact_once(self) -> None:
        artifact = Artifact(
            id="a" * 64,
            run_id="run-1",
            attempt_id="attempt-1",
            name="evidence.txt",
            size=3,
            sha256="a" * 64,
            created_at=AT,
        )
        observation = Observation(
            id="obs-1",
            run_id="run-1",
            intent_id="intent-1",
            attempt_id="attempt-1",
            kind="test.result",
            summary="no signal",
            target="target-1",
            evidence=[artifact],
            created_at=AT,
        )
        second = Observation(
            id="obs-2",
            run_id="run-1",
            intent_id="intent-1",
            attempt_id="attempt-1",
            kind="test.result",
            summary="again",
            target="target-1",
            evidence=[artifact],
            created_at=AT,
        )
        entries, observation_ids, artifact_ids = observation_entries([observation, second])
        self.assertEqual([entry.type for entry in entries], [
            RecordType.ARTIFACT_STORED,
            RecordType.OBSERVATION_CREATED,
            RecordType.OBSERVATION_CREATED,
        ])
        self.assertEqual(observation_ids, ["obs-1", "obs-2"])
        self.assertEqual(artifact_ids, ["a" * 64])


class IdentityAndSnapshotTests(WriterTestCase):
    def test_entity_ids_are_monotonic_and_run_scoped(self) -> None:
        writer = self.writer()
        first = writer.entity("intent")
        second = writer.entity("intent")
        self.assertEqual(first, "run-1:intent:1000001")
        self.assertEqual(second, "run-1:intent:1000002")

    def test_snapshots_are_deep_copies(self) -> None:
        writer = self.writer()
        writer.append(self.clock.now(), Entry(RecordType.CLAIM_CREATED, claim_dict("origin")))
        board = writer.board_snapshot()
        board.claims.append(
            Claim(id="x", run_id="run-1", task_id="task-1", kind=ClaimKind.ORIGIN, description="x")
        )
        board.claims[0].description = "mutated"
        self.assertEqual(len(writer.board_snapshot().claims), 1)
        self.assertEqual(writer.board_snapshot().claims[0].description, "goal")

        state = writer.state_snapshot()
        state.usage.input_tokens = 999
        self.assertEqual(writer.state_snapshot().usage.input_tokens, 0)
        self.assertEqual(len(clone_board(writer.board_snapshot()).claims), 1)


class SafegoTests(unittest.TestCase):
    def test_run_safely_converts_a_panic_to_an_error(self) -> None:
        def boom() -> None:
            raise BaseException("native panic")

        with self.assertRaises(PanicError) as raised:
            run_safely(boom)
        self.assertTrue(is_panic(raised.exception))
        self.assertIn("native panic", str(raised.exception))

    def test_run_safely_returns_normal_results(self) -> None:
        self.assertEqual(run_safely(lambda: 7), 7)
        # Any uncaught exception at a thread root is a panic: it is converted,
        # not swallowed.
        with self.assertRaises(PanicError):
            run_safely(lambda: (_ for _ in ()).throw(ValueError("x")))


if __name__ == "__main__":
    unittest.main()
