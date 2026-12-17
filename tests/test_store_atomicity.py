"""Adversarial transaction and retry tests for the SQLite journal."""

import sqlite3
import tempfile
import unittest
from contextlib import contextmanager
from dataclasses import replace
from pathlib import Path

from test_store import at, claim_payload, manifest, records

from red_harness.core import Claim, ClaimKind, HarnessError, Phase, State, Verdict, VerdictAuthority
from red_harness.journal import RecordType
from red_harness.journal.verdict import verdict_digest, verdict_snapshot
from red_harness.store import NotFound, StaleHead, V5Store


class StoreAtomicityTests(unittest.TestCase):
    def setUp(self):
        directory = self.enterContext(tempfile.TemporaryDirectory())
        self.path = Path(directory) / "journal.db"
        self.store = self.enterContext(V5Store.open_fresh(self.path))
        self.manifest = manifest("run-1")
        digest = self.manifest.digest()
        created = {
            "task_id": self.manifest.task.id,
            "target_id": self.manifest.target.id,
            "manifest_digest": digest,
            "reasoner_id": self.manifest.reasoner.id,
            "executor_id": self.manifest.executor.id,
        }
        self.genesis = records(
            self.manifest.run_id, 1, digest, at(2), [(RecordType.RUN_CREATED, created)]
        )

    @contextmanager
    def fail_checkpoint(self):
        # FAIL leaves prior writes intact. The store must roll back the transaction.
        conn = self.store._conn
        conn.execute("""
            CREATE TEMP TRIGGER fail_checkpoint AFTER INSERT ON run_checkpoints
            BEGIN SELECT RAISE(FAIL, 'injected checkpoint failure'); END
        """)
        try:
            with self.assertRaisesRegex(sqlite3.IntegrityError, "injected checkpoint failure"):
                yield
            self.assertFalse(conn.in_transaction)
        finally:
            conn.execute("DROP TRIGGER temp.fail_checkpoint")

    def assert_unchanged(self, before):
        run_id = before.state.run_id
        with V5Store.open_reader(self.path) as reader:
            reader.verify_chain(run_id)
            self.assertEqual(reader.replay(run_id), before)
            self.assertEqual(reader.board(run_id), before.board)
            self.assertIsNone(reader.verdict(run_id))

    def test_create_failure_releases_run_id_and_genesis(self):
        with self.fail_checkpoint():
            self.store.create(self.manifest, self.genesis)
        with V5Store.open_reader(self.path) as reader:
            with self.assertRaises(NotFound):
                reader.manifest(self.manifest.run_id)
            with self.assertRaises(NotFound):
                reader.state(self.manifest.run_id)
            self.assertEqual(reader.events(self.manifest.run_id), [])
        state = self.store.create(self.manifest, self.genesis)
        self.assertEqual(self.store.replay(state.run_id).state, state)
        self.store.verify_chain(state.run_id)

    def test_append_failure_rolls_back_phase_and_projected_claim(self):
        state = self.store.create(self.manifest, self.genesis)
        before = self.store.replay(state.run_id)
        origin = Claim(
            id="origin",
            run_id=state.run_id,
            task_id=self.manifest.task.id,
            kind=ClaimKind.ORIGIN,
            description="initial fact",
            created_at=at(3),
        )
        batch = records(
            state.run_id,
            2,
            state.head_hash,
            at(3),
            [
                (
                    RecordType.RUN_PHASE,
                    {"from": state.phase, "to": Phase.PROVISIONING, "at": at(3)},
                ),
                (RecordType.CLAIM_CREATED, claim_payload(origin)),
            ],
        )
        next_state = State(run_id=state.run_id, phase=Phase.PROVISIONING, board_revision=1)
        with self.fail_checkpoint():
            self.store.append(batch, expected_head=state.head_seq, state=next_state)
        self.assert_unchanged(before)
        committed = self.store.append(batch, expected_head=state.head_seq, state=next_state)
        with V5Store.open_reader(self.path) as reader:
            reader.verify_chain(state.run_id)
            restored = reader.replay(state.run_id)
            self.assertEqual(restored.state, committed)
            self.assertEqual(restored.board.claims, [origin])
            self.assertEqual(reader.board(state.run_id), restored.board)

    def test_shared_connection_serializes_transactions_across_runs(self):
        """Two Runs may write from two threads without interleaving transactions."""
        import threading

        second_manifest = manifest("run-2")
        second_digest = second_manifest.digest()
        second_created = {
            "task_id": second_manifest.task.id,
            "target_id": second_manifest.target.id,
            "manifest_digest": second_digest,
            "reasoner_id": second_manifest.reasoner.id,
            "executor_id": second_manifest.executor.id,
        }
        second_genesis = records(
            "run-2", 1, second_digest, at(2), [(RecordType.RUN_CREATED, second_created)]
        )
        first = self.store.create(self.manifest, self.genesis)
        second = self.store.create(second_manifest, second_genesis)

        errors = []
        barrier = threading.Barrier(2)

        def append(run_id, phase, start_seq, head_hash):
            try:
                barrier.wait(5)
                batch = records(
                    run_id,
                    start_seq,
                    head_hash,
                    at(3),
                    [
                        (RecordType.RUN_PHASE, {"from": phase, "to": Phase.PROVISIONING, "at": at(3)}),
                        (
                            RecordType.CLAIM_CREATED,
                            claim_payload(
                                Claim(
                                    id="origin",
                                    run_id=run_id,
                                    task_id="task-1",
                                    kind=ClaimKind.ORIGIN,
                                    description="goal",
                                    created_at=at(3),
                                )
                            ),
                        ),
                    ],
                )
                self.store.append(
                    batch,
                    expected_head=start_seq - 1,
                    board_revision=1,
                    state=State(run_id=run_id, phase=Phase.PROVISIONING, board_revision=1),
                )
            except BaseException as error:  # noqa: BLE001 - collected for the assertion
                errors.append(error)

        threads = [
            threading.Thread(target=append, args=(first.run_id, first.phase, 2, first.head_hash)),
            threading.Thread(target=append, args=(second.run_id, second.phase, 2, second.head_hash)),
        ]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join(10)

        self.assertEqual(errors, [])
        for run_id in (first.run_id, second.run_id):
            state = self.store.state(run_id)
            self.assertEqual(state.phase, Phase.PROVISIONING)
            self.assertEqual(state.head_seq, 3)
            self.store.verify_chain(run_id)
            self.assertEqual(len(self.store.claims(run_id)), 1)

    def test_append_verifies_every_record_in_the_batch(self):
        state = self.store.create(self.manifest, self.genesis)
        batch = records(
            state.run_id,
            2,
            state.head_hash,
            at(3),
            [
                (RecordType.RUN_STATE, {"usage": {}}),
                (RecordType.RUN_STATE, {"usage": {}}),
            ],
        )
        batch[1].hash = "0" * 64
        with self.assertRaises(HarnessError):
            self.store.append(batch, expected_head=state.head_seq)
        self.assertEqual(self.store.events(state.run_id), self.genesis)

    def test_failed_outcome_cannot_store_positive_verdict(self):
        before = self.verifying_run()
        verdict = Verdict(authority=VerdictAuthority.VERIFIER, success=True, level=2)
        final = records(
            before.state.run_id,
            before.head_seq + 1,
            before.head_hash,
            at(4),
            [(RecordType.RUN_FINALIZED, {"outcome": "failed", "at": at(4)})],
        )
        with self.assertRaisesRegex(HarnessError, "cannot carry a successful verdict"):
            self.store.finalize(
                final,
                outcome="failed",
                expected_head=before.head_seq,
                verdict=verdict,
                finished_at=at(4),
            )
        self.assert_unchanged(before)

    def test_stale_writes_preserve_the_committed_head(self):
        state = self.store.create(self.manifest, self.genesis)

        def batch(seq, prev, t):
            return records(state.run_id, seq, prev, at(t), [(RecordType.RUN_STATE, {"usage": {}})])

        first = batch(2, state.head_hash, 3)
        winner = self.store.append(first, expected_head=state.head_seq)
        before = self.store.replay(state.run_id)
        for reason, expected, seq, prev in [
            ("stale expectation", state.head_seq, winner.head_seq + 1, winner.head_hash),
            ("reused sequence", winner.head_seq, winner.head_seq, winner.head_hash),
            ("stale parent", winner.head_seq, winner.head_seq + 1, state.head_hash),
        ]:
            with self.subTest(reason=reason):
                second = batch(seq, prev, 4)
                with self.assertRaises(StaleHead):
                    self.store.append(second, expected_head=expected)
                self.assert_unchanged(before)
        self.assertEqual(before.head_hash, first[0].hash)

    def verifying_run(self):
        import test_journal as journal_fixtures

        state = self.store.create(self.manifest, self.genesis)
        proof_items = journal_fixtures._proof_records(journal_fixtures.artifact())
        items = [
            (RecordType.RUN_PHASE, {"from": Phase.QUEUED, "to": Phase.PROVISIONING, "at": at(3)}),
            (RecordType.RUN_PHASE, {"from": Phase.PROVISIONING, "to": Phase.RUNNING, "at": at(3)}),
            *proof_items,
            (RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": "claim-1", "at": at(3)}),
            (RecordType.RUN_GOAL_CANDIDATE, {"at": at(3)}),
            (RecordType.RUN_PHASE, {"from": Phase.RUNNING, "to": Phase.VERIFYING, "at": at(3)}),
        ]
        batch = records(state.run_id, 2, state.head_hash, at(3), items)
        self.store.append(
            batch,
            expected_head=state.head_seq,
            state=State(run_id=state.run_id, phase=Phase.VERIFYING, goal_candidate=True),
        )
        return self.store.replay(state.run_id)

    def finalize(self, before, verdict, /, **overrides):
        payload = {
            "outcome": "succeeded",
            "at": at(4),
            "verification_level": verdict.level,
            "verdict": verdict_snapshot(verdict),
            "verdict_sha256": verdict_digest(verdict),
            **overrides,
        }
        batch = records(
            before.state.run_id,
            before.head_seq + 1,
            before.head_hash,
            at(4),
            [
                (RecordType.RUN_FINALIZED, payload),
            ],
        )
        return self.store.finalize(
            batch,
            outcome="succeeded",
            expected_head=before.head_seq,
            verdict=verdict,
            finished_at=at(4),
        )

    def test_goal_candidate_still_requires_a_complete_positive_verdict(self):
        before = self.verifying_run()
        valid = Verdict(authority=VerdictAuthority.VERIFIER, success=True, level=2)
        batch = records(
            before.state.run_id,
            before.head_seq + 1,
            before.head_hash,
            at(4),
            [
                (
                    RecordType.RUN_FINALIZED,
                    {"outcome": "succeeded", "at": at(4), "verification_level": 2},
                ),
            ],
        )
        for reason, verdict in [
            ("absent", None),
            ("rejected", replace(valid, success=False)),
            ("partial", replace(valid, complete=False)),
            ("unsupported authority", replace(valid, authority=VerdictAuthority.BACKEND)),
        ]:
            with self.subTest(reason=reason):
                with self.assertRaises(HarnessError):
                    self.store.finalize(
                        batch,
                        outcome="succeeded",
                        expected_head=before.head_seq,
                        verdict=verdict,
                        finished_at=at(4),
                    )
                self.assert_unchanged(before)
        terminal = self.store.finalize(
            batch,
            outcome="succeeded",
            expected_head=before.head_seq,
            verdict=valid,
            finished_at=at(4),
        )
        self.assertEqual(terminal.outcome, "succeeded")

    def test_finalize_failure_leaves_no_verdict_and_retry_commits_once(self):
        before = self.verifying_run()
        verdict = Verdict(authority=VerdictAuthority.VERIFIER, success=True, level=2, score=100)
        with self.fail_checkpoint():
            self.finalize(before, verdict)
        self.assert_unchanged(before)
        terminal = self.finalize(before, verdict)
        with V5Store.open_reader(self.path) as reader:
            run_id = terminal.run_id
            reader.verify_chain(run_id)
            self.assertEqual(reader.replay(run_id).state.phase, Phase.TERMINAL)
            self.assertEqual(
                [r.type for r in reader.events(run_id, before.head_seq)], [RecordType.RUN_FINALIZED]
            )
            self.assertEqual(reader.verdict(run_id), verdict)
            self.assertEqual(reader.final_verdict(run_id).digest, "verified")

    def test_inconsistent_terminal_payloads_leave_verifying_run_retryable(self):
        before = self.verifying_run()
        verdict = Verdict(authority=VerdictAuthority.VERIFIER, success=True, level=2, score=100)
        overrides = {
            "verdict_sha256": "0" * 64,
            "verdict": verdict_snapshot(replace(verdict, score=90)),
            "verification_level": 1,
            "verdict_claims": [{"claim_id": "goal", "level": 2}],
        }
        for field, value in overrides.items():
            with self.subTest(field=field):
                with self.assertRaisesRegex(
                    HarnessError, "terminal verdict snapshot does not match"
                ):
                    self.finalize(before, verdict, **{field: value})
                self.assert_unchanged(before)
        self.assertEqual(self.finalize(before, verdict).outcome, "succeeded")
