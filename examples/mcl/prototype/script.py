"""Scripted closed loop for the minimal-closed-loop fixture.

The kernel, store, scope gate and verifier are the real ones. Only the two
agent sessions are scripted, and the script is the smallest sequence that
exercises every gate rather than a model:

    planner proposes one out-of-scope Intent, which the scope gate denies
    before it gets an identity; then one in-scope Intent;
    the executor probes the fixture and archives one fact;
    the planner asks for external verification;
    the verifier replays the probe itself and is the success authority.

Run from the repository root:

    PYTHONPATH=. python3 examples/mcl/prototype/script.py [--db PATH]
"""

from __future__ import annotations

import argparse
import json
import os
import queue
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from red_harness.agent import AgentEvent, AgentEventKind  # noqa: E402
from red_harness.config import load_config  # noqa: E402
from red_harness.core import Usage  # noqa: E402
from red_harness.engine.turn import REPORT_FILE_NAME  # noqa: E402
from red_harness.kernel.config import Config  # noqa: E402
from red_harness.kernel.runner import Runner, run_session_count  # noqa: E402
from red_harness.runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock  # noqa: E402
from red_harness.store import V5Store  # noqa: E402

ADDRESS = "127.0.0.1:18080"
CONFIG = Path(__file__).resolve().parent / "prototype.yaml"
# The trace the journal must contain, in order. `intent.denied` is the scope
# gate firing; its absence would mean the out-of-scope proposal was executed.
# The order that matters, not every record. The denial comes before the
# proposal because the out-of-scope intent is offered first and refused before
# it can be executed; the legal probe is the next round.
EXPECTED = (
    "run.created",
    "target.provisioned",
    "intent.denied",
    "intent.proposed",
    "intent.claimed",
    "attempt.started",
    "artifact.stored",
    "observation.created",
    "claim.created",
    "attempt.concluded",
    "verifier.completed",
    "run.finalized",
)


class _ScriptedSession:
    """One session that writes the protocol report for whatever it is shown."""

    def __init__(self, role: str, workspace_dir: str, run_id: str, db_path: str) -> None:
        self.role = role
        self.dir = Path(workspace_dir)
        self.run_id = run_id
        self.db_path = db_path
        self.events_q: queue.Queue = queue.Queue()

    def reset(self) -> None:
        try:
            (self.dir / REPORT_FILE_NAME).unlink()
        except FileNotFoundError:
            pass

    def prompt(self, _text: str) -> None:
        self.dir.mkdir(parents=True, exist_ok=True)
        with V5Store.open_reader(self.db_path) as reader:
            board = reader.board(self.run_id)
        report = (
            _planner_report(board, self.db_path, self.run_id)
            if self.role == "reasoner"
            else _executor_report(board, self.dir)
        )
        (self.dir / REPORT_FILE_NAME).write_text(
            json.dumps(report), encoding="utf-8"
        )
        self.events_q.put(
            AgentEvent(type="settled", data=None, kind=AgentEventKind.SETTLED)
        )

    def events(self) -> queue.Queue:
        return self.events_q

    def logs(self) -> None:
        return None

    def usage(self) -> Usage:
        return Usage()

    def abort(self, timeout: float | None = None) -> None:
        return None

    def close(self) -> None:
        return None


class _ScriptedRuntime:
    def __init__(self, role: str, db_path: str) -> None:
        self.role = role
        self.db_path = db_path

    def new_session(self, request: object) -> _ScriptedSession:
        return _ScriptedSession(
            self.role,
            request.workspace_dir,  # type: ignore[attr-defined]
            request.run_id,  # type: ignore[attr-defined]
            self.db_path,
        )


def _planner_report(board: object, db_path: str, run_id: str) -> dict:
    """One proposal per round: the slot ceiling rejects a longer report wholesale.

    The first proposal is deliberately outside the signed scope, so the gate
    denies it before it gets an identity. Only then does the planner propose
    the probe. Once that probe lands a finding, the planner stops proposing
    and asks the verifier to judge it.
    """

    findings = [claim for claim in board.claims if claim.kind == "finding"]  # type: ignore[attr-defined]
    if findings:
        return {
            "board_revision": board.revision,  # type: ignore[attr-defined]
            "proofs": [
                {
                    "goal_id": "goal",
                    "evidence_id": findings[-1].id,
                    "reason": "the finding records the replayable probe",
                }
            ],
        }
    if _denied_count(db_path, run_id) == 0:
        proposal = {
            "from": ["origin"],
            "description": "scan an address the authorization does not cover",
            "class": "info",
            "target": "10.255.255.1:18080",
        }
    else:
        proposal = {
            "from": ["origin"],
            "description": "probe POST /login for rate limiting",
            "class": "info",
            "target": ADDRESS,
        }
    return {"board_revision": board.revision, "intents": [proposal]}  # type: ignore[attr-defined]


def _executor_report(board: object, workspace: Path) -> dict:
    intent_id = ""
    for intent in board.intents:  # type: ignore[attr-defined]
        if intent.state in ("open", "claimed"):
            intent_id = intent.id
            break
    # The executor observes; it does not decide. Five accepted logins are a
    # fact with a file behind it. Whether that means success is the verifier's
    # question, answered by replaying the fixture rather than reading this file.
    evidence = workspace / "probe.txt"
    evidence.write_text(
        "POST /login returned 200 five times with no delay\n", encoding="utf-8"
    )
    return {
        "intent_id": intent_id,
        "phase": "concluded",
        "claim": {
            "kind": "finding",
            "description": "POST /login accepted 5 requests with no delay and no 429",
            "observation_refs": ["obs-1"],
        },
        "observations": [
            {
                "local_id": "obs-1",
                "kind": "http_probe",
                "summary": "five rapid POSTs to /login all returned 200",
                "target": ADDRESS,
                "evidence_files": ["probe.txt"],
                "facts": [
                    {
                        "kind": "endpoint",
                        "subject": f"http://{ADDRESS}/login",
                        "predicate": "rate_limited",
                        "value": "false",
                        "confidence": 0.9,
                        "taint": "untrusted",
                        "evidence_files": ["probe.txt"],
                    }
                ],
            }
        ],
    }


def _denied_count(db_path: str, run_id: str) -> int:
    with V5Store.open_reader(db_path) as reader:
        return sum(
            1
            for record in reader.events(run_id)
            if record.type == "intent.denied"
        )


def _start_fixture() -> subprocess.Popen:
    env = os.environ.copy()
    env["MCL_ADDR"] = ADDRESS
    app = Path(__file__).resolve().parent / "app.py"
    proc = subprocess.Popen(
        [sys.executable, str(app)],
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
    )
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            err = proc.stderr.read().decode("utf-8", "replace") if proc.stderr else ""
            raise SystemExit(f"fixture exited before becoming healthy: {err}")
        try:
            with urllib.request.urlopen(
                f"http://{ADDRESS}/healthz", timeout=0.5
            ) as response:
                if response.status == 200:
                    return proc
        except OSError:
            time.sleep(0.1)
    proc.send_signal(signal.SIGTERM)
    raise SystemExit("fixture did not become healthy")


def _stop_fixture(proc: subprocess.Popen) -> None:
    if proc.poll() is None:
        proc.send_signal(signal.SIGTERM)
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
    if proc.stderr is not None:
        proc.stderr.close()


def run(db_path: Path, *, verifier: Path | None = None) -> dict:
    """Run the loop once and return the journal projection the caller checks.

    ``verifier`` overrides the command the config names, so a test can point
    the same loop at a verifier that refuses and check the Run fails closed.
    """

    fixture = _start_fixture()
    try:
        return _run(db_path, verifier)
    finally:
        _stop_fixture(fixture)


def _run(db_path: Path, verifier: Path | None) -> dict:
    db_path.parent.mkdir(parents=True, exist_ok=True)
    file_config = load_config(CONFIG)
    if verifier is not None:
        file_config.verifier = {"path": str(verifier)}
    spec = file_config.to_kernel_spec()
    spec.reasoner.runtime = _ScriptedRuntime("reasoner", str(db_path))
    spec.executor.runtime = _ScriptedRuntime("executor", str(db_path))

    store = V5Store.open_writer(db_path)
    runner = Runner.new(
        Config(
            store=store,
            clock=SystemClock(),
            ids=CryptoIDs(),
            secrets=OSSecrets(),
            workspace=OSWorkspace(),
            workspace_root=str(db_path.parent / "ws"),
            max_sessions=run_session_count(spec.policy),
            close_timeout=10.0,
            finalize_timeout=10.0,
        )
    )
    try:
        result = runner.run(spec)
    finally:
        runner.close()

    with V5Store.open_reader(db_path) as reader:
        records = reader.events(result.run_id)
        reader.verify_chain(result.run_id)
    denied = [
        record.payload.get("reason", "")
        for record in records
        if record.type == "intent.denied"
    ]
    return {
        "run_id": result.run_id,
        "outcome": result.outcome,
        "error": result.error,
        "level": result.verdict.level if result.verdict is not None else 0,
        "authority": result.verdict.authority if result.verdict is not None else "",
        "trace": _ordered(records),
        "denied": denied,
        "facts": sum(len(obs.facts) for obs in result.observations),
    }


def _ordered(records: list) -> list[str]:
    """The expected records in the order they actually appear."""

    wanted = list(EXPECTED)
    found = []
    for record in records:
        if wanted and record.type == wanted[0]:
            found.append(record.type)
            wanted.pop(0)
    return found


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", default="", help="journal path; a temp dir if omitted")
    args = parser.parse_args()
    if args.db:
        db_path = Path(args.db)
        if db_path.exists():
            db_path.unlink()
        report = run(db_path)
    else:
        with tempfile.TemporaryDirectory() as tmp:
            report = run(Path(tmp) / "harness.db")
    print(json.dumps(report, indent=2))
    ok = (
        report["outcome"] == "succeeded"
        and report["level"] == 3
        and report["authority"] == "verifier"
        and report["trace"] == list(EXPECTED)
        and report["denied"] == ["out_of_scope"]
        and report["facts"] == 1
    )
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
