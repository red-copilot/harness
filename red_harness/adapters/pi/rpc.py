"""Strict-LF JSONL transport: event normalization and bounded framing.

A final line without a newline, a partial line, invalid JSON, binary garbage or
a frame over the byte bound is a protocol failure event recorded as a typed
error on the session; it is never silently skipped. ``agent_settled`` is
completion; ``agent_end`` is not."""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any

from ...core import Usage
from ...core.agent import AgentEvent, AgentEventKind
from .errors import RPCFrameTooLargeError

__all__ = [
    "LogEvent",
    "ResponseRecord",
    "add_usage",
    "normalize_event",
    "parse_tool_start",
    "parse_turn_message",
    "read_bounded_line",
]

@dataclass
class LogEvent:
    """One line of process stderr (Go ``core.LogEvent``)."""

    stream: str
    text: str


@dataclass
class ResponseRecord:
    """One Pi RPC response (Go ``responseRecord``)."""

    id: str = ""
    type: str = ""
    command: str = ""
    success: bool = False
    error: str = ""
    data: Any = None


def _decode_line(line: bytes | str) -> str:
    if isinstance(line, str):
        return line
    return bytes(line).decode("utf-8", "replace")


def normalize_event(record_type: str, line: bytes | str) -> AgentEvent:
    """Translate one Pi record into the runtime-neutral signal (Go ``normalizeEvent``).

    The native type and payload are kept verbatim for the audit trail.
    """
    raw = line if isinstance(line, (bytes, bytearray)) else str(line).encode("utf-8")
    event = AgentEvent(type=record_type, data=bytes(raw))
    if record_type in ("turn_end", "message_end"):
        event.kind = AgentEventKind.MESSAGE
        event.text, event.tools = parse_turn_message(raw)
    elif record_type == "tool_execution_start":
        event.kind = AgentEventKind.TOOL_START
        event.tool, event.tool_path, event.writes_file = parse_tool_start(raw)
    elif record_type == "tool_execution_end":
        event.kind = AgentEventKind.TOOL_END
    elif record_type == "agent_settled":
        event.kind = AgentEventKind.SETTLED
    elif record_type == "agent_end":
        event.kind = AgentEventKind.END
    return event


def parse_turn_message(line: bytes | str) -> tuple[str, list[str]]:
    try:
        payload = json.loads(_decode_line(line))
    except (ValueError, TypeError):
        return "", []
    if not isinstance(payload, dict):
        return "", []
    message = payload.get("message")
    content = message.get("content") if isinstance(message, dict) else None
    text_parts: list[str] = []
    tools: list[str] = []
    if isinstance(content, list):
        for part in content:
            if not isinstance(part, dict):
                continue
            kind = part.get("type")
            if kind == "text":
                value = part.get("text")
                if isinstance(value, str) and value.strip():
                    text_parts.append(value)
            elif kind == "toolCall":
                name = part.get("name")
                if isinstance(name, str) and name:
                    tools.append(name)
    if not tools:
        results = payload.get("toolResults")
        if isinstance(results, list):
            for tool in results:
                if isinstance(tool, dict):
                    name = tool.get("toolName")
                    if isinstance(name, str) and name:
                        tools.append(name)
    return "\n".join(text_parts), tools


def parse_tool_start(line: bytes | str) -> tuple[str, str, bool]:
    """Extract tool name, target path and the Pi write-tool flag."""
    try:
        payload = json.loads(_decode_line(line))
    except (ValueError, TypeError):
        return "", "", False
    if not isinstance(payload, dict):
        return "", "", False
    name = payload.get("toolName")
    name = name if isinstance(name, str) else ""
    args = payload.get("args")
    path = ""
    if isinstance(args, dict) and isinstance(args.get("path"), str):
        path = args["path"]
    return name, path, name == "write"


def _as_int(value: Any) -> int:
    if isinstance(value, bool):
        return 0
    if isinstance(value, int):
        return value
    if isinstance(value, float):
        return int(value)
    return 0


def _as_float(value: Any) -> float:
    if isinstance(value, bool):
        return 0.0
    if isinstance(value, (int, float)):
        return float(value)
    return 0.0


def add_usage(usage: Usage, raw: Any) -> None:
    """Accumulate one Pi usage object into ``usage`` in place (Go ``addUsage``)."""
    if isinstance(raw, (str, bytes, bytearray)):
        try:
            raw = json.loads(_decode_line(raw))
        except (ValueError, TypeError):
            return
    if not isinstance(raw, dict):
        return
    usage.input_tokens += _as_int(raw.get("input"))
    usage.output_tokens += _as_int(raw.get("output"))
    usage.total_tokens += _as_int(raw.get("totalTokens"))
    if usage.total_tokens == 0:
        usage.total_tokens += _as_int(raw.get("total_tokens"))
    cost = raw.get("cost")
    if isinstance(cost, dict):
        usage.cost_usd += _as_float(cost.get("total"))


# --- bounded framing ----------------------------------------------------------


def _drain_line(reader: Any) -> None:
    """Consume the remainder of an oversized frame so the stream stays aligned."""
    while True:
        try:
            rest = reader.readline(8192)
        except (OSError, ValueError):
            return
        if not rest or rest.endswith(b"\n") or rest.endswith("\n"):
            return


def read_bounded_line(reader: Any, max_bytes: int) -> tuple[bytes, bool]:
    """Read one LF-terminated line bounded by ``max_bytes``.

    Returns ``(line, eof)``. Raises :class:`RPCFrameTooLargeError` when the line
    exceeds the bound (after draining to the next newline).
    """
    chunks: list[bytes] = []
    total = 0
    while True:
        limit = -1 if max_bytes <= 0 else max_bytes - total
        if max_bytes > 0 and limit <= 0:
            _drain_line(reader)
            raise RPCFrameTooLargeError(max_bytes)
        chunk = reader.readline(limit)
        if not chunk:
            return b"".join(chunks), True
        if isinstance(chunk, str):
            chunk = chunk.encode("utf-8")
        chunks.append(chunk)
        total += len(chunk)
        if chunk.endswith(b"\n"):
            return b"".join(chunks), False
        if max_bytes > 0 and total >= max_bytes:
            # A complete line of exactly max bytes is fine only if EOF follows.
            probe = reader.readline(1)
            if isinstance(probe, str):
                probe = probe.encode("utf-8")
            if probe:
                chunks.append(probe)
                _drain_line(reader)
                raise RPCFrameTooLargeError(max_bytes)
            return b"".join(chunks), True
