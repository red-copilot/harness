"""Confined handout fetching for the Cyber Arena adapter.

Handout paths come from the platform, so they are treated as untrusted input:
a listing that names ``../``, an absolute path, or a path outside the
``handouts/`` prefix is refused before any request or write.
"""

from __future__ import annotations

import os
from pathlib import PurePosixPath

from ...core import HarnessError

__all__ = ["reject_escaping_path", "write_handout"]


def reject_escaping_path(path: str) -> str:
    """Return ``path`` unchanged when it is a relative, non-escaping path."""

    text = str(path or "").strip()
    if not text:
        raise HarnessError("handout path is empty")
    candidate = PurePosixPath(text)
    if candidate.is_absolute():
        raise HarnessError(f"handout path {text!r} is absolute")
    parts = candidate.parts
    if not parts or parts[0] == ".." or any(part == ".." for part in parts):
        raise HarnessError(f"handout path {text!r} escapes the handout root")
    return text


def write_handout(root: str, relative: str, payload: bytes) -> str:
    """Write one handout under ``root`` without following links or overwriting."""

    clean = reject_escaping_path(relative)
    base = os.path.abspath(root)
    target = os.path.abspath(os.path.join(base, *PurePosixPath(clean).parts))
    if target != base and not target.startswith(base + os.sep):
        raise HarnessError(f"handout path {relative!r} escapes the handout root")
    directory = os.path.dirname(target)
    os.makedirs(directory, mode=0o700, exist_ok=True)
    descriptor = os.open(
        target,
        os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
        0o600,
    )
    try:
        with os.fdopen(descriptor, "wb") as handle:
            handle.write(payload)
            handle.flush()
            os.fsync(handle.fileno())
    except BaseException:
        try:
            os.unlink(target)
        except OSError:
            pass
        raise
    return target
