"""FastAPI application: read projections, control writes, SSE and SPA serving.

Design constraints preserved from the repository invariants:

* Read routes use short-lived read-only ``V5Store`` connections (via
  :class:`Projections`); they never create or append journal records.
* Write routes only call :class:`RunManager`, which in turn only calls the
  kernel ``Runner``/``Run`` API. There is no second writable journal path.
* Requests select a server-authored preset and target; execution fields
  (image/command/mounts/network/env) are forbidden by the strict models.
* Mutating routes require ``Authorization: Bearer <token>`` when
  ``HARNESS_SAAS_TOKEN`` is configured. With no token configured the service
  is explicit local mode (loopback use only).
"""

from __future__ import annotations

import asyncio
import hmac
import json
import sqlite3
from contextlib import asynccontextmanager
from pathlib import Path
from typing import Any, AsyncIterator, Optional

from fastapi import Depends, FastAPI, Header, Query, Request
from fastapi.exceptions import RequestValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import FileResponse, HTMLResponse, JSONResponse, Response, StreamingResponse
from fastapi.staticfiles import StaticFiles

from red_harness import __version__
from red_harness.core import CorruptJournal, HarnessError, NotFound

from . import __version__ as SAAS_VERSION
from .errors import ApiError, forbidden, invalid_request, unauthorized
from .manager import RunManager
from .models import (
    HintRequest,
    ResumeRequest,
    StartRunRequest,
    TargetCreate,
    TargetPatch,
)
from .projections import Projections
from .seed import seed_targets
from .settings import Settings
from .state import SidecarStore


class _State:
    settings: Settings
    sidecar: SidecarStore
    manager: RunManager
    projections: Projections


def create_app(
    settings: Optional[Settings] = None,
    manager: Optional[RunManager] = None,
) -> FastAPI:
    settings = settings or Settings.from_env()
    state = _State()
    state.settings = settings

    @asynccontextmanager
    async def lifespan(_app: FastAPI) -> AsyncIterator[None]:
        _bootstrap()
        try:
            yield
        finally:
            state.manager.close()

    def _bootstrap() -> None:
        settings.db_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        settings.workspace_root.mkdir(parents=True, exist_ok=True, mode=0o700)
        state.sidecar = SidecarStore(settings.state_path)
        seed_targets(state.sidecar)
        state.manager = manager or RunManager(settings, state.sidecar)
        state.projections = Projections(settings, state.sidecar)
        state.manager.start()

    app = FastAPI(
        title="Red Harness Light SaaS",
        version=SAAS_VERSION,
        docs_url="/api/docs",
        openapi_url="/api/openapi.json",
        lifespan=lifespan,
    )
    app.add_middleware(
        CORSMiddleware,
        allow_origins=list(settings.cors_origins),
        allow_credentials=True,
        allow_methods=["GET", "POST", "PATCH", "DELETE", "OPTIONS"],
        allow_headers=[
            "Content-Type",
            "Authorization",
            "If-Match",
            "Last-Event-ID",
            "Idempotency-Key",
        ],
        expose_headers=["X-Next-Cursor", "X-Has-More", "X-Content-SHA256", "ETag"],
    )

    @app.middleware("http")
    async def security_headers(request: Request, call_next):
        response = await call_next(request)
        response.headers.setdefault("X-Content-Type-Options", "nosniff")
        response.headers.setdefault("Referrer-Policy", "no-referrer")
        response.headers.setdefault("X-Frame-Options", "DENY")
        if request.url.path.startswith("/api/"):
            response.headers.setdefault("Cache-Control", "no-store")
        return response

    # -- error mapping -----------------------------------------------------

    @app.exception_handler(ApiError)
    async def _api_error(_request: Request, exc: ApiError) -> JSONResponse:
        return JSONResponse(
            status_code=exc.status_code,
            content={"error": exc.message, "code": exc.code},
            headers=exc.headers,
        )

    @app.exception_handler(RequestValidationError)
    async def _validation_error(_request: Request, exc: RequestValidationError) -> JSONResponse:
        first = exc.errors()[0] if exc.errors() else {"msg": "invalid request"}
        location = ".".join(str(part) for part in first.get("loc", ()) if part != "body")
        message = f"{location}: {first.get('msg', 'invalid')}" if location else str(first.get("msg", "invalid"))
        return JSONResponse(
            status_code=400,
            content={"error": message, "code": "invalid_request"},
        )

    @app.exception_handler(NotFound)
    async def _not_found(_request: Request, exc: NotFound) -> JSONResponse:
        return JSONResponse(
            status_code=404, content={"error": str(exc), "code": "not_found"}
        )

    @app.exception_handler(CorruptJournal)
    async def _corrupt(_request: Request, exc: CorruptJournal) -> JSONResponse:
        return JSONResponse(
            status_code=409, content={"error": str(exc), "code": "chain_invalid"}
        )

    @app.exception_handler(HarnessError)
    async def _harness(_request: Request, exc: HarnessError) -> JSONResponse:
        message = str(exc)
        code = "invalid_request" if any(
            token in message
            for token in ("required", "invalid", "unknown", "unsupported", "decode config", "policy:")
        ) else "harness_error"
        return JSONResponse(
            status_code=400 if code == "invalid_request" else 409,
            content={"error": message, "code": code},
        )

    @app.exception_handler(sqlite3.Error)
    async def _sqlite(_request: Request, exc: sqlite3.Error) -> JSONResponse:
        return JSONResponse(
            status_code=503,
            content={"error": f"journal store error: {exc}", "code": "store_unavailable"},
        )

    # -- auth dependency ---------------------------------------------------

    def _write_guard(request: Request) -> str:
        token = settings.write_token
        if not token:
            return "local"
        header = request.headers.get("authorization", "")
        if not header.startswith("Bearer "):
            raise unauthorized()
        supplied = header[len("Bearer ") :].strip()
        if not hmac.compare_digest(supplied.encode("utf-8"), token.encode("utf-8")):
            raise forbidden("invalid write token")
        return "operator"

    def _remote(request: Request) -> str:
        if request.client is None:
            return ""
        return request.client.host

    # -- system ------------------------------------------------------------

    @app.get("/api/health")
    def health() -> dict[str, Any]:
        payload = state.projections.health()
        payload["mode"] = "control" if settings.write_token else "local"
        payload["version"] = SAAS_VERSION
        payload["core_version"] = __version__
        payload["write_auth"] = bool(settings.write_token)
        return payload

    @app.get("/api/session")
    def session() -> dict[str, Any]:
        scopes = [
            "runs:read",
            "runs:write",
            "targets:read",
            "targets:write",
            "hints:write",
        ]
        return {
            "actor": "local",
            "role": "operator",
            "scopes": scopes,
            "csrf_token": "",
            "write_auth": bool(settings.write_token),
            "local_mode": not bool(settings.write_token),
            "expires_at": "",
        }

    @app.get("/api/summary")
    def summary() -> dict[str, Any]:
        return state.projections.summary_stats()

    @app.get("/api/capacity")
    def capacity() -> dict[str, Any]:
        return state.manager.capacity()

    @app.get("/api/audit")
    def audit(limit: int = Query(default=200, ge=1, le=1000)) -> list[dict[str, Any]]:
        return state.manager.audit(limit)

    # -- presets -----------------------------------------------------------

    @app.get("/api/presets")
    def presets() -> list[dict[str, Any]]:
        return state.manager.list_presets()

    # -- targets -----------------------------------------------------------

    @app.get("/api/targets")
    def targets() -> list[dict[str, Any]]:
        return state.manager.list_targets()

    @app.post("/api/targets")
    def create_target(body: TargetCreate, request: Request, _actor: str = Depends(_write_guard)) -> JSONResponse:
        target = state.manager.create_target(body.model_dump())
        state.sidecar.append_audit(
            actor=_actor,
            action="target.create",
            target=target["id"],
            outcome="created",
            remote_addr=_remote(request),
        )
        return JSONResponse(status_code=201, content=target)

    @app.patch("/api/targets/{target_id}")
    def patch_target(
        target_id: str,
        body: TargetPatch,
        request: Request,
        etag: str = Header(default="", alias="If-Match"),
        _actor: str = Depends(_write_guard),
    ) -> dict[str, Any]:
        updated = state.manager.patch_target(
            target_id, body.changes(), etag.strip('"')
        )
        state.sidecar.append_audit(
            actor=_actor,
            action="target.update",
            target=target_id,
            outcome="updated",
            remote_addr=_remote(request),
        )
        return updated

    @app.delete("/api/targets/{target_id}")
    def delete_target(target_id: str, request: Request, _actor: str = Depends(_write_guard)) -> dict[str, Any]:
        state.manager.delete_target(target_id)
        state.sidecar.append_audit(
            actor=_actor,
            action="target.delete",
            target=target_id,
            outcome="deleted",
            remote_addr=_remote(request),
        )
        return {"id": target_id, "deleted": True}

    # -- runs --------------------------------------------------------------

    @app.get("/api/runs")
    def list_runs(
        limit: int = Query(default=50, ge=1, le=200),
        phase: str = "",
        outcome: str = "",
        target_id: str = "",
        q: str = "",
    ) -> list[dict[str, Any]]:
        return state.projections.list_runs(
            limit=limit, phase=phase, outcome=outcome, target_id=target_id, q=q
        )

    @app.post("/api/runs")
    def start_run(
        body: StartRunRequest,
        request: Request,
        actor: str = Depends(_write_guard),
    ) -> JSONResponse:
        overrides = body.policy.model_dump() if body.policy is not None else {}
        try:
            result = state.manager.start_run(
                preset_id=body.preset_id,
                target_id=body.target_id,
                task_id=body.task.id or "",
                objective=body.task.objective,
                accept_pattern=body.task.accept_pattern or "",
                policy_overrides=overrides,
                idempotency_key=body.idempotency_key or "",
                actor=actor,
                remote_addr=_remote(request),
            )
        except ValueError as err:
            raise invalid_request(str(err)) from err
        return JSONResponse(status_code=201, content=result)

    @app.get("/api/runs/{run_id}")
    def get_run(run_id: str) -> dict[str, Any]:
        return state.projections.run_detail(run_id)

    @app.get("/api/runs/{run_id}/state")
    def run_state(run_id: str) -> dict[str, Any]:
        return state.projections.run_state(run_id)

    @app.get("/api/runs/{run_id}/graph")
    def run_graph(run_id: str, max_nodes: int = Query(default=1000, ge=1, le=5000)) -> dict[str, Any]:
        return state.projections.run_graph(run_id, max_nodes)

    @app.get("/api/runs/{run_id}/board")
    def run_board(run_id: str) -> dict[str, Any]:
        return state.projections.run_board(run_id)

    @app.get("/api/runs/{run_id}/verdict")
    def run_verdict(run_id: str) -> dict[str, Any]:
        return {"run_id": run_id, "verdict": state.projections.run_verdict(run_id)}

    @app.get("/api/runs/{run_id}/provenance")
    def run_provenance(run_id: str) -> dict[str, Any]:
        run = state.projections.run_detail(run_id)
        board = state.projections.run_board(run_id)
        chain = state.projections.run_chain(run_id)
        verdict = run.get("verdict")
        proofs = []
        nodes = {node["id"]: node for node in board.get("nodes", [])}
        claims = {claim["id"]: claim for claim in board.get("claims", [])}
        for edge in board.get("edges", []):
            if edge.get("rel") != "proves":
                continue
            source = nodes.get(edge.get("from"), {})
            claim_id = str(((source.get("payload") or {}).get("claim_id")) or "")
            claim = claims.get(claim_id, {})
            proofs.append(
                {
                    "goal_id": edge.get("to"),
                    "evidence_id": edge.get("from"),
                    "claim_id": claim_id,
                    "artifact_ids": list(claim.get("artifact_ids") or []),
                }
            )
        return {
            "run_id": run_id,
            "outcome": run.get("outcome", ""),
            "authority": (verdict or {}).get("authority", ""),
            "verdict": verdict,
            "goals": [
                {
                    "id": node["id"],
                    "state": node.get("state", ""),
                    "reason": str(((node.get("payload") or {}).get("description")) or ""),
                }
                for node in board.get("nodes", [])
                if node.get("kind") == "goal"
            ],
            "proofs": proofs,
            "chain": chain,
        }

    @app.get("/api/runs/{run_id}/events")
    def run_events(
        run_id: str,
        after: int = Query(default=0, ge=0),
        limit: int = Query(default=1000, ge=1, le=5000),
    ) -> dict[str, Any]:
        return state.projections.run_events(run_id, after=after, limit=limit)

    @app.get("/api/runs/{run_id}/logs")
    def run_logs(
        run_id: str,
        after: int = Query(default=0, ge=0),
        limit: int = Query(default=1000, ge=1, le=5000),
        stream: str = "",
    ) -> dict[str, Any]:
        return state.projections.run_logs(run_id, after=after, limit=limit, stream=stream)

    @app.get("/api/runs/{run_id}/artifacts")
    def run_artifacts(run_id: str) -> list[dict[str, Any]]:
        return state.projections.run_artifacts(run_id)

    @app.get("/api/runs/{run_id}/artifacts/{artifact_id}/content")
    def artifact_content(
        run_id: str,
        artifact_id: str,
        inline: int = Query(default=0, ge=0, le=1),
    ) -> Response:
        data, artifact = state.projections.artifact_content(run_id, artifact_id)
        headers = state.projections.artifact_headers(artifact, inline=bool(inline))
        return Response(content=data, headers=headers)

    @app.get("/api/runs/{run_id}/chain")
    def run_chain(run_id: str) -> dict[str, Any]:
        return state.projections.run_chain(run_id)

    @app.get("/api/runs/{run_id}/report")
    def run_report(run_id: str, format: str = "md") -> Response:
        data, media = state.projections.run_report(run_id, format)
        suffix = "json" if format == "json" else "md"
        return Response(
            content=data,
            media_type=media,
            headers={
                "Content-Disposition": f'attachment; filename="report-{run_id}.{suffix}"'
            },
        )

    @app.get("/api/runs/{run_id}/path")
    def run_path(run_id: str) -> dict[str, Any]:
        return state.projections.run_path(run_id)

    @app.get("/api/runs/{run_id}/explain")
    def run_explain(run_id: str) -> dict[str, Any]:
        return state.projections.run_explain(run_id)

    @app.get("/api/runs/{run_id}/review")
    def run_review(run_id: str) -> dict[str, Any]:
        return state.projections.run_review(run_id)

    @app.post("/api/runs/{run_id}/cancel")
    def cancel_run(run_id: str, request: Request, actor: str = Depends(_write_guard)) -> dict[str, Any]:
        result = state.manager.cancel_run(run_id)
        state.sidecar.append_audit(
            actor=actor,
            action="run.cancel",
            target=run_id,
            outcome="accepted",
            remote_addr=_remote(request),
        )
        return result

    @app.post("/api/runs/{run_id}/resume")
    def resume_run(
        run_id: str,
        request: Request,
        body: Optional[ResumeRequest] = None,
        actor: str = Depends(_write_guard),
    ) -> dict[str, Any]:
        key = body.idempotency_key if body is not None and body.idempotency_key else ""
        result = state.manager.resume_run(run_id, idempotency_key=key, actor=actor)
        state.sidecar.append_audit(
            actor=actor,
            action="run.resume",
            target=run_id,
            outcome="accepted",
            remote_addr=_remote(request),
        )
        return result

    @app.post("/api/runs/{run_id}/hint")
    def hint_run(
        run_id: str,
        body: HintRequest,
        request: Request,
        actor: str = Depends(_write_guard),
    ) -> dict[str, Any]:
        result = state.manager.inject_hint(run_id, body.text, actor=actor)
        state.sidecar.append_audit(
            actor=actor,
            action="run.hint",
            target=run_id,
            outcome="written",
            remote_addr=_remote(request),
        )
        return result

    # -- SSE ---------------------------------------------------------------

    @app.get("/api/runs/{run_id}/stream")
    async def stream_run(
        run_id: str,
        request: Request,
        after: int = Query(default=0, ge=0),
        last_event_id: str = Header(default="", alias="Last-Event-ID"),
    ) -> StreamingResponse:
        cursor = max(after, _parse_int(last_event_id, 0))

        async def event_stream() -> AsyncIterator[bytes]:
            nonlocal cursor
            last_state = ""
            try:
                detail = await asyncio.to_thread(state.projections.run_detail, run_id)
            except ApiError as exc:
                payload = json.dumps({"error": exc.message, "code": exc.code})
                yield f"event: error\ndata: {payload}\n\n".encode("utf-8")
                return
            last_state = json.dumps(
                {
                    "run_id": run_id,
                    "phase": detail.get("phase", ""),
                    "outcome": detail.get("outcome", ""),
                    "revision": detail.get("revision", 0),
                    "head_seq": detail.get("head_seq", 0),
                    "status": detail.get("status", ""),
                    "error": detail.get("error", ""),
                },
                sort_keys=True,
            )
            yield f"event: state\ndata: {last_state}\n\n".encode("utf-8")
            while True:
                if await request.is_disconnected():
                    return
                try:
                    page = await asyncio.to_thread(
                        state.projections.run_events, run_id, cursor, 200
                    )
                except ApiError:
                    page = {"items": [], "has_more": False}
                for record in page.get("items", []):
                    cursor = max(cursor, int(record.get("seq", 0)))
                    payload = json.dumps(record, sort_keys=True, default=str)
                    yield (
                        f"id: {cursor}\nevent: record\ndata: {payload}\n\n"
                    ).encode("utf-8")
                try:
                    detail = await asyncio.to_thread(
                        state.projections.run_detail, run_id
                    )
                except ApiError:
                    detail = {}
                snapshot = json.dumps(
                    {
                        "run_id": run_id,
                        "phase": detail.get("phase", ""),
                        "outcome": detail.get("outcome", ""),
                        "revision": detail.get("revision", 0),
                        "head_seq": detail.get("head_seq", 0),
                        "status": detail.get("status", ""),
                        "error": detail.get("error", ""),
                    },
                    sort_keys=True,
                )
                if snapshot != last_state:
                    last_state = snapshot
                    yield f"event: state\ndata: {snapshot}\n\n".encode("utf-8")
                if detail.get("phase") == "terminal":
                    yield b"event: done\ndata: {}\n\n"
                    return
                yield b": keepalive\n\n"
                await asyncio.sleep(0.5)
                if page.get("has_more"):
                    continue

        return StreamingResponse(
            event_stream(),
            media_type="text/event-stream",
            headers={
                "Cache-Control": "no-cache, no-transform",
                "X-Accel-Buffering": "no",
                "Connection": "keep-alive",
            },
        )

    # -- static SPA --------------------------------------------------------

    _mount_spa(app, settings.web_dist)

    return app


def _parse_int(value: str, default: int) -> int:
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _mount_spa(app: FastAPI, dist: Path) -> None:
    if not dist.is_dir():
        @app.get("/", include_in_schema=False)
        def root_not_built() -> HTMLResponse:
            return HTMLResponse(
                "<h1>Red Harness Light SaaS</h1>"
                "<p>前端尚未构建。请在 <code>saas/web</code> 运行 "
                "<code>npm install &amp;&amp; npm run build</code>，然后重启服务。</p>",
                status_code=200,
            )
        return
    assets = dist / "assets"
    if assets.is_dir():
        app.mount("/assets", StaticFiles(directory=str(assets)), name="assets")

    @app.get("/", include_in_schema=False)
    def index() -> FileResponse:
        return FileResponse(dist / "index.html", media_type="text/html")

    @app.get("/{path:path}", include_in_schema=False)
    def spa_fallback(path: str) -> Response:
        if path.startswith("api/"):
            return JSONResponse(
                status_code=404, content={"error": "route not found", "code": "not_found"}
            )
        candidate = (dist / path).resolve()
        if dist.resolve() in candidate.parents and candidate.is_file():
            return FileResponse(candidate)
        return FileResponse(dist / "index.html", media_type="text/html")
