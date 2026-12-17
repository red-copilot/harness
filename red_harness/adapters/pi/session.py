"""The ``Factory`` and ``Session`` the kernel consumes as an AgentSession.

Reader/writer coordination uses ``threading`` locks and events; EOF is a ``None``
sentinel. ``write`` blocks on the caller's thread, and an already-exited process
surfaces as :class:`RPCClosedError`."""

from __future__ import annotations

import json
import os
import queue
import select
import stat
import threading
import time
from typing import Any, Callable, Optional

from ...core import Mount, ResourceSpec, Usage
from ...core.agent import (
    AgentEvent,
    AgentEventKind,
    ExitStatus,
    Process,
    ProcessSpec,
)
from .config import (
    DEFAULT_IMAGE,
    MAX_RPC_FRAME_BYTES,
    Config,
    Starter,
    _identifier,
    build_command,
    discover_skills,
    merge_config,
    reverse_shell_env,
)
from .errors import (
    RPCClosedError,
    RPCCommandError,
    RPCError,
    RPCFrameTooLargeError,
    RPCProtocolError,
    RPCTimeoutError,
)
from .rpc import (
    LogEvent,
    ResponseRecord,
    _decode_line,
    add_usage,
    normalize_event,
    read_bounded_line,
)

__all__ = [
    "Factory",
    "Session",
    "new_factory",
    "register",
]

DEFAULT_RPC_TIMEOUT = 30.0


class Factory:
    """Create Pi RPC sessions from runtime-neutral requests (Go ``Factory``)."""

    def __init__(self, config: Optional[Config] = None, starter: Optional[Starter] = None) -> None:
        self.config = config or Config()
        self.starter = starter

    def with_starter(self, starter: Starter) -> "Factory":
        return Factory(self.config, starter)

    def new_session(self, request: Any) -> "Session":
        if self.starter is None:
            raise RPCProtocolError("pi session requires a process starter")
        config = self.config
        override = _config_from_runtime(_runtime_override_config(getattr(request, "agent", None)))
        if override is not None:
            config = merge_config(config, override)

        workspace_dir = getattr(request, "workspace_dir", "") or ""
        if config.models_json:
            _write_models_json(
                config.models_json, workspace_dir, getattr(request, "redactor", None)
            )

        skills = discover_skills(getattr(request, "skills_dir", "") or "")
        agent = request.agent
        role = getattr(request, "role", "")
        command = build_command(agent, role, config, *skills)
        image = getattr(agent, "image", "") or config.image or DEFAULT_IMAGE

        target = getattr(request, "target", None)
        target_runtime = getattr(target, "runtime", None)
        network = getattr(agent, "network", "") or "bridge"
        if target_runtime is not None and getattr(target_runtime, "network", ""):
            network = target_runtime.network

        caps = list(getattr(agent, "cap_add", []) or [])
        if not caps and role == "executor":
            caps = ["NET_RAW"]

        env: dict[str, str] = dict(getattr(request, "env", None) or {})
        env["PI_CODING_AGENT_DIR"] = "/workspace/.pi"
        env["HOME"] = "/workspace"
        if target_runtime is not None and getattr(target_runtime, "egress_proxy", ""):
            proxy = target_runtime.egress_proxy
            env["HTTP_PROXY"] = env["HTTPS_PROXY"] = proxy
            env["http_proxy"] = env["https_proxy"] = proxy
            env["NO_PROXY"] = env["no_proxy"] = "localhost,127.0.0.1,::1"

        shell_env, publish = reverse_shell_env(
            config.reverse_shell,
            list(getattr(target, "addresses", []) or []),
            getattr(request, "session_id", "") or "",
        )
        env.update(shell_env)

        mounts = [
            Mount(getattr(request, "task_dir", "") or "", "/task", True),
            Mount(getattr(request, "skills_dir", "") or "", "/skills", True),
            Mount(workspace_dir, "/workspace", False),
        ]
        mounts.extend(getattr(agent, "mounts", []) or [])

        resources = getattr(agent, "resources", None) or ResourceSpec()
        pids_limit = getattr(resources, "pids_limit", 0) or 256
        memory = getattr(resources, "memory", "") or "2g"
        cpus = getattr(resources, "cpus", "") or "2"

        session_id = getattr(request, "session_id", "") or ""
        run_id = getattr(request, "run_id", "") or ""
        spec = ProcessSpec(
            image=image,
            command=command,
            env=env,
            mounts=mounts,
            network=network,
            cap_add=caps,
            name="harness_pi_" + _identifier(f"{run_id}_{session_id}", "session"),
            labels={"harness.run_id": run_id, "harness.session_id": session_id},
            working_dir="/workspace",
            user=f"{_uid()}:{_gid()}",
            read_only_root=True,
            pids_limit=pids_limit,
            memory=memory,
            cpus=cpus,
            publish=publish,
        )
        try:
            proc = self.starter.start(spec)
        except RPCError:
            raise
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise RPCProtocolError(f"start pi process: {err}") from err
        return Session(proc)


def _uid() -> int:
    getuid = getattr(os, "getuid", None)
    return getuid() if callable(getuid) else 0


def _gid() -> int:
    getgid = getattr(os, "getgid", None)
    return getgid() if callable(getgid) else 0


def _runtime_override_config(agent: Any) -> Any:
    """The per-session runtime config, whichever attribute carries it.

    ``AgentDescriptor.runtime`` is the raw runtime config (dict or JSON
    string). The kernel's ``AgentSpec`` instead holds the config as
    ``runtime_config`` while ``runtime`` carries the adapter factory object,
    which is never a config. Passing a spec through unchanged therefore must
    not misread the factory as configuration.
    """
    if agent is None:
        return None
    config = getattr(agent, "runtime_config", None)
    if config is not None:
        return config
    runtime = getattr(agent, "runtime", None)
    if isinstance(runtime, (str, bytes, bytearray, dict)):
        return runtime
    return None


def _config_from_runtime(runtime: Any) -> Optional[Config]:
    if runtime is None:
        return None
    if isinstance(runtime, (bytes, bytearray)):
        runtime = bytes(runtime).decode("utf-8", "replace")
    if isinstance(runtime, str):
        text = runtime.strip()
        if not text:
            return None
        try:
            runtime = json.loads(text)
        except ValueError as err:
            raise RPCProtocolError(f"invalid pi runtime config: {err}") from err
    if not isinstance(runtime, dict):
        raise RPCProtocolError("invalid pi runtime config")
    if not runtime:
        return None
    return Config.from_dict(runtime)


def _write_models_json(models_json: str, workspace_dir: str, redactor: Any) -> None:
    try:
        json.loads(models_json)
    except ValueError as err:
        raise RPCProtocolError("pi models_json is not valid JSON") from err
    pi_dir = os.path.join(workspace_dir, ".pi")
    try:
        os.makedirs(pi_dir, mode=0o700, exist_ok=True)
    except OSError as err:
        raise RPCProtocolError(f"create pi config directory: {err}") from err
    # The workspace is agent-writable, so `.pi` can be a symlink pointing at a
    # host directory. Writing through it would let the agent choose the host
    # file we overwrite.
    if os.path.islink(pi_dir) or not _is_plain_directory(pi_dir):
        raise RPCProtocolError("pi config directory is not a real directory")
    payload = models_json
    if redactor is not None:
        redacted = redactor.redact_json(models_json)
        payload = redacted.decode("utf-8") if isinstance(redacted, (bytes, bytearray)) else str(redacted)
    try:
        json.loads(payload)
    except ValueError as err:
        raise RPCProtocolError("pi models_json became invalid after redaction") from err
    path = os.path.join(pi_dir, "models.json")
    if os.path.islink(path):
        raise RPCProtocolError("pi models.json must not be a symlink")
    try:
        # O_NOFOLLOW makes the symlink check atomic with the open, so a link
        # swapped in after the check cannot redirect the write either.
        descriptor = os.open(
            path,
            os.O_WRONLY | os.O_CREAT | os.O_TRUNC | getattr(os, "O_NOFOLLOW", 0),
            0o600,
        )
        with os.fdopen(descriptor, "w", encoding="utf-8") as handle:
            handle.write(payload)
        os.chmod(path, 0o600)
    except OSError as err:
        raise RPCProtocolError(f"write pi models.json: {err}") from err


def _is_plain_directory(path: str) -> bool:
    try:
        return stat.S_ISDIR(os.lstat(path).st_mode)
    except OSError:
        return False


def new_factory(config: Optional[Config] = None) -> Factory:
    return Factory(config or Config())


# --- session ------------------------------------------------------------------


class Session:
    """One Pi RPC process implementing ``engine.ports.AgentSession``.

    ``events()`` and ``logs()`` return ``queue.Queue`` objects; a ``None``
    sentinel is enqueued when the process exits or the session closes so
    consumers observe EOF.
    """

    def __init__(
        self,
        proc: Process,
        *,
        max_frame_bytes: int = MAX_RPC_FRAME_BYTES,
        close_timeout: float = 2.0,
        read_join_timeout: float = 2.0,
    ) -> None:
        self.proc = proc
        self.max_frame_bytes = max_frame_bytes
        self.close_timeout = close_timeout
        self.read_join_timeout = read_join_timeout

        self._stdin = proc.stdin()
        self._stdout = proc.stdout()
        self._stderr = proc.stderr()

        self._events: queue.Queue[Any] = queue.Queue(maxsize=256)
        self._logs: queue.Queue[Any] = queue.Queue(maxsize=256)

        self._pending_lock = threading.Lock()
        self._pending: dict[str, queue.Queue[ResponseRecord]] = {}
        self._next_id = 0
        self._id_lock = threading.Lock()

        self._write_lock = threading.Lock()
        self._stdin_lock = threading.Lock()
        self._stdin_closed = False

        self._streams_lock = threading.Lock()
        self._streams_closed = threading.Event()
        self._streams_finished = False

        self._usage_lock = threading.Lock()
        self._usage = Usage()

        self._exited = threading.Event()
        self._closing = threading.Event()
        self._closed = threading.Event()

        self._close_lock = threading.Lock()
        self._close_started = False

        self._abort_lock = threading.Lock()
        self._aborted = False

        self._error_lock = threading.Lock()
        self.protocol_error: Optional[RPCError] = None

        self._readers = [
            threading.Thread(target=self._read_stdout, name="pi-stdout", daemon=True),
            threading.Thread(target=self._read_stderr, name="pi-stderr", daemon=True),
        ]
        for thread in self._readers:
            thread.start()
        self._waiter = threading.Thread(target=self._wait_process, name="pi-wait", daemon=True)
        self._waiter.start()

    # -- AgentSession surface --------------------------------------------------

    def events(self) -> queue.Queue[Any]:
        return self._events

    def logs(self) -> queue.Queue[Any]:
        return self._logs

    def usage(self) -> Usage:
        with self._usage_lock:
            return Usage(
                input_tokens=self._usage.input_tokens,
                output_tokens=self._usage.output_tokens,
                total_tokens=self._usage.total_tokens,
                model_calls=self._usage.model_calls,
                tool_calls=self._usage.tool_calls,
                cost_usd=self._usage.cost_usd,
            )

    def prompt(self, prompt: str, timeout: Optional[float] = DEFAULT_RPC_TIMEOUT) -> None:
        # A new turn must be abortable. The flag stays set for the turn that
        # was just aborted so a duplicate abort is one command, not forever.
        with self._abort_lock:
            self._aborted = False
        self._send_and_wait({"type": "prompt", "message": prompt}, timeout)

    def reset(self, timeout: Optional[float] = DEFAULT_RPC_TIMEOUT) -> None:
        with self._abort_lock:
            self._aborted = False
        self._send_and_wait({"type": "new_session"}, timeout)

    def abort(self, timeout: Optional[float] = None) -> None:
        """Abort the current turn. Concurrent-safe and idempotent."""
        with self._abort_lock:
            if self._aborted:
                return
            self._aborted = True
        self._send_and_wait({"type": "abort"}, timeout)

    def close(self) -> None:
        """Close stdin, then wait/kill, drain readers and enqueue EOF. Idempotent."""
        with self._close_lock:
            if self._close_started:
                return
            self._close_started = True
        self._closing.set()
        errors: list[BaseException] = []
        self._close_stdin()
        exited = self._exited.wait(self.close_timeout)
        if not exited:
            try:
                self.proc.kill()
            except Exception as err:  # noqa: BLE001 - adapter boundary
                errors.append(err)
            exited = self._exited.wait(self.close_timeout)
            if not exited:
                errors.append(RPCClosedError("pi process did not exit after kill"))
        for thread in self._readers:
            thread.join(self.read_join_timeout)
        self._finish_streams()
        self._closed.set()
        if errors:
            err = RPCClosedError(f"close pi session: {errors[0]}")
            raise err from errors[0]

    # -- command transport -----------------------------------------------------

    def _send_and_wait(
        self, command: dict[str, Any], timeout: Optional[float] = None
    ) -> ResponseRecord:
        if self._closed.is_set() or self._closing.is_set():
            raise RPCClosedError("pi session is closed")
        with self._id_lock:
            self._next_id += 1
            ident = f"harness-{self._next_id}"
        payload = dict(command)
        payload["id"] = ident
        response: queue.Queue[ResponseRecord] = queue.Queue(maxsize=1)
        with self._pending_lock:
            self._pending[ident] = response
        if timeout is None:
            timeout = DEFAULT_RPC_TIMEOUT
        deadline = time.monotonic() + max(timeout, 0.0)
        try:
            try:
                data = json.dumps(
                    payload, separators=(",", ":"), ensure_ascii=False
                ).encode("utf-8")
            except (TypeError, ValueError) as err:
                raise RPCProtocolError(f"encode rpc command: {err}") from err
            self._write_command(data + b"\n", deadline)
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise RPCTimeoutError(
                        f"pi command {payload['type']!r} timed out"
                    )
                try:
                    record = response.get(timeout=min(0.05, remaining))
                    break
                except queue.Empty:
                    if self._exited.is_set():
                        raise RPCClosedError("pi exited before responding") from None
                    if self._closed.is_set():
                        raise RPCClosedError("pi session is closed") from None
            if not record.success:
                raise RPCCommandError(record.error or "pi command failed")
            return record
        finally:
            with self._pending_lock:
                self._pending.pop(ident, None)

    def _write_command(self, data: bytes, deadline: Optional[float] = None) -> None:
        if deadline is None:
            deadline = time.monotonic() + DEFAULT_RPC_TIMEOUT
        with self._write_lock:
            if self._closed.is_set() or self._closing.is_set():
                raise RPCClosedError("pi session is closed")
            if self._exited.is_set():
                raise RPCClosedError("pi exited before writing command")
            if self._stdin_closed:
                raise RPCClosedError("pi stdin is closed")
            # A buffered stream may hold earlier bytes from a caller. Flush
            # before touching the descriptor directly so the frame order stays
            # atomic with respect to other writers.
            flush = getattr(self._stdin, "flush", None)
            if callable(flush):
                flush()
            fileno = getattr(self._stdin, "fileno", None)
            if callable(fileno):
                try:
                    fd = fileno()
                except (OSError, ValueError):
                    fd = None
                if fd is not None:
                    self._write_fd(fd, data, deadline)
                    return
            try:
                written = self._stdin.write(data)
                flush = getattr(self._stdin, "flush", None)
                if callable(flush):
                    flush()
            except (OSError, ValueError) as err:
                self._close_stdin()
                raise RPCClosedError(f"write rpc command: {err}") from err
            if written is not None and written != len(data):
                self._close_stdin()
                raise RPCClosedError("write rpc command: short write")

    def _write_fd(self, fd: int, data: bytes, deadline: float) -> None:
        try:
            was_blocking = os.get_blocking(fd)
            os.set_blocking(fd, False)
        except (AttributeError, OSError) as err:
            raise RPCClosedError(f"configure rpc command pipe: {err}") from err
        offset = 0
        try:
            while offset < len(data):
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise RPCTimeoutError("pi command write timed out")
                try:
                    _readable, writable, _exceptional = select.select([], [fd], [], remaining)
                except (OSError, ValueError) as err:
                    raise RPCClosedError(f"wait for rpc command pipe: {err}") from err
                if not writable:
                    raise RPCTimeoutError("pi command write timed out")
                try:
                    written = os.write(fd, data[offset:])
                except BlockingIOError:
                    continue
                except OSError as err:
                    self._close_stdin()
                    raise RPCClosedError(f"write rpc command: {err}") from err
                if written <= 0:
                    raise RPCClosedError("write rpc command: short write")
                offset += written
        finally:
            try:
                os.set_blocking(fd, was_blocking)
            except OSError:
                pass

    def _close_stdin(self) -> None:
        with self._stdin_lock:
            if self._stdin_closed:
                return
            self._stdin_closed = True
            try:
                self._stdin.close()
            except Exception:  # noqa: BLE001 - best-effort close
                pass

    # -- readers ---------------------------------------------------------------

    def _read_stdout(self) -> None:
        while True:
            try:
                line, eof = read_bounded_line(self._stdout, self.max_frame_bytes)
            except RPCFrameTooLargeError as err:
                self._record_error(err)
                self._emit_event(
                    AgentEvent(
                        type="rpc.too_large",
                        kind=AgentEventKind.ERROR,
                        text=str(err),
                        data={"limit": self.max_frame_bytes},
                    )
                )
                return
            except (OSError, ValueError):
                return
            if line:
                if not line.endswith(b"\n"):
                    err = RPCProtocolError("strict LF framing required")
                    self._record_error(err)
                    self._emit_event(
                        AgentEvent(
                            type="rpc.malformed",
                            kind=AgentEventKind.ERROR,
                            text="strict LF framing required",
                            data={
                                "error": "strict LF framing required",
                                "line": _decode_line(line),
                            },
                        )
                    )
                    return
                self._handle_stdout_line(line)
            if eof:
                return

    def _handle_stdout_line(self, line: bytes) -> None:
        line = line[:-1] if line.endswith(b"\n") else line
        line = line[:-1] if line.endswith(b"\r") else line
        if not line:
            return
        text = _decode_line(line)
        try:
            record = json.loads(text)
        except (ValueError, TypeError) as err:
            self._record_error(RPCProtocolError(f"malformed rpc record: {err}"))
            self._emit_event(
                AgentEvent(
                    type="rpc.malformed",
                    kind=AgentEventKind.ERROR,
                    text=f"malformed rpc record: {err}",
                    data={"error": str(err), "line": text},
                )
            )
            return
        if not isinstance(record, dict):
            self._record_error(
                RPCProtocolError("malformed rpc record: not a JSON object")
            )
            self._emit_event(
                AgentEvent(
                    type="rpc.malformed",
                    kind=AgentEventKind.ERROR,
                    text="malformed rpc record: not a JSON object",
                    data={"error": "record is not a JSON object", "line": text},
                )
            )
            return
        record_type = record.get("type")
        record_type = record_type if isinstance(record_type, str) else ""
        if record_type == "response":
            ident = record.get("id")
            if isinstance(ident, str) and ident:
                with self._pending_lock:
                    pending = self._pending.get(ident)
                if pending is not None:
                    data = record.get("data")
                    error = record.get("error")
                    pending.put(
                        ResponseRecord(
                            id=ident,
                            type=record_type,
                            command=str(record.get("command") or ""),
                            success=bool(record.get("success")),
                            error=error if isinstance(error, str) else "",
                            data=data,
                        )
                    )
                    return
        self._account(record_type, record)
        self._emit_event(normalize_event(record_type, line))

    def _read_stderr(self) -> None:
        while True:
            try:
                frame, eof = read_bounded_line(self._stderr, self.max_frame_bytes)
            except RPCFrameTooLargeError as err:
                self._record_error(err)
                self._emit_log(
                    LogEvent(
                        stream="stderr",
                        text=f"[stderr record exceeds {self.max_frame_bytes} bytes]\n",
                    )
                )
                return
            except (OSError, ValueError):
                return
            if frame:
                self._emit_log(LogEvent(stream="stderr", text=_decode_line(frame)))
            if eof:
                return

    def _wait_process(self) -> None:
        status = ExitStatus()
        error: Optional[BaseException] = None
        try:
            result = self.proc.wait(None)
            if isinstance(result, ExitStatus):
                status = result
        except Exception as err:  # noqa: BLE001 - adapter boundary
            error = err
        if not self._closing.is_set():
            message = "pi process exited before settlement"
            if error is not None:
                message += ": " + str(error)
            elif status.code != 0:
                message += f" with exit code {status.code}"
            self._emit_event(
                AgentEvent(
                    type="rpc.exit",
                    kind=AgentEventKind.ERROR,
                    text=message,
                    data={
                        "exit_code": status.code,
                        "error": str(error) if error is not None else "",
                    },
                )
            )
        self._exited.set()
        for thread in self._readers:
            if thread is not threading.current_thread():
                thread.join(self.read_join_timeout)
        self._finish_streams()

    # -- usage / accounting ----------------------------------------------------

    def _account(self, record_type: str, record: dict[str, Any]) -> None:
        with self._usage_lock:
            if record_type == "message_start":
                message = record.get("message")
                if isinstance(message, dict) and message.get("role") == "assistant":
                    self._usage.model_calls += 1
            elif record_type == "message_end":
                message = record.get("message")
                if isinstance(message, dict) and message.get("role") == "assistant":
                    if message.get("usage") is not None:
                        add_usage(self._usage, message["usage"])
            elif record_type == "tool_execution_start":
                self._usage.tool_calls += 1
            if record.get("usage") is not None:
                add_usage(self._usage, record["usage"])

    # -- stream helpers --------------------------------------------------------

    def _record_error(self, error: RPCError) -> None:
        with self._error_lock:
            if self.protocol_error is None:
                self.protocol_error = error

    def _emit_event(self, event: AgentEvent) -> None:
        if self._streams_closed.is_set():
            return
        self._put(self._events, event)

    def _emit_log(self, event: LogEvent) -> None:
        if self._streams_closed.is_set():
            return
        self._put(self._logs, event)

    def _put(self, target: queue.Queue[Any], item: Any) -> None:
        if self._streams_closed.is_set():
            return
        try:
            target.put_nowait(item)
        except queue.Full:
            error = RPCProtocolError("pi event stream queue overflow")
            self._record_error(error)
            self._streams_closed.set()
            self._fail_pending(str(error))

    def _fail_pending(self, message: str) -> None:
        with self._pending_lock:
            pending = list(self._pending.values())
        for response in pending:
            try:
                response.put_nowait(
                    ResponseRecord(
                        id="",
                        type="response",
                        success=False,
                        error=message,
                    )
                )
            except queue.Full:
                pass

    def _finish_streams(self) -> None:
        with self._streams_lock:
            if self._streams_finished:
                return
            self._streams_finished = True
            self._streams_closed.set()
        self._put_sentinel(self._events)
        self._put_sentinel(self._logs)

    @staticmethod
    def _put_sentinel(target: queue.Queue[Any]) -> None:
        # Reserve an EOF slot even when the consumer stopped before draining.
        try:
            target.put_nowait(None)
        except queue.Full:
            try:
                target.get_nowait()
            except queue.Empty:
                pass
            try:
                target.put_nowait(None)
            except queue.Full:
                pass

def _runtime_factory(raw: Any, starter: Any) -> Factory:
    config = Config.from_dict(raw)
    return Factory(config, starter)


def register(register_runtime: Callable[[str, object], None]) -> None:
    """Register the ``"pi"`` runtime with the given registry.

    The composition root passes ``config.register_agent_runtime``; importing
    this module has no global side effects.
    """
    register_runtime("pi", _runtime_factory)
