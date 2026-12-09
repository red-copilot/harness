"""Small engine helpers (port of engine/json_utils.go and engine/util.go)."""

from __future__ import annotations

# Go's DefaultToolCallTimeout is 30 * time.Second. Python durations are seconds.
DEFAULT_TOOL_CALL_TIMEOUT = 30.0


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
