"""Consistent SQLite backup with a verifiable manifest.

Port of ``store/sqlite/backup.go``. The approved cutover is
backup-then-rebuild: the manifest proves the copy before a fresh database is
created, and rollback restores the verified backup.
"""

from __future__ import annotations

import hashlib
import json
import os
import sqlite3
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Optional

from .core import HarnessError


@dataclass
class BackupFile:
    path: str
    backup: str
    sha256: str
    size_bytes: int

    def to_dict(self) -> dict:
        return {
            "path": self.path,
            "backup": self.backup,
            "sha256": self.sha256,
            "size_bytes": self.size_bytes,
        }

    @classmethod
    def from_dict(cls, data: dict) -> "BackupFile":
        return cls(
            path=data.get("path", ""),
            backup=data.get("backup", ""),
            sha256=data.get("sha256", ""),
            size_bytes=int(data.get("size_bytes") or 0),
        )


@dataclass
class WorkbenchBackup:
    source: str = ""
    backup: str = ""
    file_count: int = 0
    total_bytes: int = 0
    files: list[BackupFile] = field(default_factory=list)

    def to_dict(self) -> dict:
        return {
            "source": self.source,
            "backup": self.backup,
            "file_count": self.file_count,
            "total_bytes": self.total_bytes,
            "files": [item.to_dict() for item in self.files],
        }

    @classmethod
    def from_dict(cls, data: dict) -> "WorkbenchBackup":
        return cls(
            source=data.get("source", ""),
            backup=data.get("backup", ""),
            file_count=int(data.get("file_count") or 0),
            total_bytes=int(data.get("total_bytes") or 0),
            files=[BackupFile.from_dict(item) for item in data.get("files") or []],
        )


@dataclass
class BackupManifest:
    source: str = ""
    backup: str = ""
    created_at: str = ""
    sha256: str = ""
    size_bytes: int = 0
    schema_version: Optional[int] = None
    row_counts: dict[str, int] = field(default_factory=dict)
    event_head: str = ""
    artifact_bytes: int = 0
    workbench: Optional[WorkbenchBackup] = None

    def to_dict(self) -> dict:
        out = {
            "source": self.source,
            "backup": self.backup,
            "created_at": self.created_at,
            "sha256": self.sha256,
            "size_bytes": self.size_bytes,
            "row_counts": self.row_counts,
            "artifact_bytes": self.artifact_bytes,
        }
        if self.schema_version is not None:
            out["schema_version"] = self.schema_version
        if self.event_head:
            out["event_head"] = self.event_head
        if self.workbench is not None:
            out["workbench"] = self.workbench.to_dict()
        return out

    @classmethod
    def from_dict(cls, data: dict) -> "BackupManifest":
        return cls(
            source=data.get("source", ""),
            backup=data.get("backup", ""),
            created_at=data.get("created_at", ""),
            sha256=data.get("sha256", ""),
            size_bytes=int(data.get("size_bytes") or 0),
            schema_version=data.get("schema_version"),
            row_counts={k: int(v) for k, v in (data.get("row_counts") or {}).items()},
            event_head=data.get("event_head", "") or "",
            artifact_bytes=int(data.get("artifact_bytes") or 0),
            workbench=(
                WorkbenchBackup.from_dict(data["workbench"])
                if isinstance(data.get("workbench"), dict)
                else None
            ),
        )


def _paths_identical(left: str, right: str) -> bool:
    """Compare path aliases using resolved names and filesystem identity."""
    try:
        if Path(left).resolve() == Path(right).resolve():
            return True
        return os.path.samefile(left, right)
    except OSError:
        return False


def _validate_backup_paths(
    source_path: str, backup_path: str, manifest_path: str
) -> None:
    paths = (source_path, backup_path, manifest_path)
    labels = ("source", "backup", "manifest")
    for index, left in enumerate(paths):
        for other_index in range(index + 1, len(paths)):
            if _paths_identical(left, paths[other_index]):
                raise HarnessError(
                    f"{labels[index]} and {labels[other_index]} paths must differ"
                )
    if os.path.lexists(backup_path):
        raise HarnessError(f"refusing to overwrite existing backup {backup_path}")
    if os.path.lexists(manifest_path):
        raise HarnessError(f"refusing to overwrite existing manifest {manifest_path}")


def create_backup(source_path: str, backup_path: str, manifest_path: str) -> BackupManifest:
    if not source_path or not backup_path or not manifest_path:
        raise HarnessError("source, backup and manifest paths are required")
    _validate_backup_paths(source_path, backup_path, manifest_path)
    backup_dir = os.path.dirname(backup_path)
    if backup_dir and backup_dir != ".":
        os.makedirs(backup_dir, mode=0o700, exist_ok=True)
    if os.path.exists(backup_path):
        raise HarnessError(f"refusing to overwrite existing backup {backup_path}")
    if not os.path.isfile(source_path):
        raise HarnessError(f"backup source does not exist: {source_path}")
    try:
        # Open read-only: a missing or typo'd source must not quietly create an
        # empty database and back that up as success.
        source = sqlite3.connect(
            Path(source_path).absolute().as_uri() + "?mode=ro", uri=True
        )
        try:
            source.execute("VACUUM INTO ?", (backup_path,))
        finally:
            source.close()
    except sqlite3.Error as err:
        raise HarnessError(f"copy sqlite: {err}") from err
    digest, size = _file_digest(backup_path)
    counts, version = _inspect_database(backup_path)
    event_head = _event_head(backup_path)
    artifact_bytes = _artifact_bytes(backup_path)
    manifest = BackupManifest(
        source=os.path.normpath(source_path),
        backup=os.path.normpath(backup_path),
        created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        sha256=digest,
        size_bytes=size,
        schema_version=version,
        row_counts=counts,
        event_head=event_head,
        artifact_bytes=artifact_bytes,
    )
    _write_manifest(manifest_path, manifest)
    return manifest


def verify_backup_manifest(path: str) -> BackupManifest:
    try:
        data = json.loads(Path(path).read_text(encoding="utf-8"))
    except FileNotFoundError as err:
        raise HarnessError(f"read backup manifest: {err}") from err
    except ValueError as err:
        raise HarnessError(f"decode backup manifest: {err}") from err
    manifest = BackupManifest.from_dict(data)
    if not manifest.backup or not manifest.sha256 or manifest.size_bytes <= 0:
        raise HarnessError("backup manifest is incomplete")
    info = os.lstat(manifest.backup)
    import stat

    if not stat.S_ISREG(info.st_mode):
        raise HarnessError("backup is not a regular file")
    if info.st_size != manifest.size_bytes:
        raise HarnessError(
            f"backup size mismatch: manifest={manifest.size_bytes} actual={info.st_size}"
        )
    actual, _ = _file_digest(manifest.backup)
    if actual != manifest.sha256:
        raise HarnessError(
            f"backup sha256 mismatch: manifest={manifest.sha256} actual={actual}"
        )
    counts, version = _inspect_database(manifest.backup)
    if not manifest.row_counts:
        raise HarnessError("backup manifest has no row counts")
    for table, expected in manifest.row_counts.items():
        if counts.get(table) != expected:
            raise HarnessError(
                f"backup row count mismatch for {table}: manifest={expected} actual={counts.get(table)}"
            )
    if manifest.schema_version is not None and version is not None:
        if manifest.schema_version != version:
            raise HarnessError(
                f"backup schema version mismatch: manifest={manifest.schema_version} actual={version}"
            )
    if manifest.event_head and manifest.event_head != _event_head(manifest.backup):
        raise HarnessError("backup event head mismatch")
    if manifest.artifact_bytes != _artifact_bytes(manifest.backup):
        raise HarnessError("backup artifact byte mismatch")
    if manifest.workbench is not None:
        _verify_workbench(manifest.workbench)
    return manifest


def add_workbench_backup(manifest_path: str, source_dir: str, dest_dir: str) -> BackupManifest:
    try:
        data = json.loads(Path(manifest_path).read_text(encoding="utf-8"))
    except FileNotFoundError as err:
        raise HarnessError(f"read backup manifest: {err}") from err
    except ValueError as err:
        raise HarnessError(f"decode backup manifest: {err}") from err
    manifest = BackupManifest.from_dict(data)
    if not os.path.exists(source_dir):
        return manifest
    if not os.path.isdir(source_dir):
        raise HarnessError("workbench path is not a directory")
    source_abs = os.path.abspath(source_dir)
    dest_abs = os.path.abspath(dest_dir)
    rel = os.path.relpath(dest_abs, source_abs)
    if rel != ".." and not rel.startswith(".." + os.sep):
        raise HarnessError(
            "workbench backup destination must be outside the source directory"
        )
    os.makedirs(dest_dir, mode=0o700, exist_ok=True)
    section = WorkbenchBackup(source=os.path.normpath(source_dir), backup=os.path.normpath(dest_dir))
    for root, dirs, files in os.walk(source_dir, followlinks=False):
        for name in dirs:
            path = os.path.join(root, name)
            if os.path.islink(path):
                raise HarnessError(f"workbench sidecar contains a symlink: {path}")
        for name in files:
            path = os.path.join(root, name)
            if os.path.islink(path):
                raise HarnessError(f"workbench sidecar contains a symlink: {path}")
            rel_path = os.path.relpath(path, source_dir)
            if rel_path == ".." or rel_path.startswith(".." + os.sep):
                raise HarnessError(f"workbench sidecar path escapes its root: {path}")
            data_bytes = Path(path).read_bytes()
            target = os.path.join(dest_dir, rel_path)
            os.makedirs(os.path.dirname(target), mode=0o700, exist_ok=True)
            Path(target).write_bytes(data_bytes)
            digest, size = _file_digest(target)
            section.files.append(
                BackupFile(
                    path=Path(rel_path).as_posix(),
                    backup=os.path.normpath(target),
                    sha256=digest,
                    size_bytes=size,
                )
            )
            section.total_bytes += size
    section.files.sort(key=lambda item: item.path)
    section.file_count = len(section.files)
    manifest.workbench = section
    _write_manifest(manifest_path, manifest, overwrite_existing=True)
    return manifest


def _verify_workbench(section: WorkbenchBackup) -> None:
    total = 0
    for item in section.files:
        info = os.lstat(item.backup)
        import stat

        if not stat.S_ISREG(info.st_mode):
            raise HarnessError(
                f"workbench backup {item.path} is not a regular file"
            )
        if info.st_size != item.size_bytes:
            raise HarnessError(f"workbench backup size mismatch for {item.path}")
        digest, size = _file_digest(item.backup)
        if size != item.size_bytes or digest != item.sha256:
            raise HarnessError(f"workbench backup digest mismatch for {item.path}")
        total += size
    if len(section.files) != section.file_count or total != section.total_bytes:
        raise HarnessError("workbench backup manifest count or byte total mismatch")


def _inspect_database(path: str) -> tuple[dict[str, int], Optional[int]]:
    try:
        conn = sqlite3.connect(path)
    except sqlite3.Error as err:
        raise HarnessError(f"open backup: {err}") from err
    try:
        tables = [
            row[0]
            for row in conn.execute(
                "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name"
            ).fetchall()
        ]
        counts = {}
        for table in tables:
            escaped = table.replace('"', '""')
            counts[table] = int(
                # escaped internal table name
                conn.execute(f'SELECT COUNT(*) FROM "{escaped}"').fetchone()[0]  # nosec B608
            )
        row = conn.execute("SELECT version FROM schema_meta LIMIT 1").fetchone()
        version = int(row[0]) if row else None
        return counts, version
    except sqlite3.Error as err:
        raise HarnessError(f"inspect backup: {err}") from err
    finally:
        conn.close()


def _event_head(path: str) -> str:
    conn = sqlite3.connect(path)
    try:
        for table in ("run_journal", "events"):
            exists = conn.execute(
                "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", (table,)
            ).fetchone()[0]
            if exists:
                row = conn.execute(
                    # internal table name
                    f"SELECT hash FROM {table} ORDER BY seq DESC LIMIT 1"  # nosec B608
                ).fetchone()
                return row[0] if row else ""
        return ""
    except sqlite3.Error:
        return ""
    finally:
        conn.close()


def _artifact_bytes(path: str) -> int:
    conn = sqlite3.connect(path)
    try:
        exists = conn.execute(
            "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='artifact_blobs'"
        ).fetchone()[0]
        if not exists:
            return 0
        return int(conn.execute("SELECT COALESCE(SUM(size),0) FROM artifact_blobs").fetchone()[0])
    finally:
        conn.close()


def _file_digest(path: str) -> tuple[str, int]:
    hasher = hashlib.sha256()
    size = 0
    with open(path, "rb") as file:
        while True:
            chunk = file.read(1024 * 1024)
            if not chunk:
                break
            hasher.update(chunk)
            size += len(chunk)
    return hasher.hexdigest(), size


def _write_manifest(
    path: str, manifest: BackupManifest, *, overwrite_existing: bool = False
) -> None:
    parent = os.path.dirname(path)
    if parent and parent != ".":
        os.makedirs(parent, mode=0o700, exist_ok=True)
    data = json.dumps(manifest.to_dict(), indent=2, sort_keys=True) + "\n"
    flags = os.O_WRONLY | os.O_CREAT
    if overwrite_existing:
        # The sidecar update rewrites its own manifest. Truncate the old body
        # and refuse a symlink planted at the path.
        flags |= os.O_TRUNC | getattr(os, "O_NOFOLLOW", 0)
    else:
        flags |= os.O_EXCL
    fd = os.open(path, flags, 0o600)
    try:
        view = memoryview(data.encode("utf-8"))
        while view:
            written = os.write(fd, view)
            if written <= 0:
                raise HarnessError("write backup manifest: short write")
            view = view[written:]
    finally:
        os.close(fd)
