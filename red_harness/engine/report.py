"""Protocol report parsing.

Port of ``engine/report.go``. A report is one JSON object, but a model may wrap
it in prose, a fenced block or a stray placeholder. Every balanced object is
probed in document order and the first that parses as a single object wins.
Anything else fails closed, quoting a snippet so the next planning round can see
what it produced.
"""

from __future__ import annotations

import json
from typing import Any

from ..core import HarnessError

REPORT_PROTOCOL_INSTRUCTION = (
    "Preferred: use a file-writing tool to replace /workspace/report.json with "
    "exactly one JSON object before you finish. If writing the file fails, ending "
    "your turn with that single JSON object as your final message is also accepted. "
    "Each tool invocation is hard-limited to 30 seconds; keep commands shorter and "
    "split long scans.\n"
    "The file must contain that JSON object and nothing else: never command output, "
    "listings or notes, and never the placeholder names from an example.\n"
)

# A report is supposed to be one object; scanning a handful of candidates keeps
# a chatty model recoverable without turning the parser into a search.
MAX_REPORT_CANDIDATES = 8


class ReportError(HarnessError):
    """A protocol report could not be recovered."""


def decode_report(data: bytes | str) -> dict[str, Any]:
    """Return the first balanced JSON object in *data*.

    Unknown fields are tolerated: callers read the keys they know. A payload
    with no balanced object, or whose objects do not parse to a mapping, fails
    closed with a snippet of the rejected text.
    """
    if isinstance(data, str):
        text = data.encode("utf-8")
    else:
        text = data
    trimmed = text.strip()
    if not trimmed:
        raise ReportError("report must contain one JSON object")
    candidates = _report_candidates(trimmed)
    if not candidates:
        raise ReportError("report must contain one JSON object")
    last_err: Exception | None = None
    for candidate in candidates:
        try:
            parsed = json.loads(candidate)
        except (json.JSONDecodeError, UnicodeDecodeError) as err:
            last_err = err
            continue
        if not isinstance(parsed, dict):
            last_err = ReportError("candidate is not a JSON object")
            continue
        return parsed
    if last_err is None:
        last_err = ReportError("no candidate parsed")
    # Go's %q quoting: double quotes with escapes, so the snippet is unambiguous.
    raise ReportError(
        f"{last_err} (rejected payload starts {json.dumps(_report_snippet(trimmed))})"
    ) from last_err


def _report_candidates(text: bytes) -> list[bytes]:
    """Balanced JSON objects in document order, without rescanning the payload.

    A single left-to-right pass records every closed object span. Nested spans
    are dropped in favour of their outermost enclosing object (the parser has
    always treated the whole object as the candidate), and an unclosed outer
    brace still exposes the balanced objects inside it. This is O(n) rather
    than the O(n^2) probe-from-every-brace scan, so a hostile ``{``-filled
    report cannot pin a worker for hours.
    """
    spans: list[tuple[int, int]] = []
    stack: list[int] = []
    in_string = False
    escaped = False
    for index, byte in enumerate(text):
        if escaped:
            escaped = False
        elif in_string and byte == 92:  # backslash
            escaped = True
        elif byte == 34:  # double quote
            in_string = not in_string
        elif in_string:
            continue
        elif byte == 123:  # {
            stack.append(index)
        elif byte == 125 and stack:  # }
            spans.append((stack.pop(), index + 1))
    candidates: list[bytes] = []
    # Keep maximal spans in one pass: an outer object starts earlier and ends
    # later than any span nested inside it.
    max_end = -1
    for start, end in sorted(spans, key=lambda span: (span[0], -span[1])):
        if end <= max_end:
            continue
        max_end = end
        if end - start < 2:
            continue
        candidate = text[start:end]
        if candidate not in candidates:
            candidates.append(candidate)
            if len(candidates) >= MAX_REPORT_CANDIDATES:
                break
    return candidates


def _report_snippet(text: bytes, limit: int = 120) -> str:
    """Collapse a rejected payload to one diagnosable line."""
    collapsed = " ".join(text.decode("utf-8", "replace").split())
    if len(collapsed) > limit:
        collapsed = collapsed[:limit] + "..."
    return collapsed
