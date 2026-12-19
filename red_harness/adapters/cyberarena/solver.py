"""The attempt-scoped solver API (only reachable through the attempt tunnel)."""

from __future__ import annotations

import time
from typing import Any, Callable, Mapping, Optional

from ...core import HarnessError
from .config import CyberArenaConfig
from .http import Client, PlatformError, Response, Transport

__all__ = ["SolverClient", "Challenge", "challenge_from_row"]

#: A challenge is startable once the platform reports it running. Anything
#: else means the slot is not ours yet.
_RUNNING = "running"
_STOPPED = "stopped"


class Challenge:
    """One row of ``GET /openapi/v1/challenges``, projected to what we use."""

    __slots__ = (
        "code",
        "title",
        "description",
        "category",
        "level",
        "points",
        "flag_count",
        "correct_flag_count",
        "completed",
        "container_status",
        "container_addr",
        "attachments",
    )

    def __init__(self, data: Mapping[str, Any]) -> None:
        self.code = str(data.get("unique_code") or "")
        self.title = str(data.get("title") or "")
        self.description = str(data.get("description") or "")
        self.category = str(data.get("category") or "")
        level = data.get("level")
        self.level = int(level) if isinstance(level, int) and not isinstance(level, bool) else 0
        points = data.get("points") or data.get("total_score") or 0
        self.points = float(points) if isinstance(points, (int, float)) else 0.0
        self.flag_count = _int(data.get("flag_count"))
        self.correct_flag_count = _int(data.get("correct_flag_count"))
        self.completed = bool(data.get("is_completed"))
        self.container_status = str(data.get("container_status") or "")
        addresses = data.get("container_addr") or []
        self.container_addr = [str(item) for item in addresses if item]
        attachments = data.get("attachments") or []
        self.attachments = [str(item) for item in attachments if item]


def challenge_from_row(data: Any) -> Challenge:
    if not isinstance(data, Mapping):
        raise HarnessError("cyberarena api: challenge row is not an object")
    return Challenge(data)


class SolverClient:
    """Solver-plane calls for one attempt."""

    def __init__(
        self,
        config: CyberArenaConfig,
        token: str,
        *,
        transport: Optional[Transport] = None,
        sleep: Callable[[float], None] = time.sleep,
    ) -> None:
        self.config = config
        self.sleep = sleep
        self.http = Client(
            config.base_url,
            token,
            auth_header="Authorization",
            auth_prefix="Bearer ",
            timeout=config.request_timeout,
            transport=transport,
            token_names=[config.token_env],
        )

    # -- tasks -------------------------------------------------------------
    def challenges(self) -> list[Challenge]:
        response = self.http.request("GET", "/openapi/v1/challenges")
        rows = response.json()
        if not isinstance(rows, list):
            raise HarnessError("cyberarena api: challenge list is not an array")
        return [challenge_from_row(row) for row in rows]

    def challenge(self, code: str) -> Challenge:
        for row in self.challenges():
            if row.code == code:
                return row
        raise HarnessError(f"cyberarena api: challenge {code!r} is not in this attempt")

    # -- environments ------------------------------------------------------
    def start(self, code: str) -> list[str]:
        """Start the challenge environment and return its addresses.

        Starts are idempotent at the platform: re-provisioning after a crash
        reuses a running environment. ``409``/``environment_limit`` means the
        attempt's slot budget is full, so the call waits and retries inside
        ``start_timeout`` before failing closed.
        """

        deadline = time.monotonic() + self.config.start_timeout
        last = ""
        while True:
            row = self.challenge(code)
            if row.container_status == _RUNNING and row.container_addr:
                return row.container_addr
            try:
                self.http.request(
                    "POST",
                    "/openapi/v1/challenges/start",
                    query={"unique_code": code},
                    timeout=max(self.config.request_timeout, 60.0),
                )
            except PlatformError as err:
                if not _retryable_start(err):
                    raise
                last = f"{err.status} {err.code}"
            row = self.challenge(code)
            if row.container_status == _RUNNING and row.container_addr:
                return row.container_addr
            if time.monotonic() >= deadline:
                detail = f" (last: {last})" if last else ""
                raise HarnessError(
                    f"cyberarena api: challenge {code!r} did not start within "
                    f"{self.config.start_timeout:g}s{detail}"
                )
            if self.config.wait_interval > 0:
                self.sleep(self.config.wait_interval)

    def close(self, code: str) -> None:
        """Release the environment and confirm it is no longer running."""

        self.http.request(
            "POST",
            "/openapi/v1/challenges/close",
            query={"unique_code": code},
            timeout=max(self.config.close_timeout, 30.0),
        )
        deadline = time.monotonic() + self.config.close_timeout
        while True:
            if time.monotonic() >= deadline:
                raise HarnessError(
                    f"cyberarena api: challenge {code!r} is still running after close"
                )
            row = self.challenge(code)
            if row.container_status != _RUNNING:
                return
            if self.config.wait_interval > 0:
                self.sleep(self.config.wait_interval)

    # -- submission --------------------------------------------------------
    def submit(self, code: str, flag: str) -> dict[str, Any]:
        response = self.http.request(
            "POST",
            "/openapi/v1/challenges/submit",
            body={"unique_code": code, "flag": flag},
        )
        document = response.json()
        if not isinstance(document, dict):
            raise HarnessError("cyberarena api: submission response is not an object")
        return document

    # -- handouts ----------------------------------------------------------
    def handouts(self, code: str) -> dict[str, Any]:
        response = self.http.request(
            "GET", "/openapi/v1/challenges/files", query={"unique_code": code}
        )
        document = response.json()
        if not isinstance(document, dict):
            raise HarnessError("cyberarena api: handout listing is not an object")
        return document

    def fetch(self, code: str, path: str) -> Response:
        return self.http.request(
            "GET",
            "/openapi/v1/challenges/files",
            query={"unique_code": code, "path": path},
            timeout=max(self.config.request_timeout, 120.0),
        )


def _retryable_start(err: PlatformError) -> bool:
    if err.status in (409, 429):
        return True
    return err.code in ("environment_limit", "rate_limited", "conflict")


def _int(value: Any) -> int:
    if isinstance(value, bool):
        return 0
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    return 0
