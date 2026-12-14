"""Run orchestration: single-writer store, kernel Runner, bounded queue, hints.

The manager owns the only writable ``V5Store`` and the one ``Runner`` of this
process. Every Run lifecycle operation goes through ``Runner.start_with_id``,
``Runner.resume`` and ``Run.cancel``; the API never calls ``V5Store.create``,
``append`` or ``finalize``. A process-wide lock keeps the single-writer lease
and the in-memory Run handles consistent with the sidecar index.
"""

from __future__ import annotations

import hashlib
import os
import re
import threading
import time
from pathlib import Path
from typing import Any, Optional

from red_harness.adapters.net import SystemResolver
from red_harness.core import HarnessError, Phase
from red_harness.kernel.config import Config as KernelConfig
from red_harness.kernel.runner import Runner
from red_harness.runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock
from red_harness.store import V5Store

from .compose import compose_spec, request_digest
from .errors import ApiError, capacity_exhausted, conflict, invalid_request, not_found
from .presets import Preset, PresetError, load_presets
from .settings import Settings
from .state import RunIndexEntry, SidecarStore, utc_now

_ID_RE = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$")
_MAX_HINT_BYTES = 4096


def _target_etag(target: dict[str, Any]) -> str:
    payload = "|".join(
        [
            str(target.get("id", "")),
            str(target.get("name", "")),
            ",".join(str(item) for item in target.get("addresses") or []),
            str(target.get("notes", "")),
            str(target.get("updated_at", "")),
        ]
    )
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()[:16]


class RunManager:
    """Owns the single-writer store and drives Runs through the kernel."""

    def __init__(self, settings: Settings, sidecar: SidecarStore) -> None:
        self.settings = settings
        self.sidecar = sidecar
        self._lock = threading.RLock()
        self._store: Optional[V5Store] = None
        self._runner: Optional[Runner] = None
        self._runs: dict[str, Any] = {}
        self._queued: list[dict[str, Any]] = []
        self._started = False
        self._stopping = False
        self._presets: dict[str, Preset] = {}
        self._fixtures: dict[str, list[Any]] = {}
        self._idempotency_inflight: dict[str, dict[str, str]] = {}
        self._reload_presets()

    # -- lifecycle ---------------------------------------------------------

    def start(self) -> None:
        with self._lock:
            if self._started:
                return
            self.settings.db_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            self.settings.db_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            try:
                store = V5Store.open_writer(self.settings.db_path)
            except HarnessError as err:
                raise ApiError(
                    409, "lease_held", f"cannot open writer lease: {err}"
                ) from err
            config = KernelConfig(
                store=store,
                clock=SystemClock(),
                ids=CryptoIDs(),
                secrets=OSSecrets(),
                workspace=OSWorkspace(),
                workspace_root=str(self.settings.workspace_root),
                max_sessions=self.settings.max_sessions,
                close_timeout=30.0,
                finalize_timeout=30.0,
                recovery_guard=lambda _state: True,
                resolver=SystemResolver(),
            )
            self._store = store
            self._runner = Runner.new(config)
            self._started = True
            self._restore_queue()

    def close(self) -> None:
        with self._lock:
            if not self._started or self._stopping:
                return
            self._stopping = True
            runner, store = self._runner, self._store
            self._runner = None
            self._store = None
            self._runs.clear()
            self._started = False
        try:
            if runner is not None:
                runner.close()
        finally:
            for key in list(self._fixtures):
                ref = self._fixtures.pop(key, None)
                if ref is not None:
                    try:
                        ref[0].stop()
                    except Exception:  # noqa: BLE001 - teardown is best effort
                        pass
            if store is not None:
                try:
                    store.close()
                except Exception:  # noqa: BLE001 - close is best effort
                    pass

    # -- presets -----------------------------------------------------------

    def _reload_presets(self) -> None:
        try:
            self._presets = load_presets(self.settings.presets_dir)
        except PresetError as err:
            raise ApiError(500, "preset_invalid", str(err)) from err

    def list_presets(self) -> list[dict[str, Any]]:
        return [self._presets[key].public_dict() for key in sorted(self._presets)]

    def get_preset(self, preset_id: str) -> Preset:
        preset = self._presets.get(preset_id)
        if preset is None:
            raise not_found(f"preset {preset_id}")
        return preset

    # -- targets -----------------------------------------------------------

    def list_targets(self) -> list[dict[str, Any]]:
        return self.sidecar.list_targets()

    def get_target(self, target_id: str) -> dict[str, Any]:
        target = self.sidecar.get_target(target_id)
        if target is None:
            raise not_found(f"target {target_id}")
        return target

    def create_target(self, payload: dict[str, Any]) -> dict[str, Any]:
        target_id = str(payload.get("id") or "").strip()
        if not target_id:
            target_id = "ext-" + hashlib.sha256(
                f"{payload['name']}|{','.join(payload['addresses'])}".encode()
            ).hexdigest()[:10]
        if not _ID_RE.match(target_id):
            raise invalid_request("target id is outside the allowed identifier format")
        if self.sidecar.get_target(target_id) is not None:
            raise conflict("already_exists", f"target {target_id} already exists")
        target = {
            "id": target_id,
            "name": str(payload["name"]).strip(),
            "addresses": [str(item).strip() for item in payload["addresses"] if str(item).strip()],
            "notes": str(payload.get("notes") or "").strip(),
            "created_at": utc_now(),
            "updated_at": utc_now(),
        }
        if not target["addresses"]:
            raise invalid_request("target requires at least one address")
        target["etag"] = _target_etag(target)
        self.sidecar.put_target(target)
        return target

    def patch_target(self, target_id: str, changes: dict[str, Any], etag: str) -> dict[str, Any]:
        target = self.get_target(target_id)
        if etag and target.get("etag") and etag != target["etag"]:
            raise conflict("etag_mismatch", "target changed since it was read")
        for key in ("name", "addresses", "notes"):
            if key in changes and changes[key] is not None:
                target[key] = changes[key]
        target["etag"] = _target_etag(target)
        target["updated_at"] = utc_now()
        self.sidecar.put_target(target)
        return target

    def delete_target(self, target_id: str) -> None:
        self.get_target(target_id)
        if self.sidecar.target_references(target_id) > 0:
            raise conflict("target_referenced", "target is referenced by existing runs")
        self.sidecar.delete_target(target_id)

    # -- runs --------------------------------------------------------------

    def _admit_target(self, preset: Preset, target: dict[str, Any]) -> None:
        addresses = [str(item).strip() for item in target.get("addresses") or [] if str(item).strip()]
        if not addresses:
            raise invalid_request("target requires at least one address")
        if preset.kind == "scripted":
            from .scripted import loopback_address

            try:
                loopback_address(addresses[0])
            except HarnessError as err:
                raise invalid_request(str(err)) from err

    def start_run(
        self,
        *,
        preset_id: str,
        target_id: str,
        task_id: str,
        objective: str,
        accept_pattern: str,
        policy_overrides: dict[str, Any],
        idempotency_key: str,
        actor: str = "local",
        remote_addr: str = "",
    ) -> dict[str, Any]:
        preset = self.get_preset(preset_id)
        target = self.get_target(target_id)
        self._admit_target(preset, target)
        task_id = self._task_id(task_id, objective)
        digest = request_digest(
            {
                "preset_id": preset_id,
                "target_id": target_id,
                "task_id": task_id,
                "objective": objective,
                "accept_pattern": accept_pattern,
                "policy_overrides": {
                    key: value for key, value in policy_overrides.items() if value is not None
                },
            }
        )
        with self._lock:
            if idempotency_key:
                existing = self.sidecar.lookup_idempotency(idempotency_key)
                if existing is not None:
                    if existing.get("request_digest") != digest:
                        raise conflict(
                            "idempotency_conflict",
                            "idempotency_key was already used with a different request",
                        )
                    run_id = str(existing.get("run_id") or "")
                    meta = self.sidecar.get_run_index(run_id)
                    return {
                        "run_id": run_id,
                        "phase": self._phase_for(run_id, meta),
                        "stream_url": f"/api/runs/{run_id}/stream",
                        "reused": True,
                    }
            if idempotency_key:
                in_flight = self._idempotency_inflight.get(idempotency_key)
                if in_flight is not None:
                    if in_flight["digest"] != digest:
                        raise conflict(
                            "idempotency_conflict",
                            "idempotency_key was already used with a different request",
                        )
                    return {
                        "run_id": in_flight["run_id"],
                        "phase": "queued",
                        "stream_url": f"/api/runs/{in_flight['run_id']}/stream",
                        "reused": True,
                    }
            if self._stopping or not self._started or self._runner is None:
                raise ApiError(503, "shutting_down", "service is shutting down")
            run_id = "run-" + hashlib.sha256(
                f"{time.time_ns()}-{os.urandom(8).hex()}".encode()
            ).hexdigest()[:24]
            if idempotency_key:
                # Reserve the key before any launch work so a concurrent
                # duplicate waits for this Run instead of launching a second.
                self._idempotency_inflight[idempotency_key] = {
                    "run_id": run_id,
                    "digest": digest,
                }
            try:
                return self._start_run_locked(
                    run_id=run_id,
                    digest=digest,
                    preset=preset,
                    target=target,
                    preset_id=preset_id,
                    target_id=target_id,
                    task_id=task_id,
                    objective=objective,
                    accept_pattern=accept_pattern,
                    policy_overrides=policy_overrides,
                    idempotency_key=idempotency_key,
                    actor=actor,
                    remote_addr=remote_addr,
                )
            finally:
                if idempotency_key:
                    self._idempotency_inflight.pop(idempotency_key, None)

    def _start_run_locked(
        self,
        *,
        run_id: str,
        digest: str,
        preset: Preset,
        target: dict[str, Any],
        preset_id: str,
        target_id: str,
        task_id: str,
        objective: str,
        accept_pattern: str,
        policy_overrides: dict[str, Any],
        idempotency_key: str,
        actor: str,
        remote_addr: str,
    ) -> dict[str, Any]:
        entry = RunIndexEntry(
            run_id=run_id,
            preset_id=preset_id,
            target_id=target_id,
            actor=actor,
            idempotency_key=idempotency_key,
            request_digest=digest,
            status="queued",
            queued_at=utc_now(),
            task_id=task_id,
            objective=objective,
            accept_pattern=accept_pattern,
            target_addresses=list(target.get("addresses") or []),
            target_name=str(target.get("name") or ""),
            policy_overrides={
                key: value for key, value in policy_overrides.items() if value is not None
            },
        )
        queued = (
            self._active_count_locked() >= max(1, self.settings.max_sessions // 2)
            or bool(self._queued)
        )
        if queued:
            if len(self._queued) >= self.settings.max_queued:
                raise capacity_exhausted()
            self.sidecar.put_run_index(entry)
            self._queued.append(entry.to_dict())
            self.sidecar.enqueue(entry.to_dict())
            # A slot may have freed up since the queue was last checked.
            self._drain_queue_locked()
            current = self.sidecar.get_run_index(run_id)
            phase = (
                "running"
                if current is not None and current.status == "running"
                else "queued"
            )
        else:
            entry.status = "running"
            self.sidecar.put_run_index(entry)
            try:
                self._launch_locked(entry, preset, target)
            except HarnessError as err:
                self._fail_launch_locked(entry, str(err))
                raise invalid_request(str(err)) from err
            except BaseException:
                self._fail_launch_locked(entry, "launch failed")
                raise
            phase = "running"
        if idempotency_key and phase != "queued":
            self.sidecar.remember_idempotency(
                idempotency_key, {"run_id": run_id, "request_digest": digest}
            )
        self.sidecar.append_audit(
            actor=actor,
            action="run.start",
            target=run_id,
            outcome=phase,
            detail=f"preset={preset_id} target={target_id}",
            remote_addr=remote_addr,
        )
        return {
            "run_id": run_id,
            "phase": phase,
            "stream_url": f"/api/runs/{run_id}/stream",
            "reused": False,
        }

    def _fail_launch_locked(self, entry: RunIndexEntry, error: str) -> None:
        failed = RunIndexEntry(
            **{**entry.to_dict(), "status": "failed", "error": error}
        )
        self.sidecar.put_run_index(failed)
        self.sidecar.append_audit(
            actor=entry.actor,
            action="run.start",
            target=entry.run_id,
            outcome="failed",
            detail=error[:300],
        )

    def _task_id(self, task_id: str, objective: str) -> str:
        cleaned = (task_id or "").strip()
        if cleaned:
            if not _ID_RE.match(cleaned):
                raise invalid_request(
                    "task.id may only contain letters, digits, '.', '_' and '-'"
                )
            return cleaned
        return "task-" + hashlib.sha256(objective.encode("utf-8")).hexdigest()[:12]

    def _phase_for(self, run_id: str, meta: Optional[RunIndexEntry]) -> str:
        if meta is not None and meta.status == "queued":
            return "queued"
        if self.settings.db_path.exists():
            try:
                with V5Store.open_reader(self.settings.db_path) as store:
                    return store.state(run_id).phase
            except (HarnessError, OSError):
                return meta.status if meta is not None else "queued"
        return meta.status if meta is not None else "queued"

    def _active_count_locked(self) -> int:
        count = 0
        for run in list(self._runs.values()):
            if not run.done.is_set():
                count += 1
        return count

    def _launch_locked(
        self, entry: RunIndexEntry, preset: Preset, target: dict[str, Any]
    ) -> None:
        if self._runner is None:
            raise ApiError(503, "shutting_down", "service is shutting down")
        spec, _effective = compose_spec(
            preset=preset,
            target={
                "id": entry.target_id,
                "addresses": list(entry.target_addresses),
                "name": entry.target_name,
            },
            task_id=entry.task_id,
            objective=entry.objective,
            accept_pattern=entry.accept_pattern,
            policy_overrides=dict(entry.policy_overrides),
            settings=self.settings,
            run_id=entry.run_id,
        )
        spec.validate()
        self._ensure_scripted_fixture(preset, entry)
        try:
            run = self._runner.start_with_id(spec, entry.run_id)
        except BaseException:
            self._release_fixture(entry.run_id, entry)
            raise
        self._runs[entry.run_id] = run
        entry.status = "running"
        self.sidecar.put_run_index(entry)
        threading.Thread(
            target=self._watch_run,
            args=(run, entry.run_id),
            name=f"saas-watch-{entry.run_id}",
            daemon=True,
        ).start()

    def _ensure_scripted_fixture(self, preset: Preset, entry: RunIndexEntry) -> None:
        # Scripted presets talk to a loopback HTTP fixture owned by the kernel
        # process. Start one per port, refcounted by Runs that need it.
        if preset.kind != "scripted":
            return
        from .scripted import ScriptedFixture

        address = (entry.target_addresses or [""])[0]
        key = address
        with self._lock:
            ref = self._fixtures.get(key)
            if ref is None:
                fixture = ScriptedFixture(address)
                fixture.start()
                self._fixtures[key] = [fixture, 1]
            else:
                ref[1] += 1

    def _release_fixture(self, run_id: str, meta: Optional[RunIndexEntry]) -> None:
        if meta is None:
            return
        preset = self._presets.get(meta.preset_id)
        if preset is None or preset.kind != "scripted":
            return
        address = (meta.target_addresses or [""])[0]
        with self._lock:
            ref = self._fixtures.get(address)
            if ref is None:
                return
            ref[1] -= 1
            if ref[1] <= 0:
                self._fixtures.pop(address, None)
                try:
                    ref[0].stop()
                except Exception:  # noqa: BLE001 - teardown is best effort
                    pass

    def _watch_run(self, run: Any, run_id: str) -> None:
        try:
            result = run.wait()
            status = "terminal"
            error = getattr(result, "error", "") or ""
        except BaseException as err:  # noqa: BLE001 - observer thread
            status = "terminal"
            error = str(err)
        with self._lock:
            self._runs.pop(run_id, None)
            meta = self.sidecar.get_run_index(run_id)
            if meta is not None:
                meta.status = status
                meta.error = error
                self.sidecar.put_run_index(meta)
            self._release_fixture(run_id, meta)
            self._drain_queue_locked()

    def _restore_queue(self) -> None:
        """Reconcile any persisted queue from a previous process."""
        with self._lock:
            self._queued = []
            for item in self.sidecar.queue_entries():
                run_id = str(item.get("run_id") or "")
                if run_id:
                    self._queued.append(item)
            self._drain_queue_locked()

    def _drain_queue_locked(self) -> None:
        if not self._started or self._runner is None or self._stopping:
            return
        max_active = max(1, self.settings.max_sessions // 2)
        while self._queued and self._active_count_locked() < max_active:
            item = self._queued[0]
            run_id = str(item.get("run_id") or "")
            meta = self.sidecar.get_run_index(run_id)
            if meta is None:
                self._queued.pop(0)
                self.sidecar.pop_queue_head()
                continue
            preset = self._presets.get(meta.preset_id)
            target = self.sidecar.get_target(meta.target_id)
            if preset is None or target is None:
                self._queued.pop(0)
                self.sidecar.pop_queue_head()
                meta.status = "failed"
                meta.error = "preset or target no longer exists"
                self.sidecar.put_run_index(meta)
                continue
            try:
                self._launch_locked(meta, preset, target)
            except Exception as err:  # noqa: BLE001 - next run may still start
                self._queued.pop(0)
                self.sidecar.pop_queue_head()
                meta.status = "failed"
                meta.error = str(err)
                self.sidecar.put_run_index(meta)
                continue
            self._queued.pop(0)
            self.sidecar.pop_queue_head()

    def cancel_run(self, run_id: str, reason: str = "") -> dict[str, Any]:
        with self._lock:
            run = self._runs.get(run_id)
            if run is None:
                meta = self.sidecar.get_run_index(run_id)
                if meta is not None and meta.status == "queued":
                    self._queued = [
                        item for item in self._queued if item.get("run_id") != run_id
                    ]
                    self.sidecar.dequeue(run_id)
                    meta.status = "cancelled"
                    meta.error = reason or "cancelled by operator"
                    self.sidecar.put_run_index(meta)
                    self.sidecar.append_audit(
                        actor="local",
                        action="run.cancel",
                        target=run_id,
                        outcome="cancelled",
                        detail="queued run removed",
                    )
                    return {"run_id": run_id, "phase": "terminal", "queued": True}
                raise conflict("run_not_live", "run is not live in this process")
            run.cancel()
        self.sidecar.append_audit(
            actor="local",
            action="run.cancel",
            target=run_id,
            outcome="accepted",
            detail=reason,
        )
        return {"run_id": run_id, "phase": "cancelling", "queued": False}

    def resume_run(
        self, run_id: str, idempotency_key: str = "", actor: str = "local"
    ) -> dict[str, Any]:
        with self._lock:
            if self._runner is None or self._stopping:
                raise ApiError(503, "shutting_down", "service is shutting down")
            meta = self.sidecar.get_run_index(run_id)
            if meta is None:
                raise not_found(f"run {run_id}")
            if run_id in self._runs:
                raise conflict("run_already_live", "run is already active")
            preset = self._presets.get(meta.preset_id)
            target = self.sidecar.get_target(meta.target_id)
            if preset is None or target is None:
                raise conflict(
                    "binding_missing",
                    "the run's preset or target no longer exists",
                )
            spec, _effective = compose_spec(
                preset=preset,
                target={
                    "id": meta.target_id,
                    "addresses": list(meta.target_addresses),
                    "name": meta.target_name,
                },
                task_id=meta.task_id,
                objective=meta.objective,
                accept_pattern=meta.accept_pattern,
                policy_overrides=dict(meta.policy_overrides),
                settings=self.settings,
                run_id=run_id,
            )
            self._ensure_scripted_fixture(preset, meta)
            try:
                run = self._runner.resume(run_id, spec)
            except HarnessError as err:
                self._release_fixture(run_id, meta)
                raise conflict("resume_refused", str(err)) from err
            self._runs[run_id] = run
            meta.status = "running"
            meta.error = ""
            self.sidecar.put_run_index(meta)
            threading.Thread(
                target=self._watch_run,
                args=(run, run_id),
                name=f"saas-watch-{run_id}",
                daemon=True,
            ).start()
        self.sidecar.append_audit(
            actor=actor,
            action="run.resume",
            target=run_id,
            outcome="requested",
            detail=f"idempotency={idempotency_key}" if idempotency_key else "",
        )
        return {"run_id": run_id, "phase": "running"}

    def inject_hint(self, run_id: str, text: str, actor: str = "local") -> dict[str, Any]:
        cleaned = text.strip()
        if not cleaned:
            raise invalid_request("hint text is empty")
        if len(cleaned.encode("utf-8")) > _MAX_HINT_BYTES:
            raise invalid_request("hint text exceeds 4096 bytes")
        with self._lock:
            meta = self.sidecar.get_run_index(run_id)
            if meta is None:
                raise not_found(f"run {run_id}")
            preset = self._presets.get(meta.preset_id)
            if preset is None:
                raise conflict("binding_missing", "preset no longer exists")
            hint_file = str(
                ((preset.config.get("policy") or {}).get("hint_file")) or ""
            ).strip()
            if not hint_file:
                raise conflict(
                    "hint_unavailable",
                    "this preset does not declare a hint_file",
                )
            if not self._is_live(run_id, meta):
                raise conflict("run_not_live", "run is not live in this process")
            path = self._hint_path(run_id, hint_file)
            path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            tmp = path.with_name(path.name + f".{os.getpid()}.tmp")
            tmp.write_text(cleaned, encoding="utf-8")
            os.chmod(tmp, 0o600)
            os.replace(tmp, path)
        self.sidecar.append_audit(
            actor=actor,
            action="run.hint",
            target=run_id,
            outcome="written",
            detail=f"{len(cleaned.encode('utf-8'))} bytes",
        )
        return {"run_id": run_id, "written": True}

    def _hint_path(self, run_id: str, hint_file: str) -> Path:
        clean = os.path.normpath(hint_file)
        if (
            os.path.isabs(clean)
            or clean in (".", "..")
            or clean.startswith(".." + os.sep)
        ):
            raise invalid_request("preset hint_file escapes the run directory")
        root = Path(self.settings.workspace_root).resolve() / run_id
        target = (root / clean).resolve()
        if root != target and root not in target.parents:
            raise invalid_request("preset hint_file escapes the run directory")
        return target

    def _is_live(self, run_id: str, meta: RunIndexEntry) -> bool:
        if run_id in self._runs:
            return True
        if meta.status == "queued":
            return True
        if self.settings.db_path.exists():
            try:
                with V5Store.open_reader(self.settings.db_path) as store:
                    return store.state(run_id).phase != Phase.TERMINAL
            except (HarnessError, OSError):
                return False
        return False

    def audit(self, limit: int = 200) -> list[dict[str, Any]]:
        return self.sidecar.list_audit(limit)

    def capacity(self) -> dict[str, Any]:
        with self._lock:
            return {
                "max_sessions": self.settings.max_sessions,
                "max_runs": max(1, self.settings.max_sessions // 2),
                "max_queued": self.settings.max_queued,
                "active": self._active_count_locked(),
                "queued": len(self._queued),
            }
