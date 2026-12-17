"""One bounded agent turn.

Port of ``engine/turn.go``. The Go implementation selects over a context, a
tool timeout and an event channel; the Python session exposes a
``queue.Queue``-like ``events()`` instead, and a :class:`CancelToken` replaces
``context.Context`` cancellation.
"""

from __future__ import annotations

import inspect
import json
import queue
import time
from typing import Callable, Optional

from ..core.agent import AgentEventKind, TurnLimits, TurnResult
from .ports import AgentSession
from .util import DEFAULT_TOOL_CALL_TIMEOUT, abort_session_quietly

REPORT_FILE_NAME = "report.json"

# Event sink: (native_type, data) -> None. The kernel wraps this in a canonical
# audit Event; keeping the turn free of the record vocabulary matches the Go
# split between protocol and persistence.
EventSink = Callable[[str, Optional[bytes]], None]


class AgentUnavailable(Exception):
    """A session cannot receive another turn."""


class TurnCancelled(AgentUnavailable):
    """The caller cancelled the turn before settlement."""


class SessionClosed(AgentUnavailable):
    """The adapter event stream closed before settlement."""


class ToolTimeout(AgentUnavailable):
    """One tool ran past its bound; evidence may still be on disk."""


class ToolCallLimit(AgentUnavailable):
    """The turn exceeded its tool-call budget."""


class Achieved(Exception):
    """The turn stopped early because the stop condition fired (not a failure)."""


class MissingReport(Exception):
    """The turn ended without the protocol report file (recoverable)."""


class CancelToken:
    """Minimal cancellation + deadline token used instead of ``context.Context``."""

    def __init__(self) -> None:
        self._cancelled = False
        self._deadline: Optional[float] = None

    def cancel(self) -> None:
        self._cancelled = True

    def set_deadline(self, seconds: float) -> None:
        self._deadline = time.monotonic() + seconds

    def cancelled(self) -> bool:
        return self._cancelled

    def expired(self) -> bool:
        return self._deadline is not None and time.monotonic() >= self._deadline

    def remaining(self) -> Optional[float]:
        if self._deadline is None:
            return None
        return max(0.0, self._deadline - time.monotonic())


def run_agent_turn(
    session: AgentSession,
    prompt: str,
    limits: TurnLimits,
    sink: EventSink | None,
    clock,
    *,
    cancel: CancelToken | None = None,
    abort_on_failure: bool = True,
) -> TurnResult:
    """Send one prompt and consume events until the adapter reports settlement.

    Mirrors Go's ``RunAgentTurn``: tool-start events consume the tool budget
    unless they write the protocol report, a tool timeout aborts the turn, and
    only ``settled`` completes it (``agent_end`` is not completion).
    """
    if session is None:
        raise ValueError("agent session is required")
    if clock is None:
        raise ValueError("agent turn clock is required")
    cancel = cancel or CancelToken()
    tool_timeout = limits.tool_timeout or DEFAULT_TOOL_CALL_TIMEOUT

    def abort_if_needed() -> None:
        if abort_on_failure:
            abort_session_quietly(session)

    if cancel.cancelled():
        abort_if_needed()
        raise TurnCancelled("turn cancelled")
    prompt_timeout = cancel.remaining()
    if prompt_timeout is None:
        prompt_timeout = tool_timeout
    prompt_method = session.prompt
    try:
        supports_timeout = "timeout" in inspect.signature(prompt_method).parameters
    except (TypeError, ValueError):
        supports_timeout = False
    if supports_timeout:
        prompt_method(prompt, timeout=prompt_timeout)
    else:
        prompt_method(prompt)
    result = TurnResult()
    tool_calls = 0
    active_tools = 0
    skipped_tools = 0
    deadline: float | None = None

    events = session.events()
    while True:
        if cancel.cancelled():
            abort_if_needed()
            raise TurnCancelled("turn cancelled")
        if cancel.expired():
            abort_if_needed()
            raise ToolTimeout(f"tool timeout after {tool_timeout}s")
        wait = 0.1
        if deadline is not None:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                abort_if_needed()
                raise ToolTimeout(f"tool timeout after {tool_timeout}s")
            wait = min(wait, remaining)
        try:
            event = events.get(timeout=wait)
        except queue.Empty:
            continue
        if event is None:
            raise SessionClosed(
                "agent event stream closed before settlement"
            )
        data_len = _data_len(event.data)
        if limits.max_assistant_bytes > 0 and data_len > limits.max_assistant_bytes:
            abort_if_needed()
            raise AgentUnavailable(
                f"agent event limit exceeded: {data_len} > {limits.max_assistant_bytes}"
            )
        if sink is not None:
            sink(event.type, event.data)
        if event.kind == AgentEventKind.TOOL_START:
            if not event.writes_file or not is_report_path(event.tool_path):
                if limits.report_only:
                    # The conclude turn exists to write down work already done.
                    # A stray tool is not a verdict: the model may still write
                    # the report after it, and the conclude deadline is the
                    # bound. Do not count the tool, so its end cannot retire a
                    # report write's timeout, and do not abort the turn.
                    skipped_tools += 1
                    continue
                tool_calls += 1
                if limits.max_tool_calls > 0 and tool_calls > limits.max_tool_calls:
                    abort_if_needed()
                    raise ToolCallLimit(
                        f"tool call limit exceeded: {tool_calls} > {limits.max_tool_calls}"
                    )
            active_tools += 1
            if tool_timeout > 0 and active_tools == 1:
                deadline = time.monotonic() + tool_timeout
        elif event.kind == AgentEventKind.TOOL_END:
            # A skipped tool's end must not retire a report write's deadline.
            # The stream does not say which tool ended, so a skipped start is
            # consumed first: the deadline stays armed rather than clearing early.
            if skipped_tools > 0:
                skipped_tools -= 1
            elif active_tools > 0:
                active_tools -= 1
            if active_tools == 0:
                deadline = None
            if limits.stop_when is not None and limits.stop_when():
                result.usage = session.usage()
                raise Achieved()
        elif event.kind == AgentEventKind.MESSAGE:
            if (
                limits.max_assistant_bytes > 0
                and len(event.text) > limits.max_assistant_bytes
            ):
                abort_if_needed()
                raise AgentUnavailable(
                    f"assistant output limit exceeded: {len(event.text)} > {limits.max_assistant_bytes}"
                )
            if event.text:
                result.assistant_text = event.text
        elif event.kind == AgentEventKind.SETTLED:
            result.usage = session.usage()
            return result
        elif event.kind == AgentEventKind.ERROR:
            abort_if_needed()
            message = event.text or "agent reported an unrecoverable runtime error"
            raise AgentUnavailable(message)


def _data_len(data: object) -> int:
    """Byte length of a raw audit payload (Go ``json.RawMessage``)."""
    if data is None:
        return 0
    if isinstance(data, (bytes, bytearray)):
        return len(data)
    if isinstance(data, str):
        return len(data.encode("utf-8"))
    try:
        return len(json.dumps(data).encode("utf-8"))
    except (TypeError, ValueError):
        return 0


def is_report_path(path: str) -> bool:
    """Whether a write targets the one file the executor protocol requires."""
    import os

    cleaned = os.path.normpath(path)
    return cleaned in (REPORT_FILE_NAME, os.path.join(os.sep, "workspace", REPORT_FILE_NAME))
