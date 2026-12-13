"""Objective-artefact harvesting.

Python port of ``engine/kernel/harvest.go``. The commonest bench failure was
never a missed flag: it was a flag the agent found but never archived, so the
verifier could not see it. The harvester scans the Executor session workspaces
for the task's ``accept_pattern`` and turns a match into ordinary evidence: it
writes one evidence file, archives it through the same redaction/hashing/audit
path every other observation uses, and records a finding claim. Whether the
match counts is still the verifier's (or the graph's) call.

A Run that configures ``exploration.stop_signal_file`` but no ``accept_pattern``
has the same problem in a different spelling: the operator told the agent where
to leave the deliverable, and the attempt loop already stops on that file, but
nothing archived it. That file is therefore harvested as its own evidence even
when no pattern is configured; its contents are not parsed, so the verifier
still decides.

Harvest deliberately does not invent work: evidence must belong to a real
attempt, so a Run that has not started one is left alone.
"""

from __future__ import annotations

import re
from typing import Any

from ..core import Claim, ClaimKind, HarnessError, validate_claim
from ..journal import RecordType, dataclass_dict
from .entries import Entry, observation_entries
from .evidence import EvidenceArchiveRequest, archive_evidence

__all__ = ["harvest_objective", "first_match", "unique"]

# maxHarvestFileBytes bounds what the harvester reads. The objective artefact is
# a line of text; anything larger is a log or a binary.
MAX_HARVEST_FILE_BYTES = 4 << 20
# maxHarvestMatches bounds the evidence the harvester contributes.
MAX_HARVEST_MATCHES = 8


def harvest_objective(controller: Any) -> int:
    """Scan session workspaces for the objective shape and archive a finding.

    Returns the number of matched values (0 when the task declares no
    ``accept_pattern`` and no ``stop_signal_file`` holds anything). Raises on a
    real failure.
    """
    pattern = str(controller.manifest.task.accept_pattern or "").strip()
    if pattern:
        try:
            re.compile(pattern)
        except re.error as err:
            raise HarnessError(f"accept_pattern {pattern!r}: {err}") from err

    signal = str(
        getattr(controller.policy.exploration, "stop_signal_file", "") or ""
    ).strip()
    if not pattern and not signal:
        return 0

    workspace = controller.runner.workspace
    scanner = getattr(workspace, "scan_harvest", None)
    evidence_writer = getattr(workspace, "write_harvest_evidence", None)
    if not callable(scanner) or not callable(evidence_writer):
        raise HarnessError(
            "workspace does not support confined objective harvesting; "
            "implement scan_harvest and write_harvest_evidence"
        )

    matches: list[str] = []
    sources: list[str] = []
    host = ""
    for session_id in controller.session_ids:
        if session_id == "planner":
            continue
        root = controller.dirs.session_dir(session_id)
        if not host:
            host = session_id
        found, found_sources = scanner(
            controller.dirs.root(),
            root,
            pattern,
            signal,
            MAX_HARVEST_FILE_BYTES,
            MAX_HARVEST_MATCHES - len(matches),
        )
        matches.extend(found)
        sources.extend(found_sources)
        if len(matches) >= MAX_HARVEST_MATCHES:
            break
    if not matches:
        return 0

    # Materialise one evidence file through the Workspace's confined writer.
    if not host:
        return 0
    root = controller.dirs.session_dir(host)
    relative = evidence_writer(controller.dirs.root(), root, matches)


    board = controller.writer.board_snapshot()
    if not board.attempts:
        # Nothing to attach to: the board refuses an observation whose intent
        # does not exist, and inventing one would manufacture work.
        return 0
    last = board.attempts[-1]

    observations = archive_evidence(
        controller.runner.store,
        controller.writer.redactor,
        controller.runner.workspace,
        EvidenceArchiveRequest(
            now=controller.now(),
            run_id=controller.id,
            intent_id=last.intent_id,
            attempt_id=last.id,
            session_id=last.session_id,
            workspace_dir=root,
            target=controller.target,
            observations=[
                _harvest_proposal(controller, sources, relative)
            ],
            max_files=controller.policy.evidence.max_evidence_files_per_attempt,
            max_file_bytes=controller.policy.evidence.max_artifact_bytes,
            max_total_bytes=controller.policy.evidence.max_attempt_artifact_bytes,
        ),
    )

    now = controller.now()
    claim_id = controller.writer.entity("claim")
    entries, observation_ids, artifact_ids = observation_entries(observations)
    why = f"pattern {pattern}" if pattern else f"stop_signal_file {signal}"
    claim = Claim(
        id=claim_id,
        run_id=controller.id,
        task_id=controller.manifest.task.id,
        kind=ClaimKind.FINDING,
        description=(
            f"objective artefact harvested from {', '.join(unique(sources))} "
            f"({why}): {first_match(matches)}"
        ),
        observation_ids=observation_ids,
        artifact_ids=artifact_ids,
        created_at=now,
        source_intent_id=last.intent_id,
    )
    try:
        validate_claim(claim)
    except HarnessError as err:
        raise HarnessError(f"harvest claim: {err}") from err
    entries.append(
        Entry(RecordType.CLAIM_CREATED, {"claim": dataclass_dict(claim)})
    )
    controller.writer.append(now, *entries)
    return len(matches)


def _harvest_proposal(controller: Any, sources: list[str], relative: str) -> Any:
    from ..core import ObservationProposal

    return ObservationProposal(
        local_id="harvest",
        kind="harvest",
        summary=f"objective pattern matched in {', '.join(unique(sources))}",
        target=controller.target.target_id,
        evidence_files=[relative],
    )


def unique(values: list[str]) -> list[str]:
    seen: set[str] = set()
    out: list[str] = []
    for value in values:
        if value in seen:
            continue
        seen.add(value)
        out.append(value)
    return out


def first_match(values: list[str]) -> str:
    """Keep the claim readable without dumping every match into it."""
    if not values:
        return ""
    value = values[0]
    if len(value) > 12:
        value = value[:12] + "..."
    return value
