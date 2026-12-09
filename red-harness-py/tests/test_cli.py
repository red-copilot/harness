"""CLI tests for the v5 journal subcommands."""

from contextlib import redirect_stdout
import io
import json
import tempfile
import unittest
from pathlib import Path

from red_harness.__main__ import main


def run_cli(argv):
    buf = io.StringIO()
    with redirect_stdout(buf):
        code = main(argv)
    return code, json.loads(buf.getvalue())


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
