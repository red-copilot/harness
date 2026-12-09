"""Journal entries staged by the writer.

Python port of ``engine/kernel/entries.go``. An entry is a record type plus a
JSON-ready payload; the writer seals and chains it. Payloads are plain
mappings because :mod:`red_harness.journal` validates payloads structurally
(required keys plus canonical encoding), not nominally.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Sequence

from ..core import Artifact, Observation, dataclass_dict
from ..journal import RecordType

__all__ = ["Entry", "observation_entries"]


@dataclass
class Entry:
    """One staged journal record (Go ``kernel.entry``)."""

    type: str
    payload: Any = None


def observation_entries(
    observations: Sequence[Observation],
) -> tuple[list[Entry], list[str], list[str]]:
    """Turn archived observations into the journal entries that record them.

    The same artifact may be evidence for two observations; it is still one
    artifact, and the board refuses a second store event for it. Returns the
    entries plus the observation and artifact ids in first-seen order.
    """
    entries: list[Entry] = []
    observation_ids: list[str] = []
    artifact_ids: list[str] = []
    seen_artifacts: set[str] = set()
    for observation in observations:
        for artifact in observation.evidence:
            if not isinstance(artifact, Artifact):
                raise TypeError("observation evidence must contain Artifact values")
            if artifact.id in seen_artifacts:
                continue
            seen_artifacts.add(artifact.id)
            artifact_ids.append(artifact.id)
            entries.append(
                Entry(
                    RecordType.ARTIFACT_STORED,
                    {"artifact": dataclass_dict(artifact)},
                )
            )
        observation_ids.append(observation.id)
        entries.append(
            Entry(
                RecordType.OBSERVATION_CREATED,
                {"observation": dataclass_dict(observation)},
            )
        )
    return entries, observation_ids, artifact_ids
