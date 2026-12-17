"""Production kernel ports: clock, IDs, secrets and the confined workspace.

Port of ``runtime/ports.go`` and ``runtime/workspace.go``. This is the only
package that performs kernel-adjacent filesystem I/O.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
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
        # O_NOFOLLOW makes the symlink refusal atomic with the open, and the
        # fstat checks describe the inode actually opened rather than a path
        # the agent may have swapped between check and read.
        try:
            descriptor = os.open(
                path,
                os.O_RDONLY
                | getattr(os, "O_NOFOLLOW", 0)
                | getattr(os, "O_NONBLOCK", 0),
            )
        except FileNotFoundError:
            raise
        except OSError as err:
            raise HarnessError(f"report must be a regular file: {err}") from err
        try:
            info = os.fstat(descriptor)
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                raise HarnessError("report must be a single-link regular file")
            if max_bytes > 0 and info.st_size > max_bytes:
                raise HarnessError(f"report exceeds {max_bytes} bytes")
            reader = os.fdopen(descriptor, "rb")
            descriptor = -1
            with reader:
                if max_bytes > 0:
                    data = reader.read(max_bytes + 1)
                    if len(data) > max_bytes:
                        raise HarnessError(f"report exceeds {max_bytes} bytes")
                else:
                    data = reader.read()
        finally:
            if descriptor >= 0:
                os.close(descriptor)
        return data

    def open_evidence(self, workspace_dir: str, rel_path: str, max_bytes: int) -> EvidenceFile:
        _eval_root, eval_path, rel, info = _resolve_evidence(workspace_dir, rel_path)
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise HarnessError(
                f"evidence path must be a single-link regular file: {rel_path!r}"
            )
        fd = os.open(
            eval_path,
            os.O_RDONLY
            | getattr(os, "O_NOFOLLOW", 0)
            | getattr(os, "O_NONBLOCK", 0),
        )
        file = os.fdopen(fd, "rb")
        try:
            after = os.fstat(file.fileno())
            current = os.lstat(eval_path)
            if not (
                os.path.samestat(info, after)
                and os.path.samestat(after, current)
                and after.st_nlink == 1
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

    def scan_harvest(
        self,
        run_root: str,
        workspace_dir: str,
        pattern: str,
        stop_signal_file: str,
        max_file_bytes: int,
        max_matches: int,
    ) -> tuple[list[str], list[str]]:
        return _scan_harvest(
            run_root, workspace_dir, pattern, stop_signal_file, max_file_bytes, max_matches
        )

    def write_harvest_evidence(
        self, run_root: str, workspace_dir: str, values: list[str]
    ) -> str:
        return _write_harvest_evidence(run_root, workspace_dir, values)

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


def _scan_harvest(
    run_root: str,
    root: str,
    pattern: str,
    signal: str,
    max_bytes: int,
    max_matches: int,
) -> tuple[list[str], list[str]]:
    """Read bounded session files using directory-relative, no-follow opens."""
    try:
        matcher = re.compile(pattern) if pattern else None
    except re.error as err:
        raise HarnessError(f"accept_pattern {pattern!r}: {err}") from err

    root_path, root_fd = _open_harvest_root(run_root, root)
    values: list[str] = []
    sources: list[str] = []
    seen: set[str] = set()
    try:
        if signal:
            try:
                data, rel = _read_harvest_signal(root_path, root_fd, signal, max_bytes)
                text = data.decode("utf-8").strip()
                if text:
                    values.append(text)
                    sources.append(rel)
                    seen.add(text)
            except (OSError, UnicodeDecodeError, HarnessError, ValueError):
                pass
        if matcher is None or len(values) >= max_matches:
            return values[:max_matches], sources[:max_matches]

        examined = 0
        stopped = False

        def walk(directory_fd: int, prefix: str) -> None:
            nonlocal examined, stopped
            try:
                names = sorted(os.listdir(directory_fd))
            except OSError:
                return
            for name in names:
                if stopped:
                    break
                if not name or name in (".", "..") or "/" in name:
                    continue
                rel = f"{prefix}/{name}" if prefix else name
                if not prefix and name in (".pi", "harvest"):
                    continue
                try:
                    info = os.stat(name, dir_fd=directory_fd, follow_symlinks=False)
                except OSError:
                    continue
                if stat.S_ISDIR(info.st_mode):
                    try:
                        child = os.open(name, _harvest_directory_flags(), dir_fd=directory_fd)
                    except OSError:
                        continue
                    try:
                        walk(child, rel)
                    finally:
                        os.close(child)
                    continue
                if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                    continue
                examined += 1
                if examined > 4096:
                    stopped = True
                    break
                try:
                    content = _read_harvest_file(directory_fd, name, info, max_bytes)
                    text = content.decode("utf-8")
                except (OSError, UnicodeDecodeError, HarnessError):
                    continue
                for match in matcher.finditer(text):
                    value = match.group(0)
                    if value in seen:
                        continue
                    seen.add(value)
                    values.append(value)
                    sources.append(rel)
                    if len(values) >= max_matches:
                        stopped = True
                        break

        walk(root_fd, "")
        return values[:max_matches], sources[:max_matches]
    finally:
        os.close(root_fd)


def _write_harvest_evidence(run_root: str, root: str, values: list[str]) -> str:
    root_path, root_fd = _open_harvest_root(run_root, root)
    del root_path
    try:
        try:
            os.mkdir("harvest", mode=0o700, dir_fd=root_fd)
        except FileExistsError:
            pass
        directory_fd = os.open("harvest", _harvest_directory_flags(), dir_fd=root_fd)
        try:
            payload = ("\n".join(values) + "\n").encode("utf-8")
            flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0)
            fd = os.open("objective.txt", flags, 0o600, dir_fd=directory_fd)
            try:
                view = memoryview(payload)
                while view:
                    written = os.write(fd, view)
                    if written <= 0:
                        raise OSError("short write")
                    view = view[written:]
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            os.close(directory_fd)
    except OSError as err:
        raise HarnessError(f"harvest file: {err}") from err
    finally:
        os.close(root_fd)
    return "harvest/objective.txt"


def _open_harvest_root(run_root: str, root: str) -> tuple[str, int]:
    if not run_root or not run_root.strip() or not root or not root.strip():
        raise HarnessError("harvest workspace root is required")
    run_path = os.path.abspath(run_root)
    session_path = os.path.abspath(root)
    if os.path.dirname(session_path) != run_path:
        raise HarnessError("harvest session is not a direct child of its run root")
    session_name = os.path.basename(session_path)
    if session_name in ("", ".", ".."):
        raise HarnessError("invalid harvest session directory")
    try:
        canonical_parent = os.path.realpath(run_root, strict=True)
        parent_fd = os.open(canonical_parent, _harvest_directory_flags())
        try:
            fd = os.open(session_name, _harvest_directory_flags(), dir_fd=parent_fd)
        finally:
            os.close(parent_fd)
    except OSError as err:
        raise HarnessError(f"resolve harvest workspace: {err}") from err
    if not stat.S_ISDIR(os.fstat(fd).st_mode):
        os.close(fd)
        raise HarnessError("harvest workspace is not a directory")
    return os.path.join(canonical_parent, session_name), fd


def _harvest_directory_flags() -> int:
    return os.O_RDONLY | getattr(os, "O_DIRECTORY", 0) | getattr(os, "O_NOFOLLOW", 0)


def _read_harvest_signal(
    root: str, root_fd: int, signal: str, max_bytes: int
) -> tuple[bytes, str]:
    if not signal or os.path.isabs(signal):
        raise HarnessError("invalid stop signal path")
    candidate = os.path.realpath(os.path.join(root, signal), strict=True)
    rel = os.path.relpath(candidate, root)
    if rel in (".", "..") or rel.startswith(".." + os.sep):
        raise HarnessError("stop signal escapes session")
    current = os.dup(root_fd)
    try:
        parts = rel.split(os.sep)
        for part in parts[:-1]:
            next_fd = os.open(part, _harvest_directory_flags(), dir_fd=current)
            os.close(current)
            current = next_fd
        info = os.stat(parts[-1], dir_fd=current, follow_symlinks=False)
        return _read_harvest_file(current, parts[-1], info, max_bytes), rel
    finally:
        os.close(current)


def _read_harvest_file(
    directory_fd: int, name: str, info: os.stat_result, max_bytes: int
) -> bytes:
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise HarnessError("harvest source must be an unlinked regular file")
    if max_bytes > 0 and info.st_size > max_bytes:
        raise HarnessError("harvest source exceeds size limit")
    fd = os.open(name, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0), dir_fd=directory_fd)
    try:
        after = os.fstat(fd)
        if not os.path.samestat(info, after) or not stat.S_ISREG(after.st_mode) or after.st_nlink != 1:
            raise HarnessError("harvest source changed while opening")
        limit = max_bytes + 1 if max_bytes > 0 else -1
        chunks: list[bytes] = []
        total = 0
        while limit < 0 or total < limit:
            chunk = os.read(fd, 65536 if limit < 0 else min(65536, limit - total))
            if not chunk:
                break
            chunks.append(chunk)
            total += len(chunk)
        if max_bytes > 0 and total > max_bytes:
            raise HarnessError("harvest source exceeds size limit")
        return b"".join(chunks)
    finally:
        os.close(fd)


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
