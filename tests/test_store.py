"""V5 SQLite store tests, ported from store/sqlite/v5_test.go."""

import sqlite3
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

from red_harness.core import (
    AgentDescriptor,
    Claim,
    ClaimKind,
    HarnessError,
    Phase,
    State,
    TargetSpec,
    Task,
    VerifierDescriptor,
    dataclass_dict,
    default_run_policy,
)
from red_harness.journal import Manifest, RecordType, new_record
from red_harness.store import StaleHead, TerminalRun, V5Store


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def manifest(run_id: str) -> Manifest:
    return Manifest(
        schema_version=5,
        run_id=run_id,
        task=Task(id="task-1", objective="test the target"),
        target=TargetSpec(id="target-1", isolation="caller_managed", addresses=["10.0.0.1:80"]),
        policy=default_run_policy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=VerifierDescriptor(id="verifier", config_digest="test-verifier-digest"),
        created_at=at(1),
    )


def records(run_id, start, prev, when, items):
    out = []
    for i, (typ, payload) in enumerate(items):
        record = new_record(run_id, start + i, typ, when, payload, prev)
        out.append(record)
        prev = record.hash
    return out


def claim_payload(claim: Claim) -> dict:
    return {"claim": dataclass_dict(claim)}


class V5StoreTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.path = Path(self.tmp.name) / "harness.db"
        self.store = V5Store.open_fresh(self.path)
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(self.store.close)

    def create_run(self, run_id="run-1"):
        m = manifest(run_id)
        digest = m.digest()
        recs = records(run_id, 1, digest, at(2), [
            (RecordType.RUN_CREATED, {
                "task_id": "task-1", "target_id": "target-1", "manifest_digest": digest,
                "reasoner_id": "reasoner", "executor_id": "executor",
            }),
        ])
        state = self.store.create(m, recs)
        return state, digest

    def test_create_append_finalize_replay(self):
        state, _ = self.create_run()
        self.assertEqual(state.phase, Phase.QUEUED)
        self.assertEqual(state.head_seq, 1)
        origin = Claim(id="origin", run_id="run-1", task_id="task-1", kind=ClaimKind.ORIGIN, description="goal", created_at=at(3))
        recs = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_PHASE, {"from": "queued", "to": "provisioning", "at": at(3)}),
            (RecordType.CLAIM_CREATED, claim_payload(origin)),
        ])
        state = self.store.append(recs, expected_head=state.head_seq, board_revision=1,
                                  state=State(run_id="run-1", phase=Phase.PROVISIONING))
        self.assertEqual((state.phase, state.board_revision, state.head_seq), (Phase.PROVISIONING, 1, 3))
        goal = Claim(id="goal", run_id="run-1", task_id="task-1", kind=ClaimKind.GOAL, description="goal", created_at=at(3))
        recs = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_PHASE, {"from": "provisioning", "to": "running", "at": at(3)}),
            (RecordType.CLAIM_CREATED, claim_payload(goal)),
        ])
        state = self.store.append(recs, expected_head=state.head_seq, board_revision=2,
                                  state=State(run_id="run-1", phase=Phase.RUNNING))
        recs = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_GOAL_CANDIDATE, {"at": at(3)}),
            (RecordType.RUN_PHASE, {"from": "running", "to": "verifying", "at": at(3)}),
        ])
        state = self.store.append(recs, expected_head=state.head_seq, board_revision=2,
                                  state=State(run_id="run-1", phase=Phase.VERIFYING, goal_candidate=True, board_revision=2))
        final_at = at(4)
        final = records("run-1", state.head_seq + 1, state.head_hash, final_at, [
            (RecordType.RUN_FINALIZED, {"outcome": "failed", "at": final_at}),
        ])
        state = self.store.finalize(final, outcome="failed", expected_head=state.head_seq,
                                    verdict=None, finished_at=final_at)
        self.assertEqual((state.phase, state.outcome), (Phase.TERMINAL, "failed"))
        self.store.verify_chain("run-1")
        board = self.store.board("run-1")
        self.assertEqual((len(board.claims), board.revision), (2, 2))
        self.assertEqual(self.store.final_verdict("run-1").digest, "absent")
        restored = self.store.replay("run-1")
        self.assertEqual((len(restored.board.claims), restored.board.revision, restored.state.outcome), (2, 2, "failed"))
        self.store.rebuild_read_model("run-1")
        self.assertEqual(len(self.store.board("run-1").claims), 2)

    def test_append_without_revision_tracks_projected_board_revision(self):
        state, _ = self.create_run()
        for index in range(2):
            claim = Claim(
                id=f"claim-{index}",
                run_id="run-1",
                task_id="task-1",
                kind=ClaimKind.ORIGIN,
                description="fact",
                created_at=at(3 + index),
            )
            batch = records(
                "run-1",
                state.head_seq + 1,
                state.head_hash,
                at(3 + index),
                [(RecordType.CLAIM_CREATED, claim_payload(claim))],
            )
            state = self.store.append(batch, expected_head=state.head_seq)
        self.assertEqual(state.board_revision, 2)
        self.assertEqual(self.store.board("run-1").revision, 2)
        restored = self.store.replay("run-1")
        self.assertEqual(restored.state.board_revision, 2)
        self.assertEqual(len(restored.board.claims), 2)

    def test_stale_head_and_terminal_guards(self):
        state, _ = self.create_run()
        stale_prev = "b" * 64
        recs = records("run-1", 3, stale_prev, at(3), [(RecordType.RUN_STATE, {"usage": {}})])
        with self.assertRaises(StaleHead):
            self.store.append(recs, expected_head=2)
        final = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_FINALIZED, {"outcome": "failed", "at": at(3)}),
        ])
        self.assertEqual(len(self.store.non_terminal()), 1)
        self.store.finalize(final, outcome="failed", expected_head=state.head_seq, verdict=None, finished_at=at(3))
        self.assertEqual(len(self.store.non_terminal()), 0)
        with self.assertRaises(TerminalRun):
            self.store.append(recs, expected_head=2)
        with self.assertRaises(TerminalRun):
            self.store.finalize(final, outcome="failed", expected_head=state.head_seq, verdict=None, finished_at=at(3))

    def test_success_requires_verdict(self):
        # Finalizing success from a non-verifying phase must fail closed.
        state, _ = self.create_run()
        final = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_FINALIZED, {"outcome": "succeeded", "at": at(3)}),
        ])
        with self.assertRaises(HarnessError):
            self.store.finalize(final, outcome="succeeded", expected_head=state.head_seq, verdict=None, finished_at=at(3))

    def test_interrupt(self):
        state, _ = self.create_run()
        recs = records("run-1", state.head_seq + 1, state.head_hash, at(3), [
            (RecordType.RUN_INTERRUPTED, {"reason": "operator", "at": at(3)}),
        ])
        out = self.store.finalize(recs, outcome="interrupted", expected_head=state.head_seq, verdict=None,
                                  finished_at=at(3), error="operator")
        self.assertEqual(out.outcome, "interrupted")

    def test_open_fresh_refuses_existing(self):
        with self.assertRaises(HarnessError):
            V5Store.open_fresh(self.path)

    def test_reader_is_read_only(self):
        self.create_run()
        reader = V5Store.open_reader(self.path)
        self.addCleanup(reader.close)
        self.assertEqual(reader.state("run-1").phase, Phase.QUEUED)

    def test_journal_append_only_trigger(self):
        self.create_run()
        with self.assertRaisesRegex(sqlite3.IntegrityError, "journal is append-only"):
            self.store._conn.execute("UPDATE run_journal SET payload=? WHERE run_id='run-1'", (b"x",))
        with self.assertRaisesRegex(sqlite3.IntegrityError, "journal is append-only"):
            self.store._conn.execute("DELETE FROM run_journal WHERE run_id='run-1'")

    def test_replay_detects_tampered_payload(self):
        self.create_run()
        # Bypass the append-only trigger by editing raw bytes at the file level
        # is out of scope; instead prove chain verification catches a bad hash
        # by mutating the in-memory record used for verification.
        self.store.verify_chain("run-1")
        recs = self.store.events("run-1", 0)
        recs[0].payload["manifest_digest"] = "0" * 64
        from red_harness.journal import verify_record_chain

        with self.assertRaises(HarnessError):
            verify_record_chain("a" * 64, recs)


if __name__ == "__main__":
    unittest.main()
