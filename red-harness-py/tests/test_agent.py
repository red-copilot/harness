"""Contract tests for the runtime-neutral agent and terminal result ports.

``core/agent_test.go`` and ``core/result_test.go`` do not exist upstream, so
these pin the JSON shape and defaults that ``core/agent.go`` and
``core/result.go`` declare.
"""

from datetime import datetime, timezone
import json
import unittest

from red_harness.agent import (
    AgentDescriptor,
    AgentEvent,
    AgentEventKind,
    AgentRole,
    ExitStatus,
    Mount,
    Process,
    ProcessSpec,
    SessionResult,
    SessionStatus,
    TurnLimits,
    TurnResult,
)
from red_harness.core import (
    Claim,
    Phase,
    ResourceSpec,
    State,
    Usage,
    Verdict,
)
from red_harness.journal import Board
from red_harness.result import RunResult, result_from
from red_harness.core import canonical_json, dataclass_dict


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


class AgentRoleTests(unittest.TestCase):
    def test_roles(self):
        self.assertEqual(AgentRole.REASONER, "reasoner")
        self.assertEqual(AgentRole.EXECUTOR, "executor")


class AgentDescriptorJsonTests(unittest.TestCase):
    def test_minimal_shape(self):
        self.assertEqual(canonical_json(AgentDescriptor(id="reasoner")), b'{"id":"reasoner"}')

    def test_omitempty_matches_go(self):
        descriptor = AgentDescriptor(
            id="executor",
            image="alpine:3",
            command=["sh", "-c", "true"],
            env={"A": "1"},
            env_from=["HOST"],
            mounts=[Mount(source="/tmp", destination="/work", read_only=True)],
            network="none",
            cap_add=["NET_ADMIN"],
            resources=ResourceSpec(cpus="1", memory="256m", pids_limit=64),
        )
        data = dataclass_dict(descriptor)
        self.assertEqual(data["id"], "executor")
        self.assertEqual(data["image"], "alpine:3")
        self.assertEqual(data["command"], ["sh", "-c", "true"])
        self.assertEqual(data["env"], {"A": "1"})
        self.assertEqual(data["env_from"], ["HOST"])
        self.assertEqual(
            data["mounts"], [{"source": "/tmp", "destination": "/work", "read_only": True}]
        )
        self.assertEqual(data["network"], "none")
        self.assertEqual(data["cap_add"], ["NET_ADMIN"])
        self.assertEqual(data["resources"], {"cpus": "1", "memory": "256m", "pids_limit": 64})

    def test_empty_resources_are_omitted(self):
        self.assertNotIn("resources", dataclass_dict(AgentDescriptor(id="x")))

    def test_runtime_raw_message_round_trip(self):
        descriptor = AgentDescriptor(id="x", runtime={"model": "m"})
        self.assertEqual(dataclass_dict(descriptor)["runtime"], {"model": "m"})


class BuildAgentRuntime:
    """Shared helpers for the excluded-field tests."""

    def test_turn_result_report_is_json_negative(self):
        result = TurnResult(
            assistant_text="done",
            report=b'{"phase":"concluded"}',
            usage=Usage(input_tokens=3),
        )
        public = result.to_public_dict()
        self.assertEqual(public["assistant_text"], "done")
        self.assertEqual(public["usage"]["input_tokens"], 3)
        self.assertNotIn("report", public)
        self.assertEqual(result.report, b'{"phase":"concluded"}')

        encoded = canonical_json(result)
        self.assertNotIn(b'"report"', encoded)
        self.assertNotIn(b"phase", encoded)
        self.assertNotIn("report", dataclass_dict(result))

    def test_turn_result_omits_empty_usage(self):
        self.assertEqual(TurnResult().to_public_dict(), {})
        self.assertEqual(canonical_json(TurnResult()), b"{}")

    def test_agent_event_json_negative_fields(self):
        event = AgentEvent(
            type="tool_use",
            data={"id": "t1"},
            kind=AgentEventKind.TOOL_START,
            text="listing",
            tools=["bash"],
            tool="bash",
            tool_path="/work/out",
            writes_file=True,
        )
        public = event.to_public_dict()
        self.assertEqual(public, {"type": "tool_use", "data": {"id": "t1"}})
        encoded = json.loads(canonical_json(event))
        self.assertEqual(encoded, {"type": "tool_use", "data": {"id": "t1"}})
        for key in ("kind", "text", "tools", "tool", "tool_path", "writes_file"):
            self.assertNotIn(key, dataclass_dict(event))
        # The control view still exists on the instance.
        self.assertEqual(event.kind, AgentEventKind.TOOL_START)
        self.assertTrue(event.writes_file)

    def test_agent_event_omits_empty_data(self):
        self.assertEqual(canonical_json(AgentEvent(type="end")), b'{"type":"end"}')


class TurnLimitsTests(unittest.TestCase):
    def test_zero_defaults(self):
        limits = TurnLimits()
        self.assertEqual(limits.max_tool_calls, 0)
        self.assertEqual(limits.max_assistant_bytes, 0)
        self.assertEqual(limits.tool_timeout, 0.0)
        self.assertFalse(limits.report_only)
        self.assertIsNone(limits.stop_when)

    def test_stop_when_is_callable_or_none(self):
        limits = TurnLimits(stop_when=lambda: True)
        self.assertTrue(limits.stop_when())
        self.assertIsNone(TurnLimits().stop_when)


class SessionTests(unittest.TestCase):
    def test_status_vocabulary(self):
        self.assertEqual(
            (
                SessionStatus.RUNNING,
                SessionStatus.SUCCEEDED,
                SessionStatus.FAILED,
                SessionStatus.CANCELLED,
            ),
            ("running", "succeeded", "failed", "cancelled"),
        )

    def test_session_result_omitempty(self):
        minimal = SessionResult(id="s1", status=SessionStatus.SUCCEEDED)
        self.assertEqual(dataclass_dict(minimal), {"id": "s1", "status": "succeeded"})
        full = SessionResult(
            id="s1",
            status=SessionStatus.FAILED,
            exit_code=7,
            usage=Usage(tool_calls=2),
            error="boom",
        )
        self.assertEqual(
            dataclass_dict(full),
            {
                "id": "s1",
                "status": "failed",
                "exit_code": 7,
                "usage": {"tool_calls": 2},
                "error": "boom",
            },
        )


class ProcessSpecTests(unittest.TestCase):
    def test_defaults(self):
        spec = ProcessSpec()
        self.assertEqual(spec.image, "")
        self.assertEqual(spec.command, [])
        self.assertEqual(spec.env, {})
        self.assertEqual(spec.mounts, [])
        self.assertFalse(spec.read_only_root)
        self.assertEqual(spec.pids_limit, 0)
        self.assertEqual(spec.publish, [])

    def test_exit_status(self):
        self.assertEqual(ExitStatus().code, 0)
        self.assertEqual(ExitStatus(42).code, 42)

    def test_process_is_abstract(self):
        with self.assertRaises(TypeError):
            Process()  # type: ignore[abstract]


class RunResultTests(unittest.TestCase):
    def test_result_from_projects_state_and_board(self):
        state = State(
            run_id="run-1",
            phase=Phase.TERMINAL,
            outcome="succeeded",
            head_seq=1,
            usage=Usage(input_tokens=1, output_tokens=2),
            error="",
            started_at=at(1),
            finished_at=at(2),
        )
        board = Board(run_id="run-1")
        board.claims.append(
            Claim(
                id="c1",
                run_id="run-1",
                task_id="t1",
                kind="finding",
                description="found",
            )
        )
        verdict = Verdict(authority="graph", success=True)

        result = result_from(state, board, verdict)
        self.assertIsInstance(result, RunResult)
        self.assertEqual(result.run_id, "run-1")
        self.assertEqual(result.phase, Phase.TERMINAL)
        self.assertEqual(result.outcome, "succeeded")
        self.assertIs(result.verdict, verdict)
        self.assertEqual([c.id for c in result.claims], ["c1"])
        self.assertIs(result.claims, board.claims)
        self.assertEqual(result.intents, [])
        self.assertEqual(result.usage.input_tokens, 1)
        self.assertEqual(result.started_at, at(1))
        self.assertEqual(result.finished_at, at(2))

    def test_empty_result_encodes_as_empty_object(self):
        self.assertEqual(canonical_json(RunResult()), b"{}")

    def test_run_result_json_shape(self):
        result = RunResult(
            run_id="run-1",
            phase=Phase.TERMINAL,
            outcome="failed",
            claims=[
                Claim(
                    id="c1",
                    run_id="run-1",
                    task_id="t1",
                    kind="origin",
                    description="start",
                )
            ],
        )
        data = dataclass_dict(result)
        self.assertEqual(data["run_id"], "run-1")
        self.assertEqual(data["phase"], "terminal")
        self.assertEqual(data["outcome"], "failed")
        self.assertEqual(data["claims"][0]["id"], "c1")


if __name__ == "__main__":
    unittest.main()
