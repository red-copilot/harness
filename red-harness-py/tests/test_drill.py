import hashlib
import json
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from red_harness.drill import assess, record_drill, show_drill


class AssessmentTests(unittest.TestCase):
    def test_builtin_fixtures(self):
        cases = (
            ("alert-observed", b'{"alert_seconds":[12]}', True, True, "pass"),
            ("alert-missing", b'{"alert_seconds":[31]}', True, False, "missed_alert"),
            ("unexpected-alert", b'{"alert_seconds":[8]}', False, True, "unexpected_alert"),
        )
        with tempfile.TemporaryDirectory() as directory:
            database = Path(directory) / "drill.db"
            for scenario, fixture, expected, observed, decision in cases:
                with self.subTest(scenario=scenario):
                    result = record_drill(database, scenario)
                    self.assertEqual(result["outcome"], "succeeded")
                    self.assertTrue(result["verdict"]["success"])
                    self.assertEqual(result["verdict"]["authority"], "verifier")
                    self.assertEqual(result["verdict"]["evidence"], {
                        "scenario": scenario,
                        "rule": "alert-window/v1",
                        "sha256": hashlib.sha256(fixture).hexdigest(),
                        "decision": decision,
                        "window_seconds": 30,
                        "expected_alert": expected,
                        "observed_in_window": observed,
                    })
                    self.assertEqual(show_drill(database, result["run_id"]), result)

    def test_window_includes_both_endpoints(self):
        for second, observed in ((-1, False), (0, True), (30, True), (31, False)):
            with self.subTest(second=second):
                fixture = json.dumps({"alert_seconds": [second]}).encode()
                self.assertEqual(assess("fixture", True, fixture)["observed_in_window"], observed)


class ArchiveTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.database = Path(directory.name) / "drill.db"

    def test_unknown_scenario_leaves_no_database(self):
        with self.assertRaisesRegex(ValueError, "unknown built-in drill"):
            record_drill(self.database, "unknown")
        self.assertFalse(self.database.exists())

    def test_unknown_run(self):
        record_drill(self.database, "alert-observed")
        with self.assertRaisesRegex(ValueError, "run not found"):
            show_drill(self.database, "unknown")

    def test_show_does_not_create_database(self):
        with self.assertRaises(sqlite3.OperationalError):
            show_drill(self.database, "unknown")
        self.assertFalse(self.database.exists())

    def test_archive_rejects_modified_values(self):
        first = record_drill(self.database, "alert-observed")
        second = record_drill(self.database, "alert-missing")
        with sqlite3.connect(self.database) as conn:
            conn.execute("UPDATE drill_runs SET telemetry = ? WHERE run_id = ?",
                         (b'{"alert_seconds":[13]}', first["run_id"]))
            conn.execute("UPDATE drill_runs SET evidence = ? WHERE run_id = ?",
                         ("{}", second["run_id"]))
        for run in (first, second):
            with self.subTest(run_id=run["run_id"]):
                with self.assertRaisesRegex(ValueError, "integrity check failed"):
                    show_drill(self.database, run["run_id"])

    def test_rejects_existing_database_with_other_schema(self):
        with sqlite3.connect(self.database) as conn:
            conn.execute("CREATE TABLE runs (id TEXT PRIMARY KEY)")
            conn.execute("INSERT INTO runs VALUES ('existing')")
        original = self.database.read_bytes()
        with self.assertRaisesRegex(ValueError, "not a Python drill database"):
            record_drill(self.database, "alert-observed")
        with self.assertRaisesRegex(ValueError, "not a Python drill database"):
            show_drill(self.database, "existing")
        self.assertEqual(self.database.read_bytes(), original)

    def test_cli_round_trip(self):
        self.database = self.database.with_name("drill #1.db")
        created = self.cli("drill", "--scenario", "alert-missing", "--db", str(self.database))
        self.assertEqual(created.returncode, 0, created.stderr)
        result = json.loads(created.stdout)
        shown = self.cli("runs", "show", "--id", result["run_id"], "--db", str(self.database))
        self.assertEqual(shown.returncode, 0, shown.stderr)
        self.assertEqual(json.loads(shown.stdout), result)
        self.assertEqual(result["verdict"]["evidence"]["decision"], "missed_alert")

    def test_cli_reports_unknown_run(self):
        record_drill(self.database, "alert-observed")
        missing = self.cli("runs", "show", "--id", "unknown", "--db", str(self.database))
        self.assertEqual(missing.returncode, 1)
        self.assertIn("run not found", missing.stderr)
        self.assertEqual(missing.stdout, "")

    @staticmethod
    def cli(*args):
        return subprocess.run(
            [sys.executable, "-B", "-m", "red_harness", *args],
            cwd=Path(__file__).resolve().parents[1],
            capture_output=True,
            text=True,
            timeout=10,
        )
