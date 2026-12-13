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

import os
import re
import stat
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
    matcher = None
    if pattern:
        try:
            matcher = re.compile(pattern)
        except re.error as err:
            raise HarnessError(f"accept_pattern {pattern!r}: {err}") from err

    signal = str(
        getattr(controller.policy.exploration, "stop_signal_file", "") or ""
    ).strip()
    if matcher is None and not signal:
        return 0

    matches: list[str] = []
    sources: list[str] = []
    seen: set[str] = set()
    host = ""
    stop = False
    for session_id in controller.session_ids:
        if session_id == "planner":
            continue
        root = controller.dirs.session_dir(session_id)
        if not host:
            host = session_id
        if signal:
            found, source = _read_signal(root, signal)
            if found is not None and found not in seen:
                seen.add(found)
                matches.append(found)
                sources.append(source)
        if matcher is None or len(matches) >= MAX_HARVEST_MATCHES:
            continue
        for current, dirnames, filenames in os.walk(root, followlinks=False):
            # Session-local runtime state is never evidence.
            dirnames[:] = [name for name in dirnames if name not in (".pi", "harvest")]
            for name in filenames:
                path = os.path.join(current, name)
                try:
                    info = os.stat(path)
                except OSError:
                    continue
                if not os.path.isfile(path) or info.st_size > MAX_HARVEST_FILE_BYTES:
                    continue
                try:
                    with open(path, "rb") as handle:
                        content = handle.read()
                    text = content.decode("utf-8")
                except (OSError, UnicodeDecodeError):
                    continue
                found = [match.group(0) for match in matcher.finditer(text)]
                if not found:
                    continue
                rel = os.path.relpath(path, root)
                for value in found:
                    if value in seen:
                        continue
                    seen.add(value)
                    matches.append(value)
                    sources.append(rel)
                if len(matches) >= MAX_HARVEST_MATCHES:
                    stop = True
                    break
            if stop:
                break
        if len(matches) >= MAX_HARVEST_MATCHES:
            break
    if not matches:
        return 0

    # Materialise one evidence file so the artefact travels through the same
    # redaction, hashing and audit path as every other observation.
    if not host:
        return 0
    root = controller.dirs.session_dir(host)
    relative = os.path.join("harvest", "objective.txt")
    target = os.path.join(root, relative)
    try:
        os.makedirs(os.path.dirname(target), mode=0o700, exist_ok=True)
        with open(target, "wb") as handle:
            handle.write(("\n".join(matches) + "\n").encode("utf-8"))
    except OSError as err:
        raise HarnessError(f"harvest file: {err}") from err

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


def _read_signal(root: str, relative: str) -> tuple[str | None, str]:
    """Read the operator-declared deliverable, if this session wrote one.

    Whitespace around the file is dropped so a blank file is not a finding.
    The bytes themselves are not parsed or reshaped: harvesting is archiving,
    not judging.
    An absolute path, a ``..`` escape or a symlink is not a deliverable.
    Following one would archive a file the session never wrote.
    """
    clean = _signal_path(relative)
    if clean is None:
        return None, ""
    path = os.path.join(root, clean)
    try:
        info = os.lstat(path)
    except OSError:
        return None, ""
    if os.path.islink(path) or not stat.S_ISREG(info.st_mode):
        return None, ""
    if info.st_size > MAX_HARVEST_FILE_BYTES:
        return None, ""
    try:
        fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    except OSError:
        return None, ""
    try:
        # Re-check the opened descriptor. The path can be replaced between the
        # lstat above and this open; the size that counts is the one we read.
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > MAX_HARVEST_FILE_BYTES:
            return None, ""
        content = os.read(fd, info.st_size + 1)
    except OSError:
        return None, ""
    finally:
        os.close(fd)
    if len(content) > MAX_HARVEST_FILE_BYTES:
        return None, ""
    try:
        text = content.decode("utf-8").strip()
    except UnicodeDecodeError:
        return None, ""
    if not text:
        return None, ""
    return text, clean


def _signal_path(relative: str) -> str | None:
    """The signal file as a path inside the session root, or nothing."""
    if not relative or os.path.isabs(relative):
        return None
    clean = os.path.normpath(relative)
    if clean in (".", "..") or clean.startswith(".." + os.sep):
        return None
    return clean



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
