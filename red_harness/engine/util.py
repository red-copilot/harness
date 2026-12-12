"""Small engine helpers (port of engine/json_utils.go and engine/util.go)."""

from __future__ import annotations

import re

# Go's DefaultToolCallTimeout is 30 * time.Second. Python durations are seconds.
DEFAULT_TOOL_CALL_TIMEOUT = 30.0

#: Characters a renderer treats as a line break. Text that reaches a one-line
#: prompt slot is flattened with these replaced, so a value cannot forge a
#: sibling record (a graph node line, a claim line or a fenced block).
_LINE_BREAKS = re.compile(r"[\r\n\u2028\u2029\x85\x0b\x0c]")


def truncate_utf8(value: str, limit: int) -> str:
    """Cut *value* to at most *limit* bytes without splitting a code point."""
    if limit <= 0:
        return value
    encoded = value.encode("utf-8")
    if len(encoded) <= limit:
        return value
    encoded = encoded[:limit]
    while encoded:
        try:
            return encoded.decode("utf-8")
        except UnicodeDecodeError:
            encoded = encoded[:-1]
    return ""


def sanitize_prompt_field(value: str, limit: int) -> str:
    """Render untrusted text into a single prompt line.

    Two rules, both owned by the prompt layer rather than by the data:

    * the fence markers are escaped, so a value cannot open or close the
      renderer's own ``<untrusted_data>`` block;
    * every line break becomes a space, so a value cannot forge a sibling
      record (a graph node line, a claim line or a fenced block).

    The byte budget is applied last, after escaping, so truncation cannot
    recreate a marker that the escaping just neutralised.
    """
    text = str(value)
    text = text.replace("<untrusted_data>", "&lt;untrusted_data&gt;")
    text = text.replace("</untrusted_data>", "&lt;/untrusted_data&gt;")
    text = _LINE_BREAKS.sub(" ", text)
    return truncate_utf8(text, limit)
