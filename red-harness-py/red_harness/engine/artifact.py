"""Attempt evidence archiving.

Port of ``engine/artifact.go``. Every referenced file is validated, redacted,
hashed and stored before any Observation is constructed, so a partial write can
never produce an Observation without its evidence.

``ArtifactWriterInput`` replaces Go's ``ArtifactInput`` (which lives in core in
Go); it is a plain dataclass because the bytes reader is runtime-local.
"""

from __future__ import annotations

import hashlib
from dataclasses import dataclass, field
from datetime import datetime
from typing import BinaryIO, Callable, Optional

from ..core import (
    Artifact,
    HarnessError,
    Observation,
    ObservationProposal,
    authorize_target,
)


class ArtifactStoreError(HarnessError):
    """Canonical evidence-store failure: terminate the Run, do not retry."""


@dataclass
class ArtifactInput:
    run_id: str
    attempt_id: str
    session_id: str
    name: str
    media_type: str
    size: int
    content: BinaryIO


@dataclass
class EvidenceArchiveRequest:
    run_id: str
    intent_id: str
    attempt_id: str
    session_id: str
    target: object
    workspace_dir: str
    observations: list[ObservationProposal] = field(default_factory=list)
    max_files: int = 0
    max_file_bytes: int = 0
    max_total_bytes: int = 0
    now: Optional[datetime] = None


@dataclass
class _PreparedArtifact:
    name: str
    media_type: str
    content: bytes
    redacted: bool


@dataclass
class _PreparedObservation:
    proposal: ObservationProposal
    artifacts: list[_PreparedArtifact]


def archive_attempt_evidence(
    store,
    redactor,
    workspace,
    req: EvidenceArchiveRequest,
) -> list[Observation]:
    if store is None:
        raise ValueError("artifact store is required")
    if workspace is None:
        raise ValueError("workspace is required")
    if not req.observations:
        raise HarnessError("attempt requires at least one observation")
    if not req.workspace_dir.strip():
        raise HarnessError("workspace root is required")

    prepared: list[_PreparedObservation] = []
    total_files = 0
    total_bytes = 0
    for proposal in req.observations:
        if not authorize_target(proposal.target, req.target):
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
        if req.max_files > 0 and total_files > req.max_files:
            raise HarnessError(
                f"evidence file limit exceeded: {total_files} > {req.max_files}"
            )
        item = _PreparedObservation(proposal=proposal, artifacts=[])
        for file in proposal.evidence_files:
            clean = _clean_evidence_path(file)
            read_limit = req.max_file_bytes
            if req.max_total_bytes > 0:
                remaining = req.max_total_bytes - total_bytes
                if remaining < 0:
                    raise HarnessError("evidence aggregate size exceeds limit")
                if read_limit <= 0 or remaining < read_limit:
                    read_limit = remaining + 1
            opened = workspace.open_evidence(req.workspace_dir, clean, read_limit)
            content = opened.reader.read()
            try:
                opened.reader.close()
            except Exception:  # noqa: BLE001 - close failure is not fatal alone
                pass
            total_bytes += len(content)
            if req.max_file_bytes > 0 and len(content) > req.max_file_bytes:
                raise HarnessError(f"evidence file {file!r} exceeds size limit")
            if req.max_total_bytes > 0 and total_bytes > req.max_total_bytes:
                raise HarnessError("evidence aggregate size exceeds limit")
            redacted = False
            try:
                text = content.decode("utf-8")
            except UnicodeDecodeError:
                if redactor.contains(content):
                    raise HarnessError(
                        f"binary evidence {file!r} contains a known secret"
                    )
            else:
                cleaned = redactor.redact(text)
                if cleaned != text:
                    redacted = True
                    content = cleaned.encode("utf-8")
            item.artifacts.append(
                _PreparedArtifact(
                    name=_basename(file),
                    media_type=_media_type(content),
                    content=content,
                    redacted=redacted,
                )
            )
        prepared.append(item)

    now = req.now
    if now is None:
        raise HarnessError("evidence archive time is required")
    out: list[Observation] = []
    for item in prepared:
        artifacts: list[Artifact] = []
        for file in item.artifacts:
            artifact = store.put(
                ArtifactInput(
                    run_id=req.run_id,
                    attempt_id=req.attempt_id,
                    session_id=req.session_id,
                    name=file.name,
                    media_type=file.media_type,
                    size=len(file.content),
                    content=_BytesReader(file.content),
                )
            )
            try:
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
                    artifact.run_id = req.run_id
                if not artifact.attempt_id:
                    artifact.attempt_id = req.attempt_id
                if not artifact.session_id:
                    artifact.session_id = req.session_id
                if not artifact.name:
                    artifact.name = file.name
                artifact.redacted = artifact.redacted or file.redacted
                if artifact.created_at is None:
                    artifact.created_at = now
            except HarnessError:
                raise
            except Exception as err:  # noqa: BLE001
                raise ArtifactStoreError(f"store artifact {file.name!r}: {err}") from err
            artifacts.append(artifact)
        out.append(
            Observation(
                id=f"{req.attempt_id}:obs:{item.proposal.local_id}",
                run_id=req.run_id,
                intent_id=req.intent_id,
                attempt_id=req.attempt_id,
                kind=item.proposal.kind,
                summary=item.proposal.summary,
                target=item.proposal.target,
                evidence=artifacts,
                created_at=now,
            )
        )
    return out


def artifact_content_id(content: bytes) -> str:
    return hashlib.sha256(content).hexdigest()


class _BytesReader:
    """Minimal binary reader over bytes (Go ``bytes.NewReader``)."""

    def __init__(self, data: bytes) -> None:
        self._data = data
        self._pos = 0

    def read(self, size: int = -1) -> bytes:
        if size is None or size < 0:
            chunk = self._data[self._pos :]
            self._pos = len(self._data)
            return chunk
        chunk = self._data[self._pos : self._pos + size]
        self._pos += len(chunk)
        return chunk

    def close(self) -> None:
        self._pos = len(self._data)


def _clean_evidence_path(candidate: str) -> str:
    import os

    if not candidate or os.path.isabs(candidate):
        raise HarnessError(f"invalid evidence path {candidate!r}")
    clean = os.path.normpath(candidate)
    if clean in (".", "..") or clean.startswith(".." + os.sep):
        raise HarnessError(f"evidence path escapes workspace: {candidate!r}")
    return clean


def _basename(path: str) -> str:
    import os

    return os.path.basename(path)


def _media_type(data: bytes) -> str:
    try:
        data.decode("utf-8")
        return "text/plain; charset=utf-8"
    except UnicodeDecodeError:
        return _detect_content_type(data)


def _detect_content_type(data: bytes) -> str:
    """Small, dependency-free equivalent of Go's http.DetectContentType."""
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
