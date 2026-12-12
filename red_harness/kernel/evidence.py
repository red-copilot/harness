"""Lenient attempt-evidence archiving for the Run controller.

Python port of ``engine/kernel/evidence.go``. It is deliberately separate from
:mod:`red_harness.engine.artifact`: the engine helper validates, redacts and
stores files, but the kernel archive has three behaviours the engine helper
lacks and that the trust boundary depends on:

* **Lenient fact materialisation.** ``MaterializeFactsLenient`` accepts the
  observations and reports each untraceable fact as a ``FactRejection`` while
  the rest of the observation is archived, instead of failing the whole
  attempt. The rejected facts are journalled as ``fact.rejected`` records.
* **Artifact dedupe by cleaned path.** Agents routinely cite the same
  screenshot from two observations. One file is one artifact per attempt; the
  board refuses a duplicate ``artifact.stored`` event, so the second citation
  reuses the first artifact instead of sealing it again.
* **Kernel error taxonomy.** A store failure is an
  :class:`ArtifactStoreError` (a control error: the Run fails closed); a fact
  that cannot be traced to archived evidence is a ``FactProvenanceError`` that
  fails only the attempt.

The artifact store port is ``put(ArtifactInput) -> Artifact`` (keeping
``red_harness.engine.ports.ArtifactWriter``'s shape). The already-sealed input
is handed to the store; the store is expected to hash and persist it and return
the resulting :class:`red_harness.core.Artifact`.
"""

from __future__ import annotations

import hashlib
import os
from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional

from ..core import (
    Artifact,
    FactRejection,
    HarnessError,
    Observation,
    ObservationProposal,
    authorize_target,
    materialize_facts_lenient,
)

__all__ = [
    "ArtifactStoreError",
    "EvidenceArchiveRequest",
    "EvidenceArchiveSide",
    "archive_evidence",
    "artifact_content_id",
    "clean_evidence_path",
    "evidence_media_type",
]


class ArtifactStoreError(HarnessError):
    """Evidence-store failure: a control error, not a retryable report error."""

    def __init__(self, message: str) -> None:
        self.detail = message
        super().__init__("artifact store: " + message)


@dataclass
class EvidenceArchiveRequest:
    """Inputs for one attempt's evidence archive (Go ``EvidenceArchiveRequest``)."""

    now: Optional[datetime]
    run_id: str
    intent_id: str
    attempt_id: str
    session_id: str
    workspace_dir: str
    target: object
    observations: list[ObservationProposal] = field(default_factory=list)
    max_files: int = 0
    max_file_bytes: int = 0
    max_total_bytes: int = 0


@dataclass
class EvidenceArchiveSide:
    """Side results the caller must journal (Go ``evidenceArchive``)."""

    rejections: list[FactRejection] = field(default_factory=list)


@dataclass
class _PreparedArtifact:
    path: str
    name: str
    media_type: str
    content: bytes
    redacted: bool


@dataclass
class _PreparedObservation:
    proposal: ObservationProposal
    artifacts: list[_PreparedArtifact]


def archive_evidence(
    store: object,
    redactor: object,
    workspace: object,
    request: EvidenceArchiveRequest,
    side: Optional[EvidenceArchiveSide] = None,
) -> list[Observation]:
    """Validate, redact and store every referenced file, then build Observations.

    No Observation is constructed until every artifact write for it succeeded,
    so a partial store failure can never leave evidence that claims more than it
    archived.
    """
    if store is None:
        raise HarnessError("artifact store is required")
    if workspace is None:
        raise HarnessError("workspace is required")
    if not request.observations:
        raise HarnessError("attempt requires at least one observation")
    if not str(request.workspace_dir or "").strip():
        raise HarnessError("workspace root is required")

    prepared: list[_PreparedObservation] = []
    total_files = 0
    total_bytes = 0
    for proposal in request.observations:
        if not authorize_target(proposal.target, request.target):
            raise HarnessError(
                f"observation target {proposal.target!r} is not authorized"
            )
        if not proposal.local_id.strip():
            raise HarnessError("observation local_id is required")
        if not proposal.evidence_files:
            raise HarnessError(
                f"observation {proposal.local_id!r} requires evidence"
            )
        total_files += len(proposal.evidence_files)
        if request.max_files > 0 and total_files > request.max_files:
            raise HarnessError(
                f"evidence file limit exceeded: {total_files} > {request.max_files}"
            )
        item = _PreparedObservation(proposal=proposal, artifacts=[])
        for file in proposal.evidence_files:
            clean = clean_evidence_path(file)
            read_limit = request.max_file_bytes
            if request.max_total_bytes > 0:
                remaining = request.max_total_bytes - total_bytes
                if remaining < 0:
                    raise HarnessError("evidence aggregate size exceeds limit")
                if read_limit <= 0 or remaining < read_limit:
                    read_limit = remaining + 1
            opened = workspace.open_evidence(request.workspace_dir, clean, read_limit)
            try:
                content = opened.reader.read()
            finally:
                try:
                    opened.reader.close()
                except Exception:  # noqa: BLE001 - close failure is not fatal alone
                    pass
            total_bytes += len(content)
            if request.max_file_bytes > 0 and len(content) > request.max_file_bytes:
                raise HarnessError(f"evidence file {file!r} exceeds size limit")
            if request.max_total_bytes > 0 and total_bytes > request.max_total_bytes:
                raise HarnessError("evidence aggregate size exceeds limit")
            redacted = False
            try:
                text = content.decode("utf-8")
            except UnicodeDecodeError:
                if redactor.contains(content):
                    raise HarnessError(
                        f"binary evidence {file!r} contains a known secret"
                    ) from None
            else:
                cleaned = redactor.redact(text)
                if cleaned != text:
                    redacted = True
                    content = cleaned.encode("utf-8")
            item.artifacts.append(
                _PreparedArtifact(
                    path=clean,
                    name=os.path.basename(file),
                    media_type=evidence_media_type(content),
                    content=content,
                    redacted=redacted,
                )
            )
        prepared.append(item)

    now = request.now
    if now is None:
        raise HarnessError("evidence archive time is required")

    out: list[Observation] = []
    archived: dict[str, Artifact] = {}
    for item in prepared:
        artifacts: list[Artifact] = []
        for file in item.artifacts:
            existing = archived.get(file.path)
            if existing is not None:
                artifacts.append(existing)
                continue
            artifact = _seal_and_store(store, redactor, request, file, now)
            archived[file.path] = artifact
            artifacts.append(artifact)

        observation_id = request.attempt_id + ":obs:" + item.proposal.local_id
        # Facts are matched through the same cleaned paths the artifacts were
        # sealed under; the raw citation ("dir/../x") would miss an archived
        # file and silently reject a fact.
        files = [file.path for file in item.artifacts]
        proposal = item.proposal
        proposal.evidence_files = files
        facts, rejected = materialize_facts_lenient(
            proposal.facts, proposal.local_id, observation_id, files, artifacts
        )
        if side is not None and rejected:
            side.rejections.extend(rejected)
        out.append(
            Observation(
                id=observation_id,
                run_id=request.run_id,
                intent_id=request.intent_id,
                attempt_id=request.attempt_id,
                kind=proposal.kind,
                summary=proposal.summary,
                target=proposal.target,
                evidence=artifacts,
                facts=facts,
                created_at=now,
            )
        )
    return out


def _seal_and_store(
    store: object,
    redactor: object,
    request: EvidenceArchiveRequest,
    file: _PreparedArtifact,
    now: datetime,
) -> Artifact:
    from ..redaction import ArtifactInput

    try:
        sealed = redactor.seal_artifact(
            ArtifactInput(
                run_id=request.run_id,
                attempt_id=request.attempt_id,
                session_id=request.session_id,
                name=file.name,
                media_type=file.media_type,
                size=len(file.content),
                content=file.content,
            )
        )
    except HarnessError as err:
        raise ArtifactStoreError(f"seal artifact {file.name!r}: {err}") from err
    try:
        artifact = store.put(sealed.artifact)
    except HarnessError:
        raise
    except Exception as err:  # noqa: BLE001 - adapter boundary
        raise ArtifactStoreError(f"store artifact {file.name!r}: {err}") from err
    if not isinstance(artifact, Artifact):
        raise ArtifactStoreError(
            f"store artifact {file.name!r}: store returned {type(artifact).__name__}"
        )
    expected = artifact_content_id(file.content)
    if not artifact.id:
        artifact.id = expected
    elif artifact.id != expected:
        raise ArtifactStoreError(
            f"artifact {file.name!r} identity {artifact.id!r} does not match content {expected!r}"
        )
    if not artifact.sha256:
        artifact.sha256 = expected
    elif artifact.sha256 != expected:
        raise ArtifactStoreError(
            f"artifact {file.name!r} sha256 {artifact.sha256!r} does not match content {expected!r}"
        )
    if not artifact.size:
        artifact.size = len(file.content)
    elif artifact.size != len(file.content):
        raise ArtifactStoreError(
            f"artifact {file.name!r} size {artifact.size} does not match content {len(file.content)}"
        )
    if not artifact.run_id:
        artifact.run_id = request.run_id
    if not artifact.attempt_id:
        artifact.attempt_id = request.attempt_id
    if not artifact.session_id:
        artifact.session_id = request.session_id
    if not artifact.name:
        artifact.name = file.name
    artifact.redacted = artifact.redacted or file.redacted
    if artifact.created_at is None:
        artifact.created_at = now
    return artifact


def clean_evidence_path(candidate: str) -> str:
    """Reject absolute and escaping citations; return the normalized path."""
    if not candidate or os.path.isabs(candidate):
        raise HarnessError(f"invalid evidence path {candidate!r}")
    clean = os.path.normpath(candidate)
    if clean in (".", "..") or clean.startswith(".." + os.sep):
        raise HarnessError(f"evidence path escapes workspace: {candidate!r}")
    return clean


def artifact_content_id(content: bytes) -> str:
    return hashlib.sha256(content).hexdigest()


def evidence_media_type(data: bytes) -> str:
    try:
        data.decode("utf-8")
        return "text/plain; charset=utf-8"
    except UnicodeDecodeError:
        return _detect_content_type(data)


def _detect_content_type(data: bytes) -> str:
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if data.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if data.startswith(b"GIF87a") or data.startswith(b"GIF89a"):
        return "image/gif"
    if data.startswith(b"%PDF-"):
        return "application/pdf"
    if data.startswith(b"PK\x03\x04"):
        return "application/zip"
    return "application/octet-stream"
