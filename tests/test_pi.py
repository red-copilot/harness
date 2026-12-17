"""Tests for the Pi RPC adapter (port of pi/*_test.go).

No Docker or real ``pi`` binary is required: every test injects a fake
subprocess built from in-memory pipes/``io.BytesIO``.
"""

from __future__ import annotations

import io
import json
import os
import queue
import select
import tempfile
import threading
import time
import unittest

from red_harness.adapters import pi
from red_harness.agent import AgentEvent, AgentEventKind, ExitStatus, Process
from red_harness.core import AgentDescriptor, Redactor
from red_harness.engine.ports import RuntimeRequest

# --- fake subprocess ----------------------------------------------------------


class _QueueReader:
    """Blocking byte reader fed by :meth:`feed`; ``None`` signals EOF."""

    def __init__(self) -> None:
        self._queue: queue.Queue[bytes | None] = queue.Queue()
        self._buffer = b""
        self._eof = False

    def feed(self, data: bytes | str) -> None:
        if isinstance(data, str):
            data = data.encode("utf-8")
        self._queue.put(data)

    def eof(self) -> None:
        self._eof = True
        self._queue.put(None)

    def readline(self, limit: int = -1) -> bytes:
        while b"\n" not in self._buffer and not self._eof:
            item = self._queue.get()
            if item is None:
                self._eof = True
                break
            self._buffer += item
        if not self._buffer:
            return b""
        if limit is not None and limit > 0 and len(self._buffer) > limit:
            out, self._buffer = self._buffer[:limit], self._buffer[limit:]
            return out
        if b"\n" in self._buffer:
            index = self._buffer.index(b"\n") + 1
            out, self._buffer = self._buffer[:index], self._buffer[index:]
            return out
        out, self._buffer = self._buffer, b""
        return out


class _RecordingStdin:
    def __init__(self) -> None:
        self.writes: list[bytes] = []
        self.closed = False

    def write(self, data: bytes) -> int:
        self.writes.append(bytes(data))
        return len(data)

    def close(self) -> None:
        self.closed = True


class _ScriptingStdin(_RecordingStdin):
    """Answers each command with a success response, like the Go test fake."""

    def __init__(self, reader: _QueueReader) -> None:
        super().__init__()
        self._reader = reader

    def write(self, data: bytes) -> int:
        written = super().write(data)
        command = json.loads(data.decode("utf-8"))
        response = {
            "type": "response",
            "id": command.get("id"),
            "command": command.get("type"),
            "success": True,
            "data": {},
        }
        self._reader.feed((json.dumps(response) + "\n").encode("utf-8"))
        return written


class FakeProcess(Process):
    def __init__(self, stdout: bytes = b"", stderr: bytes = b"", scripted: bool = False) -> None:
        if scripted:
            self._reader: _QueueReader | io.BytesIO = _QueueReader()
            self._stdin: _RecordingStdin = _ScriptingStdin(self._reader)
        else:
            self._reader = io.BytesIO(stdout)
            self._stdin = _RecordingStdin()
        self._stderr = io.BytesIO(stderr)
        self._exited = threading.Event()
        self.exit_code = 0
        self.killed = False
        self.kill_error: BaseException | None = None

    def stdin(self):
        return self._stdin

    def stdout(self):
        return self._reader

    def stderr(self):
        return self._stderr

    def wait(self, ctx=None) -> ExitStatus:
        self._exited.wait()
        return ExitStatus(self.exit_code)

    def kill(self, ctx=None) -> None:
        self.killed = True
        if self.kill_error is not None:
            raise self.kill_error
        self.exit()

    def exit(self, code: int = 0) -> None:
        self.exit_code = code
        if isinstance(self._reader, _QueueReader):
            self._reader.eof()
        self._exited.set()

    def feed(self, data: bytes | str) -> None:
        if not isinstance(self._reader, _QueueReader):
            raise AssertionError("feed requires a scripted process")
        self._reader.feed(data)


class RecordingStarter:
    def __init__(self) -> None:
        self.specs: list[pi.ProcessSpec] = []
        self.process = FakeProcess()

    def start(self, spec):
        self.specs.append(spec)
        return self.process


class PipeStdinProcess:
    """A process whose stdin is a real OS pipe, for transport-level tests.

    The in-memory ``_RecordingStdin`` proves what the session *wrote*; only a
    real pipe proves the bytes left the interpreter's buffer and reached the
    child. Stdout/stderr stay in memory so the readers see EOF immediately —
    a buffered reader closed under a blocked read would hang the test.
    """

    def __init__(self) -> None:
        self.stdin_read, stdin_write = os.pipe()
        self._stdin = io.BufferedWriter(io.FileIO(stdin_write, "w"), 8192)
        self._stdout = io.BytesIO()
        self._stderr = io.BytesIO()
        self._done = threading.Event()

    def stdin(self):
        return self._stdin

    def stdout(self):
        return self._stdout

    def stderr(self):
        return self._stderr

    def wait(self, ctx=None) -> ExitStatus:
        self._done.wait()
        return ExitStatus(0)

    def kill(self, ctx=None) -> None:
        self._done.set()

    def exit(self) -> None:
        self._done.set()

    def read_stdin(self) -> bytes:
        """Block until one command lands on the pipe, then return it."""
        ready, _, _ = select.select([self.stdin_read], [], [], 2.0)
        if not ready:
            raise AssertionError("stdin data never reached the OS pipe")
        return os.read(self.stdin_read, 4096)

    def close(self) -> None:
        self.exit()
        self._stdin.close()
        os.close(self.stdin_read)


def next_event(session: pi.Session, timeout: float = 1.0):
    return session.events().get(timeout=timeout)


def drain_until_eof(session: pi.Session, timeout: float = 2.0) -> list:
    events = []
    deadline = time.monotonic() + timeout
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise AssertionError(f"event stream did not close; got {events!r}")
        try:
            event = session.events().get(timeout=remaining)
        except queue.Empty:
            raise AssertionError(f"event stream did not close; got {events!r}") from None
        if event is None:
            return events
        events.append(event)


def make_request(**overrides) -> RuntimeRequest:
    values = dict(
        run_id="run",
        session_id="executor",
        role="executor",
        agent=AgentDescriptor(id="executor", image="image"),
        task=None,
        target=None,
        workspace_dir="",
        task_dir="",
        skills_dir="",
    )
    values.update(overrides)
    return RuntimeRequest(**values)


# --- framing / normalization --------------------------------------------------


class FramingTests(unittest.TestCase):
    def test_strict_lf_rejects_cr_only_line(self):
        proc = FakeProcess(b'{"type":"agent_end"}\r')
        session = pi.Session(proc)
        try:
            event = next_event(session)
            self.assertEqual(event.type, "rpc.malformed")
            self.assertEqual(event.kind, AgentEventKind.ERROR)
            self.assertIsInstance(session.protocol_error, pi.RPCProtocolError)
        finally:
            proc.exit()
            session.close()

    def test_partial_line_without_newline_fails_closed(self):
        proc = FakeProcess(b'{"type":"agent_settled"}')
        session = pi.Session(proc)
        try:
            event = next_event(session)
            self.assertEqual(event.type, "rpc.malformed")
            self.assertEqual(event.kind, AgentEventKind.ERROR)
            self.assertEqual(
                event.data["error"], "strict LF framing required"
            )
        finally:
            proc.exit()
            session.close()

    def test_garbage_line_is_reported_not_skipped(self):
        proc = FakeProcess(b"binary\x00garbage\n")
        session = pi.Session(proc)
        try:
            event = next_event(session)
            self.assertEqual(event.type, "rpc.malformed")
            self.assertEqual(event.kind, AgentEventKind.ERROR)
            self.assertIsInstance(session.protocol_error, pi.RPCProtocolError)
        finally:
            proc.exit()
            session.close()

    def test_unknown_response_id_is_audit_only(self):
        proc = FakeProcess(
            b'{"type":"response","id":"not-pending","success":true}\n'
        )
        session = pi.Session(proc)
        try:
            event = next_event(session)
            self.assertEqual(event.type, "response")
            self.assertEqual(event.kind, "")
            self.assertIsNone(session.protocol_error)
        finally:
            proc.exit()
            session.close()

    def test_oversized_frame_is_rejected_with_typed_error(self):
        line = b'{"type":"agent_end","pad":"' + b"a" * 100 + b'"}\n'
        proc = FakeProcess(line)
        session = pi.Session(proc, max_frame_bytes=16)
        try:
            event = next_event(session)
            self.assertEqual(event.type, "rpc.too_large")
            self.assertEqual(event.kind, AgentEventKind.ERROR)
            self.assertIsInstance(session.protocol_error, pi.RPCFrameTooLargeError)
            self.assertEqual(session.protocol_error.limit, 16)
        finally:
            proc.exit()
            session.close()


class CompletionTests(unittest.TestCase):
    def test_agent_end_is_not_completion_but_agent_settled_is(self):
        proc = FakeProcess(b'{"type":"agent_end"}\n{"type":"agent_settled"}\n')
        session = pi.Session(proc)
        try:
            end = next_event(session)
            settled = next_event(session)
        finally:
            proc.exit()
            session.close()
        self.assertEqual(end.type, "agent_end")
        self.assertEqual(end.kind, AgentEventKind.END)
        self.assertNotEqual(end.kind, AgentEventKind.SETTLED)
        self.assertEqual(settled.type, "agent_settled")
        self.assertEqual(settled.kind, AgentEventKind.SETTLED)

    def test_normalize_event_maps_pi_wire_records(self):
        line = (
            b'{"type":"turn_end","message":{"content":['
            b'{"type":"text","text":"hello\\nworld"},'
            b'{"type":"toolCall","name":"bash"}]}}'
        )
        event = pi.normalize_event("turn_end", line)
        self.assertEqual(event.kind, AgentEventKind.MESSAGE)
        self.assertEqual(event.text, "hello\nworld")
        self.assertEqual(event.tools, ["bash"])
        self.assertEqual(bytes(event.data), line)

        event = pi.normalize_event(
            "message_end",
            b'{"type":"message_end","message":{"content":[]},'
            b'"toolResults":[{"toolName":"bash"}]}',
        )
        self.assertEqual(event.tools, ["bash"])

        # A malformed record stays audit-only, it does not fabricate a kind.
        event = pi.normalize_event("turn_end", b"not json")
        self.assertEqual(event.kind, AgentEventKind.MESSAGE)
        self.assertEqual(event.text, "")
        self.assertEqual(event.tools, [])


class ToolNormalizationTests(unittest.TestCase):
    def test_write_tool_extracts_path_and_marks_file_write(self):
        line = (
            b'{"type":"tool_execution_start","toolName":"write",'
            b'"args":{"path":"/workspace/report.json"}}'
        )
        tool, path, writes = pi.parse_tool_start(line)
        self.assertEqual(tool, "write")
        self.assertEqual(path, "/workspace/report.json")
        self.assertTrue(writes)

        event = pi.normalize_event("tool_execution_start", line)
        self.assertEqual(event.kind, AgentEventKind.TOOL_START)
        self.assertEqual(event.tool, "write")
        self.assertEqual(event.tool_path, "/workspace/report.json")
        self.assertTrue(event.writes_file)

    def test_non_write_tool_is_not_a_file_write(self):
        line = (
            b'{"type":"tool_execution_start","toolName":"bash",'
            b'"args":{"command":"ls"}}'
        )
        event = pi.normalize_event("tool_execution_start", line)
        self.assertEqual(event.kind, AgentEventKind.TOOL_START)
        self.assertEqual(event.tool, "bash")
        self.assertEqual(event.tool_path, "")
        self.assertFalse(event.writes_file)

    def test_tool_end_closes_the_tool_window(self):
        event = pi.normalize_event(
            "tool_execution_end", b'{"type":"tool_execution_end","toolName":"bash"}'
        )
        self.assertEqual(event.kind, AgentEventKind.TOOL_END)


# --- session lifecycle --------------------------------------------------------


class SessionTests(unittest.TestCase):
    def test_usage_accounting(self):
        stdout = (
            b'{"type":"message_start","message":{"role":"assistant"}}\n'
            b'{"type":"message_end","message":{"role":"assistant","usage":'
            b'{"input":10,"output":5,"totalTokens":15,"cost":{"total":0.25}}}}\n'
            b'{"type":"tool_execution_start","toolName":"bash"}\n'
        )
        proc = FakeProcess(stdout)
        session = pi.Session(proc)
        proc.exit()
        drain_until_eof(session)
        usage = session.usage()
        session.close()
        self.assertEqual(usage.model_calls, 1)
        self.assertEqual(usage.tool_calls, 1)
        self.assertEqual(usage.input_tokens, 10)
        self.assertEqual(usage.output_tokens, 5)
        self.assertEqual(usage.total_tokens, 15)
        self.assertAlmostEqual(usage.cost_usd, 0.25)

    def test_prompt_with_newlines_is_one_json_line(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        try:
            session.prompt("line one\nline two", timeout=1.0)
        finally:
            session.close()
        writes = proc.stdin().writes
        prompt_writes = [data for data in writes if json.loads(data)["type"] == "prompt"]
        self.assertEqual(len(prompt_writes), 1)
        payload = prompt_writes[0]
        self.assertTrue(payload.endswith(b"\n"))
        self.assertEqual(payload.count(b"\n"), 1)
        decoded = json.loads(payload)
        self.assertEqual(decoded["message"], "line one\nline two")

    def test_prompt_wait_is_bounded_even_when_process_does_not_reply(self):
        proc = FakeProcess()
        session = pi.Session(proc, close_timeout=0.05)
        started = time.monotonic()
        try:
            with self.assertRaises(pi.RPCTimeoutError):
                session.prompt("never answered", timeout=0.05)
            self.assertLess(time.monotonic() - started, 0.5)
        finally:
            session.close()

    def test_reset_allows_a_second_turn(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        try:
            session.prompt("first", timeout=1.0)
            session.reset(timeout=1.0)
            session.prompt("second", timeout=1.0)
        finally:
            session.close()
        types = [json.loads(data)["type"] for data in proc.stdin().writes]
        self.assertEqual(types, ["prompt", "new_session", "prompt"])

    def test_event_queue_overflow_fails_pending_rpc_and_still_delivers_eof(self):
        proc = FakeProcess()
        session = pi.Session(proc, close_timeout=0.05)
        for _ in range(session._events.maxsize):
            session._events.put_nowait(AgentEvent(type="queued", kind=AgentEventKind.MESSAGE))
        session._emit_event(AgentEvent(type="overflow", kind=AgentEventKind.MESSAGE))
        self.assertTrue(session._streams_closed.is_set())
        self.assertIsInstance(session.protocol_error, pi.RPCProtocolError)
        session.close()
        self.assertIn(None, list(session.events().queue))

    def test_agent_end_event_does_not_settle(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        try:
            session.prompt("go", timeout=1.0)
            proc.feed(b'{"type":"agent_end"}\n')
            event = next_event(session)
            self.assertEqual(event.kind, AgentEventKind.END)
            proc.feed(b'{"type":"agent_settled"}\n')
            settled = next_event(session)
            self.assertEqual(settled.kind, AgentEventKind.SETTLED)
        finally:
            session.close()

    def test_abort_is_idempotent(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        try:
            session.abort(timeout=1.0)
            session.abort(timeout=1.0)
        finally:
            session.close()
        types = [json.loads(data)["type"] for data in proc.stdin().writes]
        self.assertEqual(types, ["abort"])

    def test_a_new_prompt_can_be_aborted_again(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        try:
            session.abort(timeout=1.0)
            session.prompt("next", timeout=1.0)
            session.abort(timeout=1.0)
        finally:
            session.close()
        types = [json.loads(data)["type"] for data in proc.stdin().writes]
        self.assertEqual(types, ["abort", "prompt", "abort"])

    def test_abort_is_concurrency_safe(self):
        proc = FakeProcess(scripted=True)
        session = pi.Session(proc, close_timeout=0.05)
        errors: list[BaseException] = []

        def run() -> None:
            try:
                session.abort(timeout=1.0)
            except BaseException as err:  # noqa: BLE001 - test capture
                errors.append(err)

        try:
            threads = [threading.Thread(target=run) for _ in range(4)]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(2.0)
        finally:
            session.close()
        self.assertEqual(errors, [])
        types = [json.loads(data)["type"] for data in proc.stdin().writes]
        self.assertEqual(types, ["abort"])

    def test_close_is_idempotent_and_emits_eof(self):
        proc = FakeProcess()
        session = pi.Session(proc, close_timeout=0.05)
        session.close()
        session.close()
        self.assertTrue(proc.stdin().closed)
        self.assertTrue(proc.killed)
        self.assertIsNone(session.events().get(timeout=1.0))
        self.assertIsNone(session.logs().get(timeout=1.0))

    def test_unexpected_exit_emits_failure_event(self):
        proc = FakeProcess()
        session = pi.Session(proc)
        try:
            proc.exit(2)
            event = next_event(session)
            self.assertEqual(event.type, "rpc.exit")
            self.assertEqual(event.kind, AgentEventKind.ERROR)
            self.assertIn("exited", event.text)
            self.assertEqual(event.data["exit_code"], 2)
        finally:
            session.close()

    def test_stderr_is_streamed_as_logs(self):
        proc = FakeProcess(b"", stderr=b"warning\n")
        session = pi.Session(proc)
        try:
            log = session.logs().get(timeout=1.0)
            self.assertEqual(log.stream, "stderr")
            self.assertEqual(log.text, "warning\n")
        finally:
            proc.exit()
            session.close()


# --- command construction / factory -------------------------------------------


class CommandTests(unittest.TestCase):
    def test_reasoner_is_read_and_write_only(self):
        command = pi.build_command(
            AgentDescriptor(id="planner"), "reasoner", pi.Config()
        )
        joined = " ".join(command)
        self.assertIn("--tools read,write", joined)
        self.assertNotIn("bash", joined)

    def test_executor_uses_default_and_configured_tools(self):
        command = pi.build_command(AgentDescriptor(id="e"), "executor", pi.Config())
        self.assertIn("--tools read,bash,edit,write", " ".join(command))

        command = pi.build_command(
            AgentDescriptor(id="e"), "executor", pi.Config(tools=["read", "bash"])
        )
        self.assertIn("--tools read,bash", " ".join(command))

    def test_command_carries_the_system_prompt(self):
        command = pi.build_command(
            AgentDescriptor(id="e"),
            "executor",
            pi.Config(toolchain=["nuclei"]),
        )
        joined = "\n".join(command)
        self.assertIn("--append-system-prompt", joined)
        self.assertIn("nuclei:", joined)

    def test_command_is_hardened_and_shell_free(self):
        command = pi.build_command(AgentDescriptor(id="e"), "executor", pi.Config())
        self.assertEqual(command[0], "pi")
        for flag in (
            "--mode",
            "rpc",
            "--no-session",
            "--no-approve",
            "--no-context-files",
            "--no-extensions",
            "--no-mcp",
            "--no-prompt-templates",
            "--no-themes",
            "--no-skills",
            "--offline",
        ):
            self.assertIn(flag, command)


class PromptCompositionTests(unittest.TestCase):
    def test_system_prompt_declares_the_toolchain(self):
        prompt = pi.compose_system_prompt(
            pi.Config(
                system_prompt="You are an operator.",
                toolchain=["nuclei", "searchsploit", "my-custom-scanner"],
            )
        )
        for want in (
            "You are an operator.",
            "nuclei: template-driven vulnerability scan",
            "$NUCLEI_TEMPLATES",
            "searchsploit -m",
            "my-custom-scanner",
        ):
            self.assertIn(want, prompt)
        self.assertNotIn("Controlled channel", prompt)

    def test_system_prompt_describes_the_channel(self):
        prompt = pi.compose_system_prompt(
            pi.Config(reverse_shell=pi.ReverseShell(ports=[4444, 8080]))
        )
        for want in (
            "$REVERSE_HOST",
            "$REVERSE_PORT",
            "$REVERSE_LISTEN_PORT",
            "4444,8080",
            "never use localhost",
        ):
            self.assertIn(want, prompt)

    def test_knowledge_rule_only_with_a_knowledge_base(self):
        with_kb = pi.compose_system_prompt(pi.Config(toolchain=["nmap", "searchsploit"]))
        self.assertIn("Knowledge rule", with_kb)
        self.assertIn("citable id", with_kb)
        without_kb = pi.compose_system_prompt(pi.Config(toolchain=["nmap", "curl"]))
        self.assertNotIn("Knowledge rule", without_kb)


class ReverseShellTests(unittest.TestCase):
    def test_publishes_every_port(self):
        env, publish = pi.reverse_shell_env(
            pi.ReverseShell(
                host="10.0.0.9", ports=[4444, 8080], host_ports=[4444, 8080]
            ),
            [],
            "session-1",
        )
        self.assertEqual(env["REVERSE_HOST"], "10.0.0.9")
        self.assertEqual(env["REVERSE_PORT"], "4444")
        self.assertEqual(env["REVERSE_PORTS"], "4444,8080")
        self.assertEqual(env["REVERSE_LISTEN_PORT"], "4444")
        self.assertEqual(publish, ["4444:4444", "8080:8080"])

    def test_without_host_fails_closed(self):
        # Loopback is never offered as a callback address, so derivation fails
        # closed without any DNS lookup.
        with self.assertRaises(pi.RPCProtocolError):
            pi.reverse_shell_env(
                pi.ReverseShell(ports=[4444]), ["127.0.0.1:9"], "session-1"
            )
        with self.assertRaises(pi.RPCProtocolError):
            pi.reverse_shell_env(
                pi.ReverseShell(host="10.0.0.9", ports=[0]), [], "session-1"
            )

    def test_derived_host_port_is_stable(self):
        self.assertEqual(
            pi.derived_host_port("session-1", 0),
            pi.derived_host_port("session-1", 0),
        )
        self.assertTrue(41000 <= pi.derived_host_port("session-1", 0) < 49000)


class FactoryTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = self.tmp.name

    def test_new_session_builds_a_hardened_process_spec(self):
        starter = RecordingStarter()
        workspace = os.path.join(self.root, "workspace")
        os.makedirs(workspace)
        request = make_request(
            agent=AgentDescriptor(id="executor", image="myimage"),
            workspace_dir=workspace,
            task_dir=self.root,
            skills_dir=self.root,
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            spec = starter.specs[0]
            self.assertEqual(spec.image, "myimage")
            self.assertTrue(spec.read_only_root)
            self.assertEqual(spec.pids_limit, 256)
            self.assertEqual(spec.memory, "2g")
            self.assertEqual(spec.cpus, "2")
            self.assertEqual(spec.cap_add, ["NET_RAW"])
            self.assertEqual(spec.env["HOME"], "/workspace")
            self.assertEqual(spec.env["PI_CODING_AGENT_DIR"], "/workspace/.pi")
            self.assertTrue(spec.name.startswith("harness_pi_"))
            self.assertEqual(spec.labels["harness.run_id"], "run")
            for mount in spec.mounts:
                self.assertNotIn("docker.sock", mount.source)
                self.assertNotIn("docker.sock", mount.destination)
        finally:
            starter.process.exit()
            session.close()

    def test_invalid_models_json_is_rejected_before_starting(self):
        starter = RecordingStarter()
        request = make_request(
            agent=AgentDescriptor(
                id="planner", runtime={"models_json": "not-json"}
            ),
            workspace_dir=self.root,
        )
        with self.assertRaises(pi.RPCProtocolError):
            pi.new_factory().with_starter(starter).new_session(request)
        self.assertEqual(starter.specs, [])

    def test_models_json_is_redacted_before_writing(self):
        secret = 'sk-"live\\models-secret'
        models_json = json.dumps(
            {"providers": {"p": {"apiKey": secret}}}
        )
        starter = RecordingStarter()
        request = make_request(
            role="reasoner",
            agent=AgentDescriptor(
                id="planner", runtime={"models_json": models_json}
            ),
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
            redactor=Redactor(secret),
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            path = os.path.join(self.root, ".pi", "models.json")
            with open(path, encoding="utf-8") as handle:
                written = handle.read()
            self.assertNotIn(secret, written)
            json.loads(written)  # still valid JSON
        finally:
            starter.process.exit()
            session.close()

    def test_models_json_refuses_a_symlinked_file(self):
        """The workspace is agent-writable, so a link there must not redirect us.

        Regression: writing through `.pi/models.json` followed a symlink and
        overwrote whatever host file it pointed at.
        """
        host_file = os.path.join(self.root, "host.txt")
        with open(host_file, "w", encoding="utf-8") as handle:
            handle.write("HOST_SECRET")
        pi_dir = os.path.join(self.root, ".pi")
        os.makedirs(pi_dir)
        os.symlink(host_file, os.path.join(pi_dir, "models.json"))
        request = make_request(
            agent=AgentDescriptor(
                id="planner", runtime={"models_json": json.dumps({"a": 1})}
            ),
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
        )

        with self.assertRaises(pi.RPCProtocolError) as ctx:
            pi.new_factory().with_starter(RecordingStarter()).new_session(request)

        self.assertIn("symlink", str(ctx.exception))
        with open(host_file, encoding="utf-8") as handle:
            self.assertEqual(handle.read(), "HOST_SECRET")

    def test_models_json_refuses_a_symlinked_config_directory(self):
        host_dir = os.path.join(self.root, "host")
        os.makedirs(host_dir)
        workspace = os.path.join(self.root, "workspace")
        os.makedirs(workspace)
        os.symlink(host_dir, os.path.join(workspace, ".pi"))
        request = make_request(
            agent=AgentDescriptor(
                id="planner", runtime={"models_json": json.dumps({"a": 1})}
            ),
            workspace_dir=workspace,
            task_dir=self.root,
            skills_dir=self.root,
        )

        with self.assertRaises(pi.RPCProtocolError):
            pi.new_factory().with_starter(RecordingStarter()).new_session(request)

        self.assertFalse(os.path.exists(os.path.join(host_dir, "models.json")))

    def test_egress_proxy_reaches_the_session_env(self):
        starter = RecordingStarter()
        proxy = "http://harness_egress_proxy_run1:3128"

        class Runtime:
            network = ""
            egress_proxy = proxy

        class Target:
            addresses: list[str] = []
            runtime = Runtime()

        request = make_request(
            target=Target(),
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            env = starter.specs[0].env
            for key in ("HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"):
                self.assertEqual(env[key], proxy)
            self.assertTrue(env["NO_PROXY"])
        finally:
            starter.process.exit()
            session.close()

    def test_without_egress_leaves_proxy_env_alone(self):
        starter = RecordingStarter()
        request = make_request(
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            env = starter.specs[0].env
            for key in ("HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"):
                self.assertNotIn(key, env)
        finally:
            starter.process.exit()
            session.close()

    def test_register_wires_the_runtime_kind(self):
        from red_harness import config

        pi.register(config.register_agent_runtime)
        factory = config.build_runtime({"type": "pi", "image": "custom"}, None)
        self.assertIsInstance(factory, pi.Factory)
        self.assertEqual(factory.config.image, "custom")

    def test_a_kernel_spec_overrides_from_runtime_config(self):
        """``AgentSpec.runtime`` is the factory, not the settings.

        Regression: the factory read ``agent.runtime`` unconditionally, so a
        spec passed through whole handed it a factory object, the override was
        dropped, and the session ran with the base config instead of the
        per-session model.
        """
        starter = RecordingStarter()

        class Spec:
            id = "executor"
            image = "image"
            runtime = pi.Factory(config=pi.Config(model="factory-not-config"))
            runtime_config = {"model": "spec-model", "thinking": "high"}

        request = make_request(
            agent=Spec(),
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            command = starter.specs[0].command
            self.assertIn("spec-model", command)
            self.assertNotIn("factory-not-config", command)
        finally:
            starter.process.exit()
            session.close()

    def test_a_raw_descriptor_runtime_still_overrides(self):
        starter = RecordingStarter()
        request = make_request(
            agent=AgentDescriptor(id="executor", runtime={"model": "descriptor-model"}),
            workspace_dir=self.root,
            task_dir=self.root,
            skills_dir=self.root,
        )
        session = pi.new_factory().with_starter(starter).new_session(request)
        try:
            self.assertIn("descriptor-model", starter.specs[0].command)
        finally:
            starter.process.exit()
            session.close()


class WriteCommandTests(unittest.TestCase):
    def test_command_write_deadline_covers_a_full_stdin_pipe(self):
        proc = PipeStdinProcess()
        session = pi.Session(proc, close_timeout=0.05)
        fd = proc._stdin.fileno()
        was_blocking = os.get_blocking(fd)
        os.set_blocking(fd, False)
        try:
            while True:
                try:
                    os.write(fd, b"x" * 4096)
                except BlockingIOError:
                    break
        finally:
            os.set_blocking(fd, was_blocking)
        try:
            started = time.monotonic()
            with self.assertRaises(pi.RPCTimeoutError):
                session._write_command(b"command\n", time.monotonic() + 0.05)
            self.assertLess(time.monotonic() - started, 0.5)
        finally:
            proc.exit()
            session.close()
            proc.close()

    def test_each_command_reaches_the_process_immediately(self):
        """A block-buffered stdin must flush on every command.

        Regression: ``_write_command`` wrote without flushing, so a short
        command sat in Python's 8 KiB buffer and the agent process waited for
        input that was never delivered — every Run hung on its first Reason
        turn. Only a real pipe proves the bytes left the buffer.
        """
        proc = PipeStdinProcess()
        session = pi.Session(proc)
        try:
            session._write_command(b'{"id":"h-1","type":"new_session"}\n')
            self.assertEqual(proc.read_stdin(), b'{"id":"h-1","type":"new_session"}\n')
        finally:
            proc.exit()  # close() waits for the process to be gone
            session.close()
            proc.close()

    def test_a_short_write_is_reported_as_a_closed_session(self):
        """A partial write leaves the frame truncated, so it must fail closed."""

        class ShortStdin(_RecordingStdin):
            def write(self, data: bytes) -> int:
                super().write(data)
                return len(data) - 1

            def flush(self) -> None:
                pass

        proc = FakeProcess()
        proc._stdin = ShortStdin()
        session = pi.Session(proc)
        try:
            with self.assertRaises(pi.RPCClosedError):
                session._write_command(b"{}\n")
        finally:
            proc.exit()
            session.close()

    def test_a_broken_pipe_closes_the_session(self):
        class BrokenStdin(_RecordingStdin):
            def write(self, data: bytes) -> int:
                raise BrokenPipeError("closed")

        proc = FakeProcess()
        proc._stdin = BrokenStdin()
        session = pi.Session(proc)
        try:
            with self.assertRaises(pi.RPCClosedError):
                session._write_command(b"{}\n")
            self.assertTrue(proc._stdin.closed)
        finally:
            proc.exit()
            session.close()


if __name__ == "__main__":
    unittest.main()
