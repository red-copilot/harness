"""Production kernel ports: clock, IDs, secrets and the confined workspace.

Port of ``runtime/ports.go`` and ``runtime/workspace.go``. This is the only
package that performs kernel-adjacent filesystem I/O.
"""

from __future__ import annotations

import hashlib
import json
import os
import secrets
import shutil
import stat
import tempfile
from datetime import datetime, timezone
from pathlib import Path
from typing import BinaryIO, Callable, Optional

from .core import HarnessError
from .engine.ports import EvidenceFile, RunDirs
from .engine.turn import REPORT_FILE_NAME


class SystemClock:
    def now(self) -> datetime:
        return datetime.now(timezone.utc)


class CryptoIDs:
    def new_run_id(self) -> str:
        return secrets.token_hex(16)


class OSSecrets:
    def lookup_env(self, name: str) -> tuple[str, bool]:
        if name in os.environ:
            return os.environ[name], True
        return "", False


def _safe_segment(value: str, label: str) -> None:
    if not value.strip():
        raise HarnessError(f"{label} is required")
    if (
        value != value.strip()
        or value in (".", "..")
        or os.path.isabs(value)
        or "/" in value
        or "\\" in value
        or os.path.normpath(value) != value
    ):
        raise HarnessError(f"{label} must be a single safe path segment")


class OSRunDirs:
    """Directory layout of one prepared Run (Go ``osRunDirs``).

    The kernel contract is method-based (``root()``, ``task_dir()``,
    ``skills_dir()``, ``session_dir(id)``); the Go-style CamelCase names are
    aliases kept for parity with callers written against the Go spelling.
    """

    def __init__(self, root: str, task_dir: str, skills_dir: str) -> None:
        self._root = root
        self._task_dir = task_dir
        self._skills_dir = skills_dir

    def root(self) -> str:
        return self._root

    def task_dir(self) -> str:
        return self._task_dir

    def skills_dir(self) -> str:
        return self._skills_dir

    def session_dir(self, session_id: str) -> str:
        return os.path.join(self._root, session_id)

    # Go-style accessors kept alongside the snake_case protocol methods.
    Root = root
    TaskDir = task_dir
    SkillsDir = skills_dir
    SessionDir = session_dir

    def prepare_session(self, session_id: str) -> str:
        _safe_segment(session_id, "session id")
        directory = self.session_dir(session_id)
        os.makedirs(directory, mode=0o700, exist_ok=True)
        return directory


class OSWorkspace:
    """The production, confinement-enforcing Workspace."""

    def prepare_run(
        self,
        root: str,
        run_id: str,
        materialize_skills: Optional[Callable[[str], None]] = None,
    ) -> RunDirs:
        if not root.strip():
            raise HarnessError("workspace root is required")
        _safe_segment(run_id, "run id")
        run_root = os.path.join(root, run_id)
        abs_root = os.path.abspath(root)
        abs_run = os.path.abspath(run_root)
        rel = os.path.relpath(abs_run, abs_root)
        if rel in (".", "..") or rel.startswith(".." + os.sep):
            raise HarnessError("run id escapes the workspace root")
        task_dir = os.path.join(run_root, "task")
        skills_dir = os.path.join(run_root, "skills")
        os.makedirs(task_dir, mode=0o700, exist_ok=True)
        os.makedirs(skills_dir, mode=0o700, exist_ok=True)
        if materialize_skills is not None:
            try:
                materialize_skills(skills_dir)
            except Exception as err:  # noqa: BLE001
                raise HarnessError(f"materialize skills: {err}") from err
        return OSRunDirs(root=run_root, task_dir=task_dir, skills_dir=skills_dir)

    def clear_report(self, workspace_dir: str) -> None:
        if not workspace_dir.strip():
            raise HarnessError("report workspace is required")
        path = os.path.join(workspace_dir, REPORT_FILE_NAME)
        try:
            os.remove(path)
        except FileNotFoundError:
            pass
        except OSError as err:
            raise HarnessError(f"clear report: {err}") from err

    def read_report(self, workspace_dir: str, max_bytes: int) -> bytes:
        if not workspace_dir.strip():
            raise HarnessError("report workspace is required")
        try:
            root = os.path.realpath(workspace_dir, strict=True)
        except OSError as err:
            raise HarnessError(f"resolve report workspace: {err}") from err
        path = os.path.join(root, REPORT_FILE_NAME)
        info = os.lstat(path)
        if os.path.islink(path) or not os.path.isfile(path):
            raise HarnessError("report must be a regular file")
        if max_bytes > 0 and info.st_size > max_bytes:
            raise HarnessError(f"report exceeds {max_bytes} bytes")
        data = Path(path).read_bytes()
        if max_bytes > 0 and len(data) > max_bytes:
            raise HarnessError(f"report exceeds {max_bytes} bytes")
        return data

    def open_evidence(self, workspace_dir: str, rel_path: str, max_bytes: int) -> EvidenceFile:
        _eval_root, eval_path, rel, info = _resolve_evidence(workspace_dir, rel_path)
        file = open(eval_path, "rb")
        try:
            after = os.fstat(file.fileno())
            current = os.lstat(eval_path)
            if not (
                os.path.samestat(info, after)
                and os.path.samestat(after, current)
            ):
                raise HarnessError(
                    f"evidence path changed while opening: {rel_path!r}"
                )
            if not stat.S_ISREG(after.st_mode):
                raise HarnessError(
                    f"evidence path is not a regular file: {rel_path!r}"
                )
            if max_bytes > 0 and after.st_size > max_bytes:
                raise HarnessError(f"evidence file {rel_path!r} exceeds size limit")
        except Exception:
            file.close()
            raise
        reader = _LimitedReader(file, max_bytes) if max_bytes > 0 else file
        return EvidenceFile(rel=rel, size=after.st_size, reader=reader)

    def materialize_evidence(
        self,
        root: str,
        artifacts: list,
        open_fn: Callable[[str], BinaryIO],
    ) -> tuple[str, Callable[[], None]]:
        os.makedirs(root, mode=0o700, exist_ok=True)
        directory = tempfile.mkdtemp(prefix="verifier-", dir=root)
        def cleanup() -> None:
            shutil.rmtree(directory, ignore_errors=True)

        try:
            for artifact in artifacts:
                if len(artifact.id) < 2:
                    raise HarnessError(f"artifact {artifact.id!r} has an invalid id")
                reader = open_fn(artifact.id)
                try:
                    name = os.path.basename(artifact.name)
                    if name in (".", os.sep):
                        name = artifact.id
                    target = os.path.join(
                        directory, artifact.id[:2], artifact.id, artifact.attempt_id, name
                    )
                    os.makedirs(os.path.dirname(target), mode=0o700, exist_ok=True)
                    hasher = hashlib.sha256()
                    written = 0
                    with open(target, "xb") as out:
                        while True:
                            chunk = reader.read(65536)
                            if not chunk:
                                break
                            hasher.update(chunk)
                            out.write(chunk)
                            written += len(chunk)
                finally:
                    reader.close()
                _verify_artifact_bytes(artifact, hasher.hexdigest(), written)
            manifest = json.dumps(
                {"artifacts": [_artifact_dict(a) for a in artifacts]},
                indent=2,
                sort_keys=True,
            )
            Path(os.path.join(directory, "manifest.json")).write_text(
                manifest + "\n", encoding="utf-8"
            )
            return directory, cleanup
        except Exception:
            cleanup()
            raise


def _verify_artifact_bytes(artifact, digest: str, size: int) -> None:
    if not artifact.sha256:
        raise HarnessError(f"artifact {artifact.id} has no sha256")
    if digest != artifact.sha256:
        raise HarnessError(
            f"artifact {artifact.id} content hash {digest} does not match metadata {artifact.sha256}"
        )
    if artifact.size and artifact.size != size:
        raise HarnessError(
            f"artifact {artifact.id} content size {size} does not match metadata {artifact.size}"
        )


def _artifact_dict(artifact) -> dict:
    from .core import dataclass_dict

    return dataclass_dict(artifact)


# --- skill packs --------------------------------------------------------------

SKILL_FILE = "SKILL.md"


def skills_materializer(source: str) -> Optional[Callable[[str], None]]:
    """Return a hook that copies a configured skill pack into a Run, or ``None``.

    A skill is a child directory of ``source`` holding a ``SKILL.md``; the Pi
    adapter mounts the copied tree read-only at ``/skills``. An unset source
    keeps the historical empty mount, so existing configs stay unchanged.
    """
    if not source:
        return None

    def materialize(skills_dir: str) -> None:
        copy_skill_pack(source, skills_dir)

    return materialize


def copy_skill_pack(source: str, dest: str) -> None:
    """Copy every skill under ``source`` into ``dest``, refusing unsafe entries.

    Only child directories holding a ``SKILL.md`` are copied: a stray ``.env``
    or editor backup beside them must not reach the mount. The pack is
    validated whole before the first byte is written, so a refused pack leaves
    no partial skill behind. Symlinks are refused rather than followed and
    non-regular files are rejected.
    """
    if not source:
        raise HarnessError("skills source is required")
    root = os.path.realpath(source)
    if not os.path.isdir(root):
        raise HarnessError(f"skills directory does not exist: {source!r}")
    files: list[tuple[str, str]] = []
    for name in _skill_directories(root):
        skill_dir = os.path.join(root, name)
        for dirpath, dirnames, filenames in os.walk(skill_dir, followlinks=False):
            for entry in sorted(dirnames):
                _reject_unsafe_entry(root, os.path.join(dirpath, entry))
            for entry in sorted(filenames):
                path = os.path.join(dirpath, entry)
                _reject_unsafe_entry(root, path)
                files.append((path, os.path.relpath(path, root)))
    if files and not dest:
        raise HarnessError("skills destination is required")
    os.makedirs(dest, mode=0o700, exist_ok=True)
    for path, rel_path in files:
        target = os.path.join(dest, rel_path)
        parent = os.path.dirname(target)
        if parent:
            os.makedirs(parent, mode=0o700, exist_ok=True)
        shutil.copyfile(path, target)


def _skill_directories(root: str) -> list[str]:
    """Return the sorted names of child directories that hold ``SKILL.md``."""
    try:
        entries = sorted(os.scandir(root), key=lambda entry: entry.name)
    except OSError as err:
        raise HarnessError(f"read skills directory: {err}") from err
    names: list[str] = []
    for entry in entries:
        _reject_unsafe_entry(root, entry.path)
        if not entry.is_dir(follow_symlinks=False):
            continue
        if os.path.isfile(os.path.join(entry.path, SKILL_FILE)):
            names.append(entry.name)
    return names


def _reject_unsafe_entry(root: str, path: str) -> None:
    if os.path.islink(path):
        raise HarnessError(f"skills directory contains a symlink: {path}")
    mode = os.lstat(path).st_mode
    if not (stat.S_ISDIR(mode) or stat.S_ISREG(mode)):
        raise HarnessError(f"skills directory contains a special file: {path}")
    if not _within(root, path):
        raise HarnessError(f"skills path escapes its root: {path}")


def _within(root: str, path: str) -> bool:
    rel_path = os.path.relpath(os.path.realpath(path), root)
    return rel_path != ".." and not rel_path.startswith(".." + os.sep)


class _LimitedReader:
    def __init__(self, file: BinaryIO, limit: int) -> None:
        self._file = file
        self._remaining = limit + 1

    def read(self, size: int = -1) -> bytes:
        if self._remaining <= 0:
            return b""
        if size is None or size < 0 or size > self._remaining:
            size = self._remaining
        chunk = self._file.read(size)
        self._remaining -= len(chunk)
        return chunk

    def close(self) -> None:
        self._file.close()


def _resolve_evidence(root: str, candidate: str) -> tuple[str, str, str, os.stat_result]:
    if not root.strip():
        raise HarnessError("workspace root is required")
    try:
        eval_root = os.path.realpath(root, strict=True)
    except OSError as err:
        raise HarnessError(f"resolve workspace: {err}") from err
    if not candidate or os.path.isabs(candidate):
        raise HarnessError(f"invalid evidence path {candidate!r}")
    clean = os.path.normpath(candidate)
    if clean in (".", "..") or clean.startswith(".." + os.sep):
        raise HarnessError(f"evidence path escapes workspace: {candidate!r}")
    resolved = os.path.join(eval_root, clean)
    try:
        eval_path = os.path.realpath(resolved, strict=True)
    except OSError as err:
        raise HarnessError(f"resolve evidence path: {err}") from err
    rel = os.path.relpath(eval_path, eval_root)
    if rel == ".." or rel.startswith(".." + os.sep):
        raise HarnessError(f"evidence path escapes workspace: {candidate!r}")
    info = os.lstat(eval_path)
    if not stat.S_ISREG(info.st_mode):
        raise HarnessError(f"evidence path is not a regular file: {candidate!r}")
    return eval_root, eval_path, rel, info
