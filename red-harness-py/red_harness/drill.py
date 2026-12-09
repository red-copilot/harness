"""Assess and archive built-in synthetic alert telemetry."""

from contextlib import closing
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import sqlite3
from uuid import uuid4


RULE = "alert-window/v1"
WINDOW_SECONDS = 30
SCENARIOS = {
    "alert-observed": (True, b'{"alert_seconds":[12]}'),
    "alert-missing": (True, b'{"alert_seconds":[31]}'),
    "unexpected-alert": (False, b'{"alert_seconds":[8]}'),
}
_APPLICATION_ID = 0x52484450
_SCHEMA_VERSION = 1


def assess(scenario: str, expected: bool, telemetry: bytes) -> dict:
    """Apply the alert-window rule to synthetic telemetry."""
    payload = json.loads(telemetry)
    seconds = payload.get("alert_seconds") if isinstance(payload, dict) else None
    if not isinstance(seconds, list) or any(type(second) is not int for second in seconds):
        raise ValueError("alert_seconds must be an array of integers")

    observed = any(0 <= second <= WINDOW_SECONDS for second in seconds)
    decision = "pass"
    if expected and not observed:
        decision = "missed_alert"
    elif observed and not expected:
        decision = "unexpected_alert"
    return {
        "scenario": scenario,
        "rule": RULE,
        "sha256": hashlib.sha256(telemetry).hexdigest(),
        "decision": decision,
        "window_seconds": WINDOW_SECONDS,
        "expected_alert": expected,
        "observed_in_window": observed,
    }


def _check_database(conn: sqlite3.Connection, *, create: bool = False) -> None:
    application_id, = conn.execute("PRAGMA application_id").fetchone()
    version, = conn.execute("PRAGMA user_version").fetchone()
    if application_id == _APPLICATION_ID:
        if version != _SCHEMA_VERSION:
            raise ValueError(f"unsupported Python drill database version {version}")
        return
    if not create or application_id != 0 or version != 0:
        raise ValueError("not a Python drill database")
    if conn.execute("SELECT 1 FROM sqlite_master LIMIT 1").fetchone() is not None:
        raise ValueError("not a Python drill database")

    conn.execute("""
        CREATE TABLE drill_runs (
            run_id TEXT PRIMARY KEY NOT NULL,
            scenario TEXT NOT NULL,
            created_at TEXT NOT NULL,
            telemetry BLOB NOT NULL,
            evidence TEXT NOT NULL
        )
    """)
    conn.execute(f"PRAGMA application_id = {_APPLICATION_ID}")
    conn.execute(f"PRAGMA user_version = {_SCHEMA_VERSION}")


def _report(run_id: str, created_at: str, evidence: dict) -> dict:
    return {
        "run_id": run_id,
        "phase": "terminal",
        "outcome": "succeeded",
        "created_at": created_at,
        "verdict": {
            "authority": "verifier",
            "success": True,
            "message": "Synthetic control assessment: " + evidence["decision"],
            "evidence": evidence,
        },
    }


def record_drill(database: Path, scenario: str) -> dict:
    """Evaluate one built-in scenario and commit the sample with its verdict."""
    if scenario not in SCENARIOS:
        raise ValueError(f"unknown built-in drill {scenario!r}")
    expected, telemetry = SCENARIOS[scenario]
    evidence = assess(scenario, expected, telemetry)
    run_id = uuid4().hex
    created_at = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")

    database.parent.mkdir(parents=True, exist_ok=True)
    with closing(sqlite3.connect(database)) as conn, conn:
        # Serialize the format check and initialization with concurrent writers.
        conn.execute("BEGIN IMMEDIATE")
        _check_database(conn, create=True)
        conn.execute(
            "INSERT INTO drill_runs (run_id, scenario, created_at, telemetry, evidence) "
            "VALUES (?, ?, ?, ?, ?)",
            (run_id, scenario, created_at, telemetry, json.dumps(evidence)),
        )
    return _report(run_id, created_at, evidence)


def show_drill(database: Path, run_id: str) -> dict:
    """Read a committed verdict and check its archived sample and assessment."""
    uri = database.absolute().as_uri() + "?mode=ro"
    with closing(sqlite3.connect(uri, uri=True)) as conn:
        _check_database(conn)
        row = conn.execute(
            "SELECT scenario, created_at, telemetry, evidence FROM drill_runs WHERE run_id = ?",
            (run_id,),
        ).fetchone()
    if row is None:
        raise ValueError(f"run not found: {run_id!r}")

    scenario, created_at, telemetry, stored_evidence = row
    fixture = SCENARIOS.get(scenario)
    if fixture is None or telemetry != fixture[1]:
        raise ValueError("drill archive integrity check failed: telemetry does not match the fixture")
    evidence = assess(scenario, fixture[0], telemetry)
    if stored_evidence != json.dumps(evidence):
        raise ValueError("drill archive integrity check failed: verdict evidence does not match the fixture")
    return _report(run_id, created_at, evidence)
