"""Sidecar control-plane metadata: targets, run index and operator audit.

The canonical audit truth stays the per-Run SQLite journal. This sidecar only
holds control-plane metadata the journal does not know about: external targets,
which preset/target/actor created a Run, the bounded queue and the operator
audit chain. It is guarded by a process lock and written atomically
(temp + fsync + rename), never by the kernel.
"""

from __future__ import annotations

import hashlib
import json
import os
import tempfile
import threading
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Optional


def utc_now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _atomic_write(path: Path, data: bytes, mode: int = 0o600) -> None:
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    fd, tmp_name = tempfile.mkstemp(prefix=path.name + ".", dir=str(path.parent))
    try:
        os.fchmod(fd, mode)
        with os.fdopen(fd, "wb") as handle:
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(tmp_name, path)
        try:
            dir_fd = os.open(str(path.parent), os.O_RDONLY)
        except OSError:
            return
        try:
            os.fsync(dir_fd)
        finally:
            os.close(dir_fd)
    except BaseException:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise


def append_audit_record(
    prev_hash: str,
    actor: str,
    action: str,
    target: str,
    outcome: str,
    detail: str = "",
    remote_addr: str = "",
) -> dict[str, Any]:
    body = {
        "actor": actor,
        "action": action,
        "target": target,
        "outcome": outcome,
        "detail": detail,
        "remote_addr": remote_addr,
        "at": utc_now(),
        "prev_hash": prev_hash,
    }
    digest = hashlib.sha256(
        json.dumps(body, sort_keys=True, separators=(",", ":")).encode("utf-8")
    ).hexdigest()
    body["hash"] = digest
    return body


@dataclass
class RunIndexEntry:
    run_id: str
    preset_id: str = ""
    target_id: str = ""
    actor: str = "local"
    idempotency_key: str = ""
    request_digest: str = ""
    status: str = "running"
    created_at: str = field(default_factory=utc_now)
    queued_at: str = ""
    task_id: str = ""
    objective: str = ""
    accept_pattern: str = ""
    target_addresses: list[str] = field(default_factory=list)
    target_name: str = ""
    policy_overrides: dict[str, Any] = field(default_factory=dict)
    error: str = ""

    def to_dict(self) -> dict[str, Any]:
        return {
            "run_id": self.run_id,
            "preset_id": self.preset_id,
            "target_id": self.target_id,
            "actor": self.actor,
            "idempotency_key": self.idempotency_key,
            "request_digest": self.request_digest,
            "status": self.status,
            "created_at": self.created_at,
            "queued_at": self.queued_at,
            "task_id": self.task_id,
            "objective": self.objective,
            "accept_pattern": self.accept_pattern,
            "target_addresses": list(self.target_addresses),
            "target_name": self.target_name,
            "policy_overrides": dict(self.policy_overrides),
            "error": self.error,
        }


class SidecarStore:
    """Atomic JSON sidecar: targets, run index, audit and queue."""

    def __init__(self, path: Path) -> None:
        self.path = path
        self._lock = threading.RLock()
        self._data: dict[str, Any] = {
            "version": 1,
            "seeded": False,
            "targets": {},
            "run_index": {},
            "audit": [],
            "queue": [],
            "idempotency": {},
        }
        self._load()

    def _load(self) -> None:
        if not self.path.exists():
            return
        try:
            raw = json.loads(self.path.read_text(encoding="utf-8"))
        except (OSError, ValueError) as err:
            raise ValueError(f"control-plane state is unreadable: {err}") from err
        if not isinstance(raw, dict) or raw.get("version") != 1:
            raise ValueError("control-plane state has an unsupported format")
        for key in ("targets", "run_index", "idempotency"):
            value = raw.get(key)
            if not isinstance(value, dict):
                raise ValueError(f"control-plane state {key!r} is invalid")
            self._data[key] = value
        for key in ("audit", "queue"):
            value = raw.get(key)
            if not isinstance(value, list):
                raise ValueError(f"control-plane state {key!r} is invalid")
            self._data[key] = value
        self._data["seeded"] = bool(raw.get("seeded", False))

    def _save(self) -> None:
        payload = json.dumps(self._data, indent=2, sort_keys=True).encode("utf-8") + b"\n"
        _atomic_write(self.path, payload)

    # -- seeding -----------------------------------------------------------
    def is_seeded(self) -> bool:
        with self._lock:
            return bool(self._data.get("seeded"))

    def mark_seeded(self) -> None:
        with self._lock:
            self._data["seeded"] = True
            self._save()

    # -- targets -----------------------------------------------------------
    def list_targets(self) -> list[dict[str, Any]]:
        with self._lock:
            return [
                dict(value)
                for value in sorted(
                    self._data["targets"].values(), key=lambda item: item["id"]
                )
            ]

    def get_target(self, target_id: str) -> Optional[dict[str, Any]]:
        with self._lock:
            value = self._data["targets"].get(target_id)
            return dict(value) if value is not None else None

    def put_target(self, target: dict[str, Any]) -> dict[str, Any]:
        with self._lock:
            self._data["targets"][target["id"]] = dict(target)
            self._save()
            return dict(target)

    def delete_target(self, target_id: str) -> bool:
        with self._lock:
            if target_id not in self._data["targets"]:
                return False
            del self._data["targets"][target_id]
            self._save()
            return True

    def target_references(self, target_id: str) -> int:
        with self._lock:
            return sum(
                1
                for entry in self._data["run_index"].values()
                if entry.get("target_id") == target_id
            )

    # -- run index / idempotency -------------------------------------------
    def get_run_index(self, run_id: str) -> Optional[RunIndexEntry]:
        with self._lock:
            value = self._data["run_index"].get(run_id)
            if not isinstance(value, dict):
                return None
            return RunIndexEntry(**value)

    def list_run_index(self) -> list[dict[str, Any]]:
        with self._lock:
            return [dict(value) for value in self._data["run_index"].values()]

    def put_run_index(self, entry: RunIndexEntry) -> None:
        with self._lock:
            self._data["run_index"][entry.run_id] = entry.to_dict()
            self._save()

    def lookup_idempotency(self, key: str) -> Optional[dict[str, Any]]:
        if not key:
            return None
        with self._lock:
            value = self._data["idempotency"].get(key)
            return dict(value) if isinstance(value, dict) else None

    def remember_idempotency(self, key: str, value: dict[str, Any]) -> None:
        if not key:
            return
        with self._lock:
            self._data["idempotency"][key] = dict(value)
            self._save()

    # -- queue -------------------------------------------------------------
    def queue_entries(self) -> list[dict[str, Any]]:
        with self._lock:
            return [dict(entry) for entry in self._data["queue"]]

    def enqueue(self, entry: dict[str, Any]) -> None:
        with self._lock:
            self._data["queue"].append(dict(entry))
            self._save()

    def dequeue(self, run_id: str) -> Optional[dict[str, Any]]:
        with self._lock:
            for index, entry in enumerate(self._data["queue"]):
                if entry.get("run_id") == run_id:
                    removed = self._data["queue"].pop(index)
                    self._save()
                    return dict(removed)
            return None

    def pop_queue_head(self) -> Optional[dict[str, Any]]:
        with self._lock:
            if not self._data["queue"]:
                return None
            removed = self._data["queue"].pop(0)
            self._save()
            return dict(removed)

    def queue_size(self) -> int:
        with self._lock:
            return len(self._data["queue"])

    # -- operator audit ----------------------------------------------------
    def append_audit(
        self,
        *,
        actor: str,
        action: str,
        target: str,
        outcome: str,
        detail: str = "",
        remote_addr: str = "",
    ) -> dict[str, Any]:
        with self._lock:
            prev = self._data["audit"][-1]["hash"] if self._data["audit"] else "0" * 64
            record = append_audit_record(
                prev, actor, action, target, outcome, detail, remote_addr
            )
            record["seq"] = len(self._data["audit"]) + 1
            self._data["audit"].append(record)
            self._save()
            return dict(record)

    def list_audit(self, limit: int = 200) -> list[dict[str, Any]]:
        with self._lock:
            return [dict(item) for item in self._data["audit"][-limit:]]
