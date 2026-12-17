"""End-to-end kernel test: real Controller + real SQLite store + fake runtimes.

It exercises the full trust path: origin/goal claims -> Reason proposes an
Intent -> Executor archives evidence -> finding claim -> planner proves the goal
-> terminal succeeded, with the journal chain verified afterwards.
"""

import json
import queue
import tempfile
import unittest
from pathlib import Path

from red_harness.agent import AgentEvent, AgentEventKind
from red_harness.core import (
    TargetSpec,
    Task,
    Usage,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
    default_run_policy,
)
from red_harness.engine.turn import REPORT_FILE_NAME
from red_harness.kernel.config import AgentSpec, Config, Spec
from red_harness.kernel.runner import Runner, run_session_count
from red_harness.runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock
from red_harness.store import V5Store


class FakeSession:
    def __init__(self, role, workspace_dir, run_id, db_path):
        self.role = role
        self.dir = Path(workspace_dir)
        self.run_id = run_id
        self.db_path = db_path
        self.events_q = queue.Queue()

    def reset(self):
        try:
            (self.dir / REPORT_FILE_NAME).unlink()
        except FileNotFoundError:
            pass

    def prompt(self, text):
        self.dir.mkdir(parents=True, exist_ok=True)
        with V5Store.open_reader(self.db_path) as reader:
            board = reader.board(self.run_id)
        if self.role == "reasoner":
            findings = [claim for claim in board.claims if claim.kind == "finding"]
            if findings:
                report = {
                    "board_revision": board.revision,
                    "proofs": [
                        {
                            "goal_id": "goal",
                            "evidence_id": findings[-1].id,
                            "reason": "the finding is the flag",
                        }
                    ],
                }
            elif not board.intents:
                report = {
                    "board_revision": board.revision,
                    "intents": [
                        {"from": ["origin"], "description": "collect evidence"}
                    ],
                }
            else:
                report = {"board_revision": board.revision}
        else:
            (self.dir / "evidence.txt").write_text("flag{demo}\n", encoding="utf-8")
            intent_id = ""
            for intent in board.intents:
                if intent.state in ("open", "claimed"):
                    intent_id = intent.id
                    break
            report = {
                "intent_id": intent_id,
                "phase": "concluded",
                "claim": {
                    "kind": "finding",
                    "description": "found the flag",
                    "observation_refs": ["obs-1"],
                },
                "observations": [
                    {
                        "local_id": "obs-1",
                        "kind": "demo",
                        "summary": "flag output",
                        "target": "target-1",
                        "evidence_files": ["evidence.txt"],
                    }
                ],
            }
        (self.dir / REPORT_FILE_NAME).write_text(json.dumps(report), encoding="utf-8")
        self.events_q.put(
            AgentEvent(type="settled", data=None, kind=AgentEventKind.SETTLED)
        )

    def events(self):
        return self.events_q

    def logs(self):
        return None

    def usage(self):
        return Usage()

    def abort(self):
        pass

    def close(self):
        pass


class FakeFactory:
    def __init__(self, role, db_path):
        self.role = role
        self.db_path = db_path

    def new_session(self, request):
        return FakeSession(self.role, request.workspace_dir, request.run_id, self.db_path)


class AlwaysAcceptVerifier:
    def verify(self, _request):
        return Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=VerificationLevel.OBSERVED,
            message="verified by deterministic e2e verifier",
        )


class KernelEndToEndTests(unittest.TestCase):
    def test_lifecycle_reaches_terminal_success(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        db = root / "harness.db"

        store = V5Store.open_writer(db)
        policy = default_run_policy()
        policy.exploration.max_concurrent_attempts = 1
        policy.exploration.max_total_intents = 3
        policy.exploration.max_attempts_per_intent = 1
        policy.exploration.engine_poll_interval = 0.02
        policy.exploration.planner_heartbeat = 0.02
        spec = Spec(
            task=Task(id="task-1", objective="find the flag"),
            target=TargetSpec(id="target-1", isolation="caller_managed"),
            policy=policy,
            reasoner=AgentSpec(
                id="reasoner", runtime=FakeFactory("reasoner", db)
            ),
            executor=AgentSpec(
                id="executor", runtime=FakeFactory("executor", db)
            ),
            verifier=AlwaysAcceptVerifier(),
            verifier_digest="e2e-verifier",
        )
        runner = Runner.new(
            Config(
                store=store,
                clock=SystemClock(),
                ids=CryptoIDs(),
                secrets=OSSecrets(),
                workspace=OSWorkspace(),
                workspace_root=str(root / "ws"),
                max_sessions=run_session_count(policy),
                close_timeout=5.0,
                finalize_timeout=5.0,
            )
        )
        try:
            result = runner.run(spec)
        finally:
            runner.close()

        self.assertEqual(result.phase, "terminal")
        self.assertEqual(result.outcome, "succeeded", result.error)
        self.assertEqual(result.error, "")

        with V5Store.open_reader(db) as reader:
            board = reader.board(result.run_id)
            reader.verify_chain(result.run_id)
        kinds = {claim.kind for claim in board.claims}
        self.assertIn("origin", kinds)
        self.assertIn("goal", kinds)
        self.assertIn("finding", kinds)
        self.assertEqual([intent.state for intent in board.intents], ["concluded"])
        goal = [node for node in board.nodes if node.kind == "goal"][0]
        self.assertEqual(goal.state, "met")
        self.assertTrue(
            any(edge.rel == "proves" and edge.to_id == "goal" for edge in board.edges)
        )
        self.assertEqual([artifact.name for artifact in board.artifacts], ["evidence.txt"])


if __name__ == "__main__":
    unittest.main()
