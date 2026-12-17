"""Strict decoding of the ``target.platform`` block and its binding digest."""

from __future__ import annotations

import hashlib
import json
import math
import os
from dataclasses import dataclass
from typing import Any, Mapping, Optional

from ...core import HarnessError

__all__ = [
    "CyberArenaConfig",
    "DEFAULT_MANAGEMENT_BASE",
    "DEFAULT_REQUEST_TIMEOUT",
    "DEFAULT_START_TIMEOUT",
    "DEFAULT_WAIT_INTERVAL",
]

#: The public management plane. A solver-plane config must name its own
#: attempt-local base URL, because it is only reachable through the tunnel.
DEFAULT_MANAGEMENT_BASE = "https://cyber-arena.chaitin.cn"

DEFAULT_REQUEST_TIMEOUT = 30.0
DEFAULT_START_TIMEOUT = 600.0
DEFAULT_WAIT_INTERVAL = 2.0

_API_PLANES = ("solver", "management")

_KEYS = {
    "api",
    "base_url",
    "token_env",
    "attempt",
    "challenge",
    "start_timeout",
    "close_timeout",
    "request_timeout",
    "wait_interval",
}


@dataclass
class CyberArenaConfig:
    """One attempt bound to one challenge.

    ``api`` selects which plane the provisioner and verifier talk to.
    ``attempt`` is the attempt identity that authorizes the work; the
    composition root requires it to equal ``scope.authorization_ref`` so a
    resume cannot silently point at a different attempt. ``challenge`` is the
    target id this Run drives.
    """

    api: str = "solver"
    base_url: str = ""
    token_env: str = ""
    attempt: str = ""
    challenge: str = ""
    start_timeout: float = DEFAULT_START_TIMEOUT
    close_timeout: float = DEFAULT_REQUEST_TIMEOUT
    request_timeout: float = DEFAULT_REQUEST_TIMEOUT
    wait_interval: float = DEFAULT_WAIT_INTERVAL

    @classmethod
    def from_dict(cls, data: Any, where: str = "target.platform") -> "CyberArenaConfig":
        if not isinstance(data, dict):
            raise HarnessError(f"{where} must be a mapping")
        unknown = sorted(set(data) - _KEYS)
        if unknown:
            raise HarnessError(f"{where}: unknown field {unknown[0]!r}")
        api = _text(data.get("api"), where, "api") or "solver"
        if api not in _API_PLANES:
            raise HarnessError(
                f"{where}: api {api!r} is unsupported (choose {' or '.join(_API_PLANES)})"
            )
        base_url = _text(data.get("base_url"), where, "base_url")
        if not base_url and api == "management":
            base_url = DEFAULT_MANAGEMENT_BASE
        if not base_url:
            raise HarnessError(f"{where}: base_url is required for the solver plane")
        if "://" not in base_url:
            raise HarnessError(f"{where}: base_url must be an absolute http(s) URL")
        scheme = base_url.split("://", 1)[0].lower()
        if scheme not in ("http", "https"):
            raise HarnessError(f"{where}: base_url scheme {scheme!r} is unsupported")
        if api == "management" and scheme != "https":
            raise HarnessError(f"{where}: management API requires https")
        token_env = _text(data.get("token_env"), where, "token_env")
        if not token_env:
            raise HarnessError(f"{where}: token_env is required")
        attempt = _text(data.get("attempt"), where, "attempt")
        if not attempt:
            raise HarnessError(f"{where}: attempt is required")
        challenge = _text(data.get("challenge"), where, "challenge")
        return cls(
            api=api,
            base_url=base_url.rstrip("/"),
            token_env=token_env,
            attempt=attempt,
            challenge=challenge,
            start_timeout=_duration(
                data.get("start_timeout"), where, "start_timeout", DEFAULT_START_TIMEOUT
            ),
            close_timeout=_duration(
                data.get("close_timeout"), where, "close_timeout", DEFAULT_REQUEST_TIMEOUT
            ),
            request_timeout=_duration(
                data.get("request_timeout"),
                where,
                "request_timeout",
                DEFAULT_REQUEST_TIMEOUT,
            ),
            wait_interval=_duration(
                data.get("wait_interval"),
                where,
                "wait_interval",
                DEFAULT_WAIT_INTERVAL,
                allow_zero=True,
            ),
        )

    def validate(self) -> None:
        """Reject an unusable binding before any platform I/O."""

        if self.api not in _API_PLANES:
            raise HarnessError(f"unknown cyberarena api {self.api!r}")
        if not self.base_url.strip() or not self.token_env.strip() or not self.attempt.strip():
            raise HarnessError("cyberarena requires base_url, token_env and attempt")
        for name in ("start_timeout", "close_timeout", "request_timeout", "wait_interval"):
            amount = float(getattr(self, name))
            if not math.isfinite(amount) or amount <= 0:
                raise HarnessError(f"cyberarena {name} must be a positive finite duration")

    def resolve_token(self, environ: Optional[Mapping[str, str]] = None) -> str:
        """Return the credential named by ``token_env``.

        A missing or blank credential fails closed: running without it would
        only surface on the first platform call, after an attempt slot may
        already have been spent.
        """

        source = os.environ if environ is None else environ
        value = str(source.get(self.token_env, "") or "").strip()
        if not value:
            raise HarnessError(f"cyberarena: token environment {self.token_env!r} is not set")
        return value

    def binding_digest(self) -> str:
        """Stable identity of the platform binding; never covers the token.

        The credential is addressed by environment *name* so rotation does not
        invalidate a resume and no value can reach the journal.
        """

        payload = {
            "api": self.api,
            "base_url": self.base_url,
            "token_env": self.token_env,
            "attempt": self.attempt,
            "challenge": self.challenge,
        }
        encoded = json.dumps(
            payload, sort_keys=True, separators=(",", ":"), ensure_ascii=False
        ).encode("utf-8")
        return hashlib.sha256(encoded).hexdigest()


def _text(value: Any, where: str, field: str) -> str:
    if value is None:
        return ""
    if not isinstance(value, str):
        raise HarnessError(f"{where}: {field} must be a string")
    return value.strip()


def _duration(
    value: Any, where: str, field: str, default: float, *, allow_zero: bool = False
) -> float:
    if value is None:
        return default
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise HarnessError(f"{where}: {field} must be a number of seconds")
    amount = float(value)
    if not math.isfinite(amount) or amount < 0 or (amount == 0 and not allow_zero):
        raise HarnessError(f"{where}: {field} must be a positive finite duration")
    return amount
