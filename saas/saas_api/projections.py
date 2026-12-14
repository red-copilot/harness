"""Read-only projections over the canonical journal store.

Every function opens its own read-only ``V5Store`` connection for the duration
of one request. Nothing here writes a journal record; mutations belong to the
``RunManager`` and go through ``kernel.Runner``.
"""

from __future__ import annotations

import hashlib
import sqlite3
from datetime import datetime, timezone
from typing import Any, Optional

from red_harness import __version__
from red_harness.core import HarnessError, NotFound, dataclass_dict
from red_harness.explain import explain
from red_harness.pathview import build_path
from red_harness.report import RunRecord, build_input, json_bytes, markdown
from red_harness.review import review_run
from red_harness.store import V5Store

from .errors import ApiError
from .settings import Settings
from .state import RunIndexEntry, SidecarStore, utc_now

_READABLE_MEDIA = {
    "application/json": "application/json",
    "application/x-ndjson": "application/x-ndjson",
    "text/plain": "text/plain; charset=utf-8",
    "text/html": "text/html; charset=utf-8",
    "text/markdown": "text/markdown; charset=utf-8",
    "image/png": "image/png",
    "image/jpeg": "image/jpeg",
    "image/gif": "image/gif",
    "image/svg+xml": "image/svg+xml",
    "application/pdf": "application/pdf",
    "application/octet-stream": "application/octet-stream",
}


def _iso(value: Any) -> str:
    if isinstance(value, datetime):
        if value.tzinfo is None:
            value = value.replace(tzinfo=timezone.utc)
        return value.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return str(value or "")


def _verdict_dict(verdict: Any) -> Optional[dict[str, Any]]:
    if verdict is None:
        return None
    out: dict[str, Any] = {
        "authority": str(getattr(verdict, "authority", "") or ""),
        "success": bool(getattr(verdict, "success", False)),
        "level": int(getattr(verdict, "level", 0) or 0),
        "score": float(getattr(verdict, "score", 0.0) or 0.0),
    }
    complete = getattr(verdict, "complete", None)
    if complete is not None:
        out["complete"] = bool(complete)
    for key in ("progress", "message"):
        value = getattr(verdict, key, "") or ""
        if value:
            out[key] = value
    claims = getattr(verdict, "claims", None) or []
    if claims:
        out["claims"] = [dataclass_dict(claim) for claim in claims]
    evidence = getattr(verdict, "evidence", None)
    if evidence not in (None, "", b""):
        out["evidence"] = evidence
    return out


def _state_dict(state: Any) -> dict[str, Any]:
    usage = state.usage
    return {
        "run_id": state.run_id,
        "phase": state.phase,
        "outcome": state.outcome,
        "head_seq": int(state.head_seq),
        "head_hash": state.head_hash,
        "board_revision": int(state.board_revision),
        "goal_candidate": bool(state.goal_candidate),
        "non_growth_rounds": int(state.non_growth_rounds),
        "reason_failures": int(state.reason_failures),
        "stagnated": bool(state.stagnated),
        "started_at": _iso(state.started_at) if state.started_at else "",
        "finished_at": _iso(state.finished_at) if state.finished_at else "",
        "error": state.error,
        "usage": {
            "input_tokens": usage.input_tokens,
            "output_tokens": usage.output_tokens,
            "total_tokens": usage.total_tokens,
            "model_calls": usage.model_calls,
            "tool_calls": usage.tool_calls,
            "cost_usd": usage.cost_usd,
        },
    }


def _graph_from_board(board: Any, max_nodes: int = 1000) -> dict[str, Any]:
    nodes = list(board.nodes)
    truncated = False
    if len(nodes) > max_nodes:
        nodes = nodes[:max_nodes]
        truncated = True
    ids = {node.id for node in nodes}
    edges = [
        edge
        for edge in board.edges
        if edge.from_id in ids and edge.to_id in ids
    ]
    goals = [node for node in board.nodes if node.kind == "goal"]
    goals_met_count = sum(1 for node in goals if node.state == "met")
    return {
        "run_id": board.run_id,
        "revision": board.revision,
        "nodes": [dataclass_dict(node) for node in nodes],
        "edges": [dataclass_dict(edge) for edge in edges],
        "goals_met": board.goals_met(),
        "goals_total": len(goals),
        "goals_proven": goals_met_count,
        "truncated": truncated,
    }


def _board_dict(board: Any) -> dict[str, Any]:
    return {
        "run_id": board.run_id,
        "revision": board.revision,
        "claims": [dataclass_dict(item) for item in board.claims],
        "intents": [dataclass_dict(item) for item in board.intents],
        "attempts": [dataclass_dict(item) for item in board.attempts],
        "observations": [dataclass_dict(item) for item in board.observations],
        "artifacts": [dataclass_dict(item) for item in board.artifacts],
        "nodes": [dataclass_dict(item) for item in board.nodes],
        "edges": [dataclass_dict(item) for item in board.edges],
    }


def _manifest_summary(manifest: Any) -> dict[str, Any]:
    descriptor = manifest.canonical_dict()
    return {
        "run_id": manifest.run_id,
        "schema_version": manifest.schema_version,
        "task": descriptor.get("task", {}),
        "target": descriptor.get("target", {}),
        "policy": descriptor.get("policy", {}),
        "scope": descriptor.get("scope"),
        "verifier": descriptor.get("verifier", {}),
        "reasoner_id": (descriptor.get("reasoner") or {}).get("id", ""),
        "executor_id": (descriptor.get("executor") or {}).get("id", ""),
        "created_at": descriptor.get("created_at", ""),
        "manifest_digest": manifest.digest(),
    }


def _counts(board: Any) -> dict[str, Any]:
    goals = [node for node in board.nodes if node.kind == "goal"]
    findings = [claim for claim in board.claims if claim.kind in ("finding", "negative")]
    return {
        "claims": len(board.claims),
        "intents": len(board.intents),
        "attempts": len(board.attempts),
        "observations": len(board.observations),
        "artifacts": len(board.artifacts),
        "nodes": len(board.nodes),
        "edges": len(board.edges),
        "findings": len(findings),
        "goals_total": len(goals),
        "goals_met": sum(1 for node in goals if node.state == "met"),
    }


def _sidecar_fields(meta: Optional[RunIndexEntry]) -> dict[str, Any]:
    if meta is None:
        return {}
    return {
        "preset_id": meta.preset_id,
        "target_name": meta.target_name,
        "actor": meta.actor,
        "index_status": meta.status,
    }


class Projections:
    """Read-only API projections bound to one settings object."""

    def __init__(self, settings: Settings, sidecar: SidecarStore) -> None:
        self.settings = settings
        self.sidecar = sidecar

    def _open(self, snapshot: bool = True) -> V5Store:
        # A read request issues several SELECTs (state, then the rm_* board
        # tables). Under autocommit each SELECT would take its own snapshot, so
        # a concurrent writer commit could land between them and expose a
        # dangling edge or mismatched revision. A read transaction gives every
        # projection one consistent committed snapshot.
        if not self.settings.db_path.exists():
            raise ApiError(503, "store_unavailable", "journal database does not exist")
        try:
            return V5Store.open_reader(self.settings.db_path, snapshot=snapshot)
        except (HarnessError, sqlite3.Error, OSError) as err:
            raise ApiError(503, "store_unavailable", f"journal database is unreadable: {err}") from err

    def health(self) -> dict[str, Any]:
        schema = 0
        lease_held = False
        try:
            with self._open() as store:
                schema = store.schema_version()
            lease_held = self.settings.db_path.with_name(
                self.settings.db_path.name + ".lock"
            ).exists()
        except ApiError:
            pass
        return {
            "status": "ok",
            "version": __version__,
            "mode": "control",
            "schema": schema,
            "db": str(self.settings.db_path),
            "lease": {"held": lease_held},
            "time": utc_now(),
        }

    def list_runs(
        self,
        *,
        limit: int = 50,
        phase: str = "",
        outcome: str = "",
        target_id: str = "",
        q: str = "",
    ) -> list[dict[str, Any]]:
        limit = max(1, min(limit, 200))
        rows: list[dict[str, Any]] = []
        if self.settings.db_path.exists():
            try:
                with self._open() as store:
                    for raw in store.list_runs(max(limit * 2, 200)):
                        rows.append(self._summary_from_row(store, raw))
            except ApiError:
                rows = []
        seen = {row["run_id"] for row in rows}
        for entry in self.sidecar.list_run_index():
            if entry.get("run_id") in seen:
                continue
            rows.append(self._queued_summary(entry))
        if phase:
            rows = [row for row in rows if row.get("phase") == phase]
        if outcome:
            rows = [row for row in rows if row.get("outcome") == outcome]
        if target_id:
            rows = [row for row in rows if row.get("target_id") == target_id]
        if q:
            needle = q.lower()
            rows = [
                row
                for row in rows
                if needle in str(row.get("run_id", "")).lower()
                or needle in str(row.get("task_id", "")).lower()
                or needle in str(row.get("target_id", "")).lower()
                or needle in str(row.get("objective", "")).lower()
            ]
        rows.sort(key=lambda item: str(item.get("created_at", "")), reverse=True)
        return rows[:limit]

    def _summary_from_row(self, store: V5Store, row: dict[str, Any]) -> dict[str, Any]:
        run_id = row["run_id"]
        try:
            board = store.board(run_id)
            counts = _counts(board)
        except (HarnessError, sqlite3.Error):
            counts = {}
        meta = self.sidecar.get_run_index(run_id)
        summary: dict[str, Any] = {
            "run_id": run_id,
            "phase": row.get("phase", ""),
            "outcome": row.get("outcome", ""),
            "task_id": row.get("task_id", ""),
            "target_id": row.get("target_id", ""),
            "error": row.get("error", ""),
            "created_at": _iso(row.get("created_at")),
            "started_at": _iso(row.get("started_at")),
            "finished_at": _iso(row.get("finished_at")),
            "board_revision": int(row.get("board_revision", 0) or 0),
            "live": row.get("phase") != "terminal",
        }
        summary.update(counts)
        summary.update(_sidecar_fields(meta))
        if meta is not None:
            summary["objective"] = meta.objective
            summary["task_id"] = meta.task_id or summary["task_id"]
        summary["duration_ms"] = _duration_ms(
            row.get("started_at"), row.get("finished_at")
        )
        return summary

    def _queued_summary(self, entry: dict[str, Any]) -> dict[str, Any]:
        return {
            "run_id": entry.get("run_id", ""),
            "phase": "queued" if entry.get("status") == "queued" else str(entry.get("status") or "queued"),
            "outcome": "",
            "status": entry.get("status", "queued"),
            "task_id": entry.get("task_id", ""),
            "target_id": entry.get("target_id", ""),
            "target_name": entry.get("target_name", ""),
            "preset_id": entry.get("preset_id", ""),
            "actor": entry.get("actor", ""),
            "objective": entry.get("objective", ""),
            "error": entry.get("error", ""),
            "created_at": entry.get("queued_at") or entry.get("created_at", ""),
            "started_at": "",
            "finished_at": "",
            "board_revision": 0,
            "live": entry.get("status") in ("queued", "running"),
            "claims": 0,
            "intents": 0,
            "attempts": 0,
            "observations": 0,
            "artifacts": 0,
            "nodes": 0,
            "edges": 0,
            "findings": 0,
            "goals_total": 0,
            "goals_met": 0,
            "created": False,
        }

    def run_detail(self, run_id: str) -> dict[str, Any]:
        meta = self.sidecar.get_run_index(run_id)
        if meta is not None and meta.status == "queued":
            return self._queued_summary(meta.to_dict())
        if not self.settings.db_path.exists():
            raise ApiError(503, "store_unavailable", "journal database does not exist")
        try:
            with self._open() as store:
                state = store.state(run_id)
                manifest = store.manifest(run_id)
                board = store.board(run_id)
                verdict = _verdict_dict(_read_verdict(store, run_id))
                records = store.events(run_id, 0)
                chain_ok, chain_error = _chain_status(store, run_id)
        except NotFound:
            if meta is not None and meta.status != "running":
                row = self.sidecar.get_run_index(run_id)
                return self._queued_summary(row.to_dict() if row else {"run_id": run_id, "status": "queued"})
            raise ApiError(404, "not_found", f"run {run_id} not found") from None
        except (HarnessError, sqlite3.Error, OSError) as err:
            raise ApiError(503, "store_unavailable", f"run {run_id} is unreadable: {err}") from err
        result: dict[str, Any] = {
            "run_id": run_id,
            "phase": state.phase,
            "outcome": state.outcome,
            "status": meta.status if meta is not None else "",
            "task_id": manifest.task.id,
            "target_id": manifest.target.id,
            "objective": manifest.task.objective,
            "error": state.error,
            "created_at": _iso(manifest.created_at),
            "started_at": _iso(state.started_at) if state.started_at else "",
            "finished_at": _iso(state.finished_at) if state.finished_at else "",
            "duration_ms": _duration_ms(state.started_at, state.finished_at),
            "head_seq": int(state.head_seq),
            "head_hash": state.head_hash,
            "revision": int(state.board_revision),
            "events": len(records),
            "live": state.phase != "terminal",
            "created": True,
            "state": _state_dict(state),
            "manifest": _manifest_summary(manifest),
            "verdict": verdict,
            "chain_ok": chain_ok,
            "chain_error": chain_error,
            "usage": _state_dict(state)["usage"],
        }
        result.update(_counts(board))
        result.update(_sidecar_fields(meta))
        return result

    def run_state(self, run_id: str) -> dict[str, Any]:
        with self._open() as store:
            try:
                return _state_dict(store.state(run_id))
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None

    def run_graph(self, run_id: str, max_nodes: int = 1000) -> dict[str, Any]:
        max_nodes = max(1, min(max_nodes, 5000))
        with self._open() as store:
            try:
                board = store.board(run_id)
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            return _graph_from_board(board, max_nodes)

    def run_board(self, run_id: str) -> dict[str, Any]:
        with self._open() as store:
            try:
                return _board_dict(store.board(run_id))
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None

    def run_verdict(self, run_id: str) -> Optional[dict[str, Any]]:
        with self._open() as store:
            try:
                store.state(run_id)
                return _verdict_dict(_read_verdict(store, run_id))
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            except HarnessError as err:
                raise ApiError(409, "chain_invalid", str(err)) from err

    def run_events(self, run_id: str, after: int = 0, limit: int = 1000) -> dict[str, Any]:
        limit = max(1, min(limit, 5000))
        with self._open() as store:
            try:
                store.state(run_id)
                records = store.events(run_id, max(0, after))
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
        has_more = len(records) > limit
        page = records[:limit]
        return {
            "items": [record.to_dict() for record in page],
            "has_more": has_more,
            "next_after": page[-1].seq if page else after,
        }

    def run_logs(
        self, run_id: str, after: int = 0, limit: int = 1000, stream: str = ""
    ) -> dict[str, Any]:
        limit = max(1, min(limit, 5000))
        with self._open() as store:
            try:
                store.state(run_id)
                logs = store.logs(run_id, max(0, after))
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
        if stream:
            logs = [row for row in logs if row.get("stream") == stream]
        has_more = len(logs) > limit
        page = logs[:limit]
        return {
            "items": [
                {
                    **row,
                    "time": _iso(row.get("time")),
                }
                for row in page
            ],
            "has_more": has_more,
            "next_after": page[-1]["seq"] if page else after,
        }

    def run_artifacts(self, run_id: str) -> list[dict[str, Any]]:
        with self._open() as store:
            try:
                store.state(run_id)
                artifacts = sorted(
                    store.artifacts(run_id), key=lambda item: (item.name, item.id)
                )
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
        out = []
        for artifact in artifacts:
            entry = {
                "id": artifact.id,
                "run_id": artifact.run_id,
                "attempt_id": artifact.attempt_id,
                "session_id": artifact.session_id,
                "name": artifact.name,
                "media_type": artifact.media_type,
                "size": artifact.size,
                "sha256": artifact.sha256,
                "redacted": bool(artifact.redacted),
                "created_at": _iso(artifact.created_at) if artifact.created_at else "",
            }
            out.append(entry)
        return out

    def artifact_content(self, run_id: str, artifact_id: str) -> tuple[bytes, dict[str, Any]]:
        if not artifact_id or any(ch not in "0123456789abcdef" for ch in artifact_id) or len(artifact_id) != 64:
            raise ApiError(400, "invalid_request", "artifact id must be 64 lowercase hex characters")
        with self._open() as store:
            try:
                store.state(run_id)
                artifacts = {artifact.id: artifact for artifact in store.artifacts(run_id)}
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            artifact = artifacts.get(artifact_id)
            if artifact is None:
                raise ApiError(404, "not_found", f"artifact {artifact_id} not found in run {run_id}")
            try:
                handle = store.open_artifact(artifact_id)
            except NotFound:
                raise ApiError(409, "artifact_corrupt", "artifact content is missing") from None
            try:
                data = handle.read()
            finally:
                handle.close()
        digest = hashlib.sha256(data).hexdigest()
        if digest != artifact.sha256 or (artifact.size and len(data) != artifact.size):
            raise ApiError(409, "artifact_corrupt", "artifact content does not match its hash")
        return data, artifact

    def artifact_headers(self, artifact: Any, inline: bool = False) -> dict[str, str]:
        media = (artifact.media_type or "application/octet-stream").split(";", 1)[0].strip().lower()
        safe_media = _READABLE_MEDIA.get(media, "application/octet-stream")
        disposition = "attachment"
        if inline and media in _READABLE_MEDIA and media != "application/octet-stream":
            disposition = "inline"
        filename = artifact.name or artifact.id
        return {
            "Content-Type": safe_media,
            "Content-Disposition": f'{disposition}; filename="{_safe_filename(filename)}"',
            "X-Content-SHA256": artifact.sha256,
            "ETag": f'"sha256-{artifact.sha256}"',
            "X-Content-Type-Options": "nosniff",
            "Content-Security-Policy": "sandbox",
            "Cache-Control": "private, no-store",
        }

    def run_chain(self, run_id: str) -> dict[str, Any]:
        with self._open(snapshot=True) as store:
            try:
                state = store.state(run_id)
                manifest = store.manifest(run_id)
                store.verify_chain(run_id)
                ok, error = True, ""
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            except HarnessError as err:
                ok, error = False, str(err)
                try:
                    state = store.state(run_id)
                    manifest = store.manifest(run_id)
                except HarnessError:
                    raise ApiError(404, "not_found", f"run {run_id} not found") from None
        return {
            "run_id": run_id,
            "ok": ok,
            "head_seq": int(state.head_seq),
            "head_hash": state.head_hash,
            "manifest_digest": manifest.digest(),
            "records": int(state.head_seq),
            "verified_at": utc_now(),
            "error": error,
        }

    def run_review(self, run_id: str) -> dict[str, Any]:
        return review_run(self.settings.db_path, run_id)

    def run_explain(self, run_id: str) -> dict[str, Any]:
        with self._open() as store:
            try:
                store.state(run_id)
                records = store.events(run_id, 0)
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
        return explain(run_id, records).to_dict()

    def run_path(self, run_id: str) -> dict[str, Any]:
        with self._open() as store:
            try:
                state = store.state(run_id)
                board = store.board(run_id)
                verdict = _read_verdict(store, run_id)
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            except HarnessError as err:
                raise ApiError(409, "chain_invalid", str(err)) from err
        return build_path(board, verdict, state.outcome).to_dict()

    def run_report(self, run_id: str, fmt: str = "md") -> tuple[bytes, str]:
        if fmt not in ("md", "markdown", "json"):
            raise ApiError(400, "invalid_request", "format must be md or json")
        with self._open(snapshot=True) as store:
            try:
                state = store.state(run_id)
                manifest = store.manifest(run_id)
                board = store.board(run_id)
                records = store.events(run_id, 0)
                verdict = _read_verdict(store, run_id)
                try:
                    store.verify_chain(run_id)
                    chain_ok = True
                except HarnessError:
                    chain_ok = False
            except NotFound:
                raise ApiError(404, "not_found", f"run {run_id} not found") from None
            except HarnessError as err:
                raise ApiError(409, "chain_invalid", str(err)) from err
        run = RunRecord(
            id=run_id,
            phase=state.phase,
            outcome=state.outcome,
            error=state.error,
            spec=manifest.canonical_dict(),
            created_at=manifest.created_at,
        )
        inp = build_input(run, board, records, verdict, state, manifest, chain_ok)
        if fmt == "json":
            return json_bytes(inp), "application/json"
        return markdown(inp), "text/markdown; charset=utf-8"

    def apply_formats(self) -> list[str]:
        return ["md", "json"]

    def summary_stats(self) -> dict[str, Any]:
        rows = self.list_runs(limit=200)
        by_phase: dict[str, int] = {}
        by_outcome: dict[str, int] = {}
        solved = 0
        terminal = 0
        for row in rows:
            by_phase[row.get("phase", "")] = by_phase.get(row.get("phase", ""), 0) + 1
            if row.get("outcome"):
                by_outcome[row["outcome"]] = by_outcome.get(row["outcome"], 0) + 1
                terminal += 1
                if row["outcome"] == "succeeded":
                    solved += 1
        return {
            "runs": len(rows),
            "active": sum(1 for row in rows if row.get("live")),
            "terminal": terminal,
            "succeeded": solved,
            "success_rate": (solved / terminal) if terminal else 0.0,
            "by_phase": by_phase,
            "by_outcome": by_outcome,
            "artifacts": sum(int(row.get("artifacts", 0) or 0) for row in rows),
            "goals_met": sum(int(row.get("goals_met", 0) or 0) for row in rows),
        }


def _read_verdict(store: V5Store, run_id: str) -> Any:
    """Read the terminal verdict; a corrupt terminal verdict is an error."""
    return store.verdict(run_id)


def _chain_status(store: V5Store, run_id: str) -> tuple[bool, str]:
    try:
        store.verify_chain(run_id)
        return True, ""
    except HarnessError as err:
        return False, str(err)


def _duration_ms(started: Any, finished: Any) -> int:
    if not isinstance(started, datetime) or not isinstance(finished, datetime):
        return 0
    delta = finished - started
    return max(0, int(delta.total_seconds() * 1000))


def _safe_filename(name: str) -> str:
    cleaned = "".join(
        ch for ch in name if ch.isalnum() or ch in "._-"
    )
    return cleaned or "artifact"
