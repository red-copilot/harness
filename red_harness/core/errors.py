"""Fail-closed domain error types."""

from __future__ import annotations

__all__ = [
    "HarnessError",
    "CorruptJournal",
    "StaleHead",
    "TerminalRun",
    "NotFound",
    "FactProvenanceError",
]


class HarnessError(Exception):
    """Base error for domain rejections. Fail closed; never panic."""

class CorruptJournal(HarnessError):
    """Chain, checkpoint, or replay inconsistency. Never repaired automatically."""

class StaleHead(HarnessError):
    """Journal head moved under the writer."""

class TerminalRun(HarnessError):
    """The run is already terminal and cannot change."""

class NotFound(HarnessError):
    """Requested record does not exist."""

class FactProvenanceError(HarnessError):
    """A fact cannot be tied to archived evidence."""
