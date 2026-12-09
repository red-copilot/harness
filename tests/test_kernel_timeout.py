"""The Run wall-time budget finalizes ``timed_out`` without becoming a control error."""

import json
import queue
import tempfile
import unittest
from pathlib import Path

from red_harness.agent import AgentEvent, AgentEventKind
from red_harness.core import TargetSpec, Task, Usage, default_run_policy
from red_harness.engine.turn import REPORT_FILE_NAME
from red_harness.kernel.config import AgentSpec, Config, Spec
from red_harness.kernel.runner import Runner, run_session_count
from red_harness.runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock
from red_harness.store import V5Store


class QuietSession:
    def __init__(self, workspace_dir, run_id, db_path):
        self.dir = Path(workspace_dir)
        self.run_id = run_id
        self.db_path = db_path
        self.events_q = queue.Queue()

    def reset(self):
        pass

    def prompt(self, text):
        self.dir.mkdir(parents=True, exist_ok=True)
        with V5Store.open_reader(self.db_path) as reader:
            revision = reader.board(self.run_id).revision
        (self.dir / REPORT_FILE_NAME).write_text(
            json.dumps({"board_revision": revision}), encoding="utf-8"
        )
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


class QuietFactory:
    def __init__(self, db_path):
        self.db_path = db_path

    def new_session(self, request):
        return QuietSession(request.workspace_dir, request.run_id, self.db_path)


class WallTimeTests(unittest.TestCase):
    def test_wall_time_budget_times_out(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        db = root / "harness.db"
        store = V5Store.open_writer(db)

        policy = default_run_policy()
        policy.budget.wall_time = 0.15
        policy.exploration.max_concurrent_attempts = 1
        policy.exploration.engine_poll_interval = 0.01
        policy.exploration.planner_heartbeat = 0.01
        policy.exploration.stagnation_rounds = 1000

        spec = Spec(
            task=Task(id="task-1", objective="never finishes"),
            target=TargetSpec(id="target-1", isolation="caller_managed"),
            policy=policy,
            reasoner=AgentSpec(id="reasoner", runtime=QuietFactory(db)),
            executor=AgentSpec(id="executor", runtime=QuietFactory(db)),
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
        self.assertEqual(result.outcome, "timed_out")
        self.assertIn("wall time exceeded", result.error)
        with V5Store.open_reader(db) as reader:
            reader.verify_chain(result.run_id)


if __name__ == "__main__":
    unittest.main()
