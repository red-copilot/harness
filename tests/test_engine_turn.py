"""Turn protocol tests, ported from engine/turn_test.go."""

import queue
import unittest
from datetime import datetime, timezone

from red_harness.agent import AgentEvent, AgentEventKind, TurnLimits
from red_harness.core import Usage
from red_harness.engine.explore import should_conclude
from red_harness.engine.turn import (
    Achieved,
    AgentUnavailable,
    CancelToken,
    MissingReport,
    SessionClosed,
    ToolTimeout,
    is_report_path,
    run_agent_turn,
)


class Clock:
    def now(self):
        return datetime.now(timezone.utc)


class FakeSession:
    def __init__(self, events):
        self._events = queue.Queue()
        for event in events:
            self._events.put(event)
        self.aborted = False
        self.prompts = []

    def prompt(self, text):
        self.prompts.append(text)

    def reset(self):
        pass

    def events(self):
        return self._events

    def logs(self):
        return queue.Queue()

    def usage(self):
        return Usage()

    def abort(self, timeout=None):
        self.aborted = True

    def close(self):
        pass


def settled():
    return AgentEvent(type="settled", data=None, kind=AgentEventKind.SETTLED)


class TurnTests(unittest.TestCase):
    def test_rejects_oversized_event_before_sink(self):
        session = FakeSession(
            [
                AgentEvent(type="tool_end", data=b"x" * 11, kind=AgentEventKind.TOOL_END),
                settled(),
            ]
        )
        calls = []
        with self.assertRaises(AgentUnavailable) as ctx:
            run_agent_turn(
                session, "prompt", TurnLimits(max_assistant_bytes=10),
                lambda typ, data: calls.append(typ), Clock(),
            )
        self.assertIn("event limit", str(ctx.exception))
        self.assertEqual(calls, [])
        self.assertTrue(session.aborted)

    def test_report_only_ignores_investigation_tools(self):
        """A stray tool must not discard the conclude turn.

        Hard challenges were failing because the model reached for bash while
        writing the report. Aborting there threw away the attempt.
        """
        session = FakeSession(
            [
                AgentEvent(
                    type="tool_start", data=None, kind=AgentEventKind.TOOL_START,
                    tool="bash", tool_path="scan.sh",
                ),
                AgentEvent(type="tool_end", data=None, kind=AgentEventKind.TOOL_END),
                settled(),
            ]
        )
        result = run_agent_turn(
            session, "prompt", TurnLimits(report_only=True), None, Clock()
        )
        # The tool is not counted and the turn is not aborted: the model may
        # still write the report after it. The conclude deadline is the bound.
        self.assertFalse(session.aborted)
        self.assertEqual(result.report, b"")

    def test_report_only_allows_report_write(self):
        session = FakeSession(
            [
                AgentEvent(
                    type="tool_start", data=None, kind=AgentEventKind.TOOL_START,
                    tool="write", tool_path="/workspace/report.json", writes_file=True,
                ),
                settled(),
            ]
        )
        result = run_agent_turn(session, "prompt", TurnLimits(report_only=True), None, Clock())
        self.assertFalse(session.aborted)
        self.assertEqual(result.report, b"")

    def test_tool_budget_counts_non_report_tools(self):
        session = FakeSession(
            [
                AgentEvent(type="t1", data=None, kind=AgentEventKind.TOOL_START, tool="bash", tool_path="a"),
                AgentEvent(type="t2", data=None, kind=AgentEventKind.TOOL_START, tool="bash", tool_path="b"),
                settled(),
            ]
        )
        with self.assertRaises(AgentUnavailable) as ctx:
            run_agent_turn(session, "p", TurnLimits(max_tool_calls=1), None, Clock())
        self.assertIn("tool call limit", str(ctx.exception))

    def test_stop_when_raises_achieved(self):
        session = FakeSession(
            [
                AgentEvent(type="t", data=None, kind=AgentEventKind.TOOL_START, tool="bash", tool_path="a"),
                AgentEvent(type="e", data=None, kind=AgentEventKind.TOOL_END),
                settled(),
            ]
        )
        with self.assertRaises(Achieved):
            run_agent_turn(session, "p", TurnLimits(stop_when=lambda: True), None, Clock())

    def test_assistant_text_and_cancellation(self):
        session = FakeSession(
            [
                AgentEvent(type="m", data=None, kind=AgentEventKind.MESSAGE, text="hello"),
                settled(),
            ]
        )
        result = run_agent_turn(session, "p", TurnLimits(), None, Clock())
        self.assertEqual(result.assistant_text, "hello")

        token = CancelToken()
        token.cancel()
        with self.assertRaises(AgentUnavailable):
            run_agent_turn(FakeSession([settled()]), "p", TurnLimits(), None, Clock(), cancel=token)

class ConcludeGateTests(unittest.TestCase):
    def test_a_tool_timeout_is_summarized(self):
        err = ToolTimeout("tool timeout after 30.0s")
        self.assertTrue(should_conclude(err, None))

    def test_a_dead_session_is_not_summarized(self):
        err = SessionClosed("agent event stream closed before settlement")
        self.assertFalse(should_conclude(err, None))

    def test_a_missing_report_is_summarized(self):
        self.assertTrue(should_conclude(MissingReport("report.json"), None))


    def test_report_path(self):
        self.assertTrue(is_report_path("report.json"))
        self.assertTrue(is_report_path("/workspace/report.json"))
        self.assertFalse(is_report_path("/tmp/report.json"))


if __name__ == "__main__":
    unittest.main()
