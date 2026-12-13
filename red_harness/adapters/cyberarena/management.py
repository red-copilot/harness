"""The attempt management plane (public network, personal access token)."""

from __future__ import annotations

import time
from typing import Any, Callable, Optional

from ...core import HarnessError
from .config import CyberArenaConfig
from .http import Client, PlatformError, Transport

__all__ = ["ManagementClient", "attempt_environment", "attempt_solved"]

#: Environment statuses the platform uses once a slot is no longer in use.
#: ``canceled`` appears when the whole attempt was closed.
_RELEASED = ("released", "stopped", "closed", "canceled", "cancelled", "failed", "error")


class ManagementClient:
    """Management-plane calls for one attempt.

    The provisioner and verifier share this client; it exposes exactly the
    verbs the adapter needs: address the attempt, start/close one challenge
    environment, submit a flag, and read back the platform's own truth.
    """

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

    # -- identity ----------------------------------------------------------
    def whoami(self) -> dict[str, Any]:
        return _object(self.http.request("GET", "/v1/whoami").json(), "whoami")

    def attempts(self) -> list[dict[str, Any]]:
        document = _object(self.http.request("GET", "/v1/attempts").json(), "attempt list")
        items = document.get("items") or []
        return [item for item in items if isinstance(item, dict)]

    def attempt(self) -> dict[str, Any]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}"
        return _object(self.http.request("GET", path).json(), "attempt")

    def attempt_status(self) -> str:
        return str(self.attempt().get("status") or "")

    def challenges(self) -> list[dict[str, Any]]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}/challenges"
        document = _object(self.http.request("GET", path).json(), "challenge list")
        items = document.get("items") or []
        return [item for item in items if isinstance(item, dict)]

    def challenge(self, challenge_id: str) -> dict[str, Any]:
        for row in self.challenges():
            if str(row.get("id") or "") == challenge_id:
                return row
        raise HarnessError(f"cyberarena api: challenge {challenge_id!r} is not in this attempt")

    # -- environments ------------------------------------------------------
    def environments(self) -> list[dict[str, Any]]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}/environments"
        document = _object(self.http.request("GET", path).json(), "environment list")
        items = document.get("items") or []
        return [item for item in items if isinstance(item, dict)]

    def environment(self, challenge_id: str) -> Optional[dict[str, Any]]:
        for row in self.environments():
            if str(row.get("challengeId") or "") == challenge_id:
                return row
        return None

    def start_environment(self, challenge_id: str) -> list[str]:
        """Start one challenge environment and wait for its endpoints."""

        current = self.environment(challenge_id)
        if current is not None and str(current.get("status") or "") == "running":
            addresses = _addresses(current)
            if addresses:
                return addresses
        path = f"/v1/attempts/{_segment(self.config.attempt)}/environment/start"
        try:
            self.http.request(
                "POST",
                path,
                query={"challengeId": challenge_id},
                timeout=max(self.config.request_timeout, 60.0),
            )
        except PlatformError as err:
            if not _retryable(err):
                raise
        deadline = time.monotonic() + self.config.start_timeout
        last = "provisioning"
        while True:
            current = self.environment(challenge_id)
            if current is not None:
                last = str(current.get("status") or last)
                addresses = _addresses(current)
                if last == "running" and addresses:
                    return addresses
                if last in _RELEASED:
                    raise HarnessError(
                        f"cyberarena api: environment for {challenge_id!r} is {last!r}"
                    )
            if time.monotonic() >= deadline:
                raise HarnessError(
                    f"cyberarena api: environment for {challenge_id!r} did not start "
                    f"within {self.config.start_timeout:g}s (last: {last})"
                )
            if self.config.wait_interval > 0:
                self.sleep(self.config.wait_interval)

    def close_environment(self, challenge_id: str) -> None:
        """Release one challenge environment and confirm the slot is freed."""

        path = f"/v1/attempts/{_segment(self.config.attempt)}/environment/close"
        self.http.request(
            "POST",
            path,
            query={"challengeId": challenge_id},
            timeout=max(self.config.close_timeout, 30.0),
        )
        deadline = time.monotonic() + self.config.close_timeout
        while True:
            if time.monotonic() >= deadline:
                raise HarnessError(
                    f"cyberarena api: environment for {challenge_id!r} did not "
                    f"release within {self.config.close_timeout:g}s"
                )
            current = self.environment(challenge_id)
            if current is None:
                return
            last = str(current.get("status") or "")
            if last in _RELEASED:
                return
            if self.config.wait_interval > 0:
                self.sleep(self.config.wait_interval)

    # -- submission --------------------------------------------------------
    def submit(self, challenge_id: str, flag: str) -> dict[str, Any]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}/submissions"
        body = {"challengeId": challenge_id, "flag": flag}
        document = _object(self.http.request("POST", path, body=body).json(), "submission")
        # The POST echo is not the verdict: the platform may answer
        # ``correct: true`` for a flag it records as ``rejected``. Return the
        # platform's read-back so the caller judges on recorded truth.
        return {
            "echo": document,
            "challenge": self.challenge(challenge_id),
        }

    def report(self) -> dict[str, Any]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}/report"
        return _object(self.http.request("GET", path).json(), "report")

    # -- attempt lifecycle (hosted mode) -----------------------------------
    def close_attempt(self) -> dict[str, Any]:
        path = f"/v1/attempts/{_segment(self.config.attempt)}/close"
        return _object(self.http.request("POST", path, body={}).json(), "close attempt")


def attempt_environment(attempt: dict[str, Any], challenge_id: str) -> Optional[dict[str, Any]]:
    """Find one challenge's environment inside an attempt or report payload."""

    for key in ("environments", "environment"):
        value = attempt.get(key)
        rows = value if isinstance(value, list) else [value] if isinstance(value, dict) else []
        for row in rows:
            if str(row.get("challengeId") or "") == challenge_id:
                return row
    return None


def attempt_solved(challenge: dict[str, Any]) -> bool:
    """Platform truth: a challenge counts as solved only when the platform says so."""

    if bool(challenge.get("is_completed")):
        return True
    total = _int(challenge.get("flagCount") or challenge.get("flag_count"))
    correct = _int(challenge.get("correctFlagCount") or challenge.get("correct_flag_count"))
    return total > 0 and correct >= total


def _addresses(environment: dict[str, Any]) -> list[str]:
    endpoints = environment.get("endpoints") or []
    addresses = [str(item) for item in endpoints if item]
    if not addresses:
        address = environment.get("address")
        if address:
            addresses = [str(address)]
    return addresses


def _retryable(err: PlatformError) -> bool:
    return err.status in (409, 429) or err.code in (
        "environment_limit",
        "rate_limited",
        "conflict",
    )


def _segment(value: str) -> str:
    cleaned = str(value).strip()
    if not cleaned or "/" in cleaned or "?" in cleaned or "#" in cleaned:
        raise HarnessError("cyberarena api: attempt id is malformed")
    return cleaned


def _object(value: Any, what: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise HarnessError(f"cyberarena api: {what} response is not an object")
    return value


def _int(value: Any) -> int:
    if isinstance(value, bool):
        return 0
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    return 0
