"""CLI tests for the journal-backed runs/doctor commands."""

import io
import json
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path

from red_harness.cli.main import main as cli_main
from red_harness.core import (
    AgentDescriptor,
    TargetSpec,
    Task,
    VerifierDescriptor,
    default_run_policy,
)
from red_harness.journal import Manifest, RecordType, new_record
from red_harness.store import V5Store


def run_cli(argv):
    out = io.StringIO()
    err = io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        code = cli_main(argv)
    return code, out.getvalue(), err.getvalue()


class RunsCliTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.db = Path(self.tmp.name) / "harness.db"
        now = datetime.now(timezone.utc)
        manifest = Manifest(
            schema_version=5,
            run_id="run-1",
            task=Task(id="task-1", objective="prove it"),
            target=TargetSpec(id="target-1", isolation="caller_managed"),
            policy=default_run_policy(),
            reasoner=AgentDescriptor(id="reasoner"),
            executor=AgentDescriptor(id="executor"),
            verifier=VerifierDescriptor(id="verifier"),
            created_at=now,
        )
        record = new_record(
            "run-1",
            1,
            RecordType.RUN_CREATED,
            now,
            {
                "task_id": "task-1",
                "target_id": "target-1",
                "manifest_digest": manifest.digest(),
                "reasoner_id": "reasoner",
                "executor_id": "executor",
            },
            manifest.digest(),
        )
        with V5Store.open_writer(self.db) as store:
            store.create(manifest, [record])

    def test_list_json(self):
        code, out, _ = run_cli(["runs", "list", "--db", str(self.db), "--json"])
        self.assertEqual(code, 0)
        rows = json.loads(out)
        self.assertEqual(rows[0]["run_id"], "run-1")
        self.assertEqual(rows[0]["task_id"], "task-1")

    def test_show_human(self):
        code, out, _ = run_cli(["runs", "show", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        self.assertIn("run       run-1", out)
        self.assertIn("phase     queued", out)

    def test_show_missing_fails(self):
        code, _, err = run_cli(["runs", "show", "--db", str(self.db), "--id", "missing"])
        self.assertEqual(code, 1)
        self.assertIn("not found", err)

    def test_events_and_board(self):
        code, out, _ = run_cli(["runs", "events", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        event = json.loads(out.strip().splitlines()[0])
        self.assertEqual(event["type"], "run.created")

        code, out, _ = run_cli(["runs", "board", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        board = json.loads(out)
        self.assertEqual(board["run_id"], "run-1")
        self.assertEqual(board["claims"], [])

    def test_review_batch_preserves_progress_and_checks_binding(self):
        with V5Store.open_writer(self.db) as store:
            state = store.state("run-1")
            record = new_record(
                "run-1", state.head_seq + 1, RecordType.RUN_FINALIZED,
                datetime.now(timezone.utc), {"outcome": "failed"}, state.head_hash,
            )
            store.finalize(
                [record], outcome="failed", expected_head=state.head_seq,
                verdict=None, finished_at=record.at,
            )
            index = self.db.with_name("index.json")
            index.write_text(json.dumps({"version": 1, "challenges": [
                {"task_id": "task-1", "total": 3, "runs": [
                    {"db": self.db.name, "run_id": "run-1", "output_run_id": "stale"},
                    {"db": self.db.name, "run_id": "missing"},
                ], "receipts": [
                    {"receipt_id": "accepted", "availability": "known", "accepted": 1,
                     "run_id": "run-1", "head_hash": record.hash},
                    {"receipt_id": "mismatch", "availability": "known", "accepted": 3,
                     "run_id": "run-1", "head_hash": state.head_hash},
                    {"receipt_id": "closed", "availability": "expired"},
                ]},
                {"task_id": "task-2", "total": 1, "runs": [], "receipts": []},
            ]}))
            code, out, err = run_cli(["runs", "review", "--batch", str(index)])
            self.assertEqual(code, 0, err)
            batch = json.loads(out)
            # A failed Run may not bind platform progress: both known receipts
            # are mismatches, so the task keeps no accepted count.
            self.assertEqual(batch["counts"], {"unknown": 2})
            task = batch["challenges"][0]
            self.assertEqual((task["accepted"], task["availability"]), (None, "expired"))
            self.assertEqual(task["runs"][0]["issues"], ["output_run_mismatch"])
            self.assertEqual(task["runs"][1]["issues"], ["run_missing"])
            self.assertEqual([row["binding"] for row in task["receipts"]], ["mismatch", "mismatch", "task_only"])
            self.assertEqual(store.state("run-1").head_hash, record.hash)

    def test_review_detects_inconsistent_terminal_state(self):
        with V5Store.open_writer(self.db) as store:
            state = store.state("run-1")
            record = new_record(
                "run-1", state.head_seq + 1, RecordType.RUN_FINALIZED,
                datetime.now(timezone.utc), {"outcome": "failed"}, state.head_hash,
            )
            store.finalize(
                [record], outcome="failed", expected_head=state.head_seq,
                verdict=None, finished_at=record.at,
            )
            store._conn.execute("DROP TRIGGER run_finalization_no_update")
            store._conn.execute("UPDATE run_finalization SET outcome='cancelled'")
        code, out, err = run_cli(["runs", "review", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0, err)
        result = json.loads(out)
        self.assertEqual(result["chain"], "verified")
        self.assertEqual(result["finalization"], "invalid")
        self.assertIn("invalid_finalization", result["issues"])

    def test_doctor_verifies_chain(self):
        code, out, _ = run_cli(["doctor", "--db", str(self.db)])
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out)["status"], "ok")

    def test_report_and_explain(self):
        code, out, _ = run_cli(["runs", "report", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        self.assertIn("# 行动报告", out)
        self.assertIn("## 审计链", out)

        code, out, _ = run_cli(["runs", "report", "--db", str(self.db), "--id", "run-1", "--format", "json"])
        self.assertEqual(code, 0)
        document = json.loads(out)
        self.assertEqual(document["run_id"], "run-1")

        code, out, _ = run_cli(["runs", "explain", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        self.assertIn("class", out)

    def test_backup_cli(self):
        backup = Path(self.tmp.name) / "backup.db"
        code, out, _ = run_cli(
            ["backup", "--db", str(self.db), "--out", str(backup)]
        )
        self.assertEqual(code, 0)
        manifest = json.loads(out)
        self.assertTrue(backup.exists())
        self.assertEqual(manifest["row_counts"]["run_manifests"], 1)

    def test_version(self):
        code, out, _ = run_cli(["version"])
        self.assertEqual(code, 0)
        self.assertEqual(out.strip(), "0.1.0")

    def test_cancel_finalizes_terminal_state(self):
        code, out, _ = run_cli(["runs", "cancel", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        self.assertIn("cancelled", out)
        with V5Store.open_reader(self.db) as store:
            state = store.state("run-1")
        self.assertEqual(state.phase, "terminal")
        self.assertEqual(state.outcome, "cancelled")


if __name__ == "__main__":
    unittest.main()
