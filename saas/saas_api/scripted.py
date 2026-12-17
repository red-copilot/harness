"""Model-free scripted runtime for the local MVP preset.

The scripted runtime drives the *real* kernel, store, scope gate and external
verifier against a local HTTP fixture. Only the two agent sessions are
scripted: the planner proposes one in-scope Intent and then asks for
verification, and the executor writes one evidence file and reports a finding.
No Docker and no model credentials are required.
"""

from __future__ import annotations

import json
import queue
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Optional

from red_harness.core import HarnessError, Usage
from red_harness.core.agent import AgentEvent, AgentEventKind
from red_harness.core.scope import parse_scope_target
from red_harness.engine.turn import REPORT_FILE_NAME
from red_harness.store import V5Store

__all__ = [
    "ScriptedFixture",
    "ScriptedRuntime",
    "loopback_address",
]


def loopback_address(address: str) -> tuple[str, int]:
    """Parse a target address and require it to name the local loopback."""
    host, port = parse_scope_target(address)
    if host not in ("127.0.0.1", "::1"):
        raise HarnessError(
            f"scripted preset requires a loopback target address, got {address!r}"
        )
    if port <= 0:
        raise HarnessError(
            f"scripted preset requires a target address with a port, got {address!r}"
        )
    return host, port


class _FixtureHandler(BaseHTTPRequestHandler):
    def _send(self, status: int, body: bytes, content_type: str = "text/plain") -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:  # noqa: N802 - stdlib hook
        if self.path.split("?", 1)[0] != "/healthz":
            self.send_error(404)
            return
        self._send(200, b"ok\n")

    def do_POST(self) -> None:  # noqa: N802 - stdlib hook
        if self.path.split("?", 1)[0] != "/login":
            self.send_error(404)
            return
        length = int(self.headers.get("Content-Length", "0") or 0)
        if length:
            self.rfile.read(length)
        self._send(200, b'{"ok":true}\n', "application/json")

    def log_message(self, fmt: str, *args: object) -> None:
        return


class ScriptedFixture:
    """A loopback login fixture with no rate limiting, bound to one address."""

    def __init__(self, address: str) -> None:
        self.address = address
        self._host, self._port = loopback_address(address)
        self._server: Optional[ThreadingHTTPServer] = None
        self._thread: Optional[threading.Thread] = None

    def start(self) -> None:
        try:
            self._server = ThreadingHTTPServer(
                (self._host, self._port), _FixtureHandler
            )
        except OSError as err:
            raise HarnessError(
                f"scripted fixture cannot bind {self.address}: {err}"
            ) from err
        self._thread = threading.Thread(
            target=self._server.serve_forever,
            kwargs={"poll_interval": 0.05},
            name=f"saas-fixture-{self._port}",
            daemon=True,
        )
        self._thread.start()

    def stop(self) -> None:
        server, thread = self._server, self._thread
        self._server = None
        self._thread = None
        if server is not None:
            try:
                server.shutdown()
            except Exception:  # noqa: BLE001 - teardown is best effort
                pass
            try:
                server.server_close()
            except Exception:  # noqa: BLE001
                pass
        if thread is not None:
            thread.join(timeout=2.0)


class _ScriptedSession:
    def __init__(
        self, role: str, workspace_dir: str, run_id: str, db_path: str, address: str
    ) -> None:
        self.role = role
        self.dir = Path(workspace_dir)
        self.run_id = run_id
        self.db_path = db_path
        self.address = address
        self._events: queue.Queue[Any] = queue.Queue(maxsize=64)
        self._logs: queue.Queue[Any] = queue.Queue(maxsize=64)
        self._closed = False

    def reset(self) -> None:
        try:
            (self.dir / REPORT_FILE_NAME).unlink()
        except FileNotFoundError:
            pass

    def prompt(self, _text: str) -> None:
        self.dir.mkdir(parents=True, exist_ok=True)
        with V5Store.open_reader(self.db_path) as reader:
            board = reader.board(self.run_id)
        if self.role == "reasoner":
            report = _planner_report(board, self.address)
        else:
            report = _executor_report(board, self.dir, self.address)
        (self.dir / REPORT_FILE_NAME).write_text(
            json.dumps(report), encoding="utf-8"
        )
        self._events.put(
            AgentEvent(type="settled", data=None, kind=AgentEventKind.SETTLED)
        )

    def events(self) -> queue.Queue[Any]:
        return self._events

    def logs(self) -> queue.Queue[Any]:
        return self._logs

    def usage(self) -> Usage:
        return Usage()

    def abort(self, timeout: Optional[float] = None) -> None:
        return None

    def close(self) -> None:
        if self._closed:
            return
        self._closed = True
        for target in (self._events, self._logs):
            try:
                target.put_nowait(None)
            except queue.Full:
                pass


def _planner_report(board: Any, address: str) -> dict[str, Any]:
    findings = [claim for claim in board.claims if claim.kind == "finding"]
    if findings:
        return {
            "board_revision": board.revision,
            "proofs": [
                {
                    "goal_id": "goal",
                    "evidence_id": findings[-1].id,
                    "reason": "the finding records the replayable probe",
                }
            ],
        }
    active = [
        intent for intent in board.intents if intent.state in ("open", "claimed")
    ]
    if active:
        return {"board_revision": board.revision}
    return {
        "board_revision": board.revision,
        "intents": [
            {
                "from": ["origin"],
                "description": "probe POST /login for missing rate limiting",
                "class": "info",
                "target": address,
            }
        ],
    }


def _executor_report(board: Any, workspace: Path, address: str) -> dict[str, Any]:
    intent_id = ""
    for intent in board.intents:
        if intent.state in ("open", "claimed"):
            intent_id = intent.id
            break
    if not intent_id:
        return {
            "intent_id": "",
            "phase": "failed",
            "error": "scripted executor found no active intent",
        }
    (workspace / "probe.txt").write_text(
        "POST /login returned 200 five times with no delay\n", encoding="utf-8"
    )
    return {
        "intent_id": intent_id,
        "phase": "concluded",
        "claim": {
            "kind": "finding",
            "description": "POST /login accepted 5 requests with no delay and no 429",
            "observation_refs": ["obs-1"],
        },
        "observations": [
            {
                "local_id": "obs-1",
                "kind": "http_probe",
                "summary": "five rapid POSTs to /login all returned 200",
                "target": address,
                "evidence_files": ["probe.txt"],
            }
        ],
    }


class ScriptedRuntime:
    """Runtime factory returning scripted planner/executor sessions."""

    def __init__(self, role: str, db_path: str, address: str) -> None:
        self.role = role
        self.db_path = db_path
        self.address = address

    def new_session(self, request: Any) -> _ScriptedSession:
        return _ScriptedSession(
            self.role,
            request.workspace_dir,
            request.run_id,
            self.db_path,
            self.address,
        )
