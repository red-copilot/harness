"""CLI tests for the v5 journal subcommands."""

import io
import json
import tempfile
import unittest
from contextlib import contextmanager, redirect_stdout
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from red_harness.__main__ import main
from red_harness.cli.main import run_command


def run_cli(argv):
    buf = io.StringIO()
    with redirect_stdout(buf):
        code = main(argv)
    return code, json.loads(buf.getvalue())


class RunCliOrderingTests(unittest.TestCase):
    def test_orphan_cleanup_runs_only_after_validation_and_writer_lock(self):
        events = []

        class Starter:
            def cleanup_orphans(self):
                events.append("cleanup")

        class Spec:
            policy = object()

            def validate(self):
                events.append("validate")

        class Config:
            workspace_root = ""

            def to_kernel_spec(self, _starter, _owner):
                return Spec()

        class RunnerStub:
            def run(self, _spec):
                return SimpleNamespace(
                    verdict=None, run_id="run", phase="terminal", outcome="failed", error=""
                )

            def close(self):
                pass

        @contextmanager
        def writer_lock(_db):
            events.append("lock")
            yield object()

        starter = Starter()
        args = SimpleNamespace(config="config.yaml", file=None, db="test.db", resume=None, json=False)
        with (
            patch("red_harness.config.load_config", return_value=Config()),
            patch("red_harness.cli.main._database_owner", return_value="owner"),
            patch("red_harness.cli.main._docker_starter", return_value=starter),
            patch("red_harness.store.V5Store.open_writer", side_effect=writer_lock),
            patch("red_harness.kernel.runner.Runner.new", return_value=RunnerStub()),
            patch("red_harness.kernel.runner.run_session_count", return_value=1),
        ):
            run_command(args)
        self.assertEqual(events, ["validate", "lock", "cleanup"])


class JournalCliTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.db = Path(self.tmp.name) / "harness.db"

    def test_init_then_status(self):
        code, out = run_cli(["journal", "init", "--db", str(self.db), "--id", "run-1", "--objective", "prove it"])
        self.assertEqual(code, 0)
        self.assertEqual(out["phase"], "queued")
        self.assertEqual(out["head_seq"], 1)

        code, out = run_cli(["journal", "status", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 0)
        self.assertEqual(out["run_id"], "run-1")
        self.assertEqual(out["board_revision"], 0)
        self.assertFalse(out["goals_met"])

    def test_status_missing_run_fails(self):
        code = main(["journal", "init", "--db", str(self.db), "--id", "run-1", "--objective", "x"])
        self.assertEqual(code, 0)
        code = main(["journal", "status", "--db", str(self.db), "--id", "missing"])
        self.assertEqual(code, 1)


if __name__ == "__main__":
    unittest.main()
