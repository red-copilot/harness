"""External command verifier.

Python port of ``verify/command.go``. A verifier is a required negative check:
it receives one JSON object on stdin (run id, task, target binding, evidence
directory and the board's claims) and must answer with a harness ``Verdict``
JSON object on stdout. Any non-zero exit, timeout, oversized output or
unparseable verdict fails closed with a :class:`~red_harness.core.HarnessError`.

Trust notes
-----------
* The command is always invoked as an argument list; ``shell=True`` is never
  used.
* Secret values referenced by ``env`` are passed through the child environment,
  never through the persisted binding digest. The digest covers env *keys*
  only, so secret rotation does not invalidate a resume.
"""

from __future__ import annotations

import hashlib
import json
import os
import subprocess
import tempfile
from dataclasses import dataclass, field, fields
from datetime import datetime, timezone
from typing import Any, Optional

from ..core import ClaimVerdict, HarnessError, Verdict

__all__ = [
    "Command",
    "DEFAULT_TIMEOUT_SECONDS",
    "MAX_STDERR_BYTES",
    "MAX_VERDICT_BYTES",
]

#: Go's ``60 * time.Second`` default.
DEFAULT_TIMEOUT_SECONDS = 60.0

#: A verifier verdict is a small JSON object; anything larger is malformed and
#: fails closed instead of being buffered without bound.
MAX_VERDICT_BYTES = 1 << 20  # 1 MiB

#: Stderr is only used for diagnostics, so it is bounded tightly.
MAX_STDERR_BYTES = 64 << 10  # 64 KiB


@dataclass
class Command:
    """An external verifier command (Go ``verify.Command``).

    ``timeout`` is seconds (the Python port represents Go durations as
    seconds). ``env`` is a list of ``KEY=value`` entries appended to the
    inherited environment, matching Go's ``exec.Cmd.Env``.
    """

    path: str = ""
    args: list[str] = field(default_factory=list)
    dir: str = ""
    env: list[str] = field(default_factory=list)
    timeout: float = 0.0

    def verify(self, request: Any, ctx: Any = None) -> Verdict:
        """Run the verifier and return its verdict, or raise ``HarnessError``."""

        if not self.path:
            raise HarnessError("verifier command path is required")
        timeout = self._timeout_seconds(ctx)
        payload = _request_payload(request)
        env = os.environ.copy()
        for entry in self.env:
            key, sep, value = entry.partition("=")
            # Go appends KEY=value entries; a bare key inherits the parent value.
            if sep:
                env[key] = value
            else:
                env[key] = os.environ.get(key, "")

        with tempfile.TemporaryFile() as stdout, tempfile.TemporaryFile() as stderr:
            try:
                # ``subprocess.run`` with an argument list; output goes to
                # bounded temporary files so a hostile verifier cannot exhaust
                # memory, and the timeout kills a wedged process.
                completed = subprocess.run(
                    [self.path, *self.args],
                    input=payload,
                    stdout=stdout,
                    stderr=stderr,
                    cwd=self.dir or None,
                    env=env,
                    timeout=timeout,
                    check=False,
                )
            except subprocess.TimeoutExpired as err:
                raise HarnessError(
                    f"verifier process: timed out after {timeout:g}s"
                ) from err
            except OSError as err:
                raise HarnessError(f"verifier process: {err}") from err

            stdout.seek(0, os.SEEK_END)
            stdout_size = stdout.tell()
            stderr.seek(0, os.SEEK_END)
            stdout.seek(0)
            raw = stdout.read(MAX_VERDICT_BYTES + 1)
            stderr.seek(0)
            err_text = stderr.read(MAX_STDERR_BYTES + 1)

        if completed.returncode != 0:
            detail = err_text.decode("utf-8", "replace").strip()
            detail = self._redact_diagnostic(detail, self.redaction_values())
            message = f"verifier process: exit status {completed.returncode}"
            if detail:
                message += f": {detail}"
            raise HarnessError(message)
        if stdout_size > MAX_VERDICT_BYTES:
            raise HarnessError(
                "verifier returned oversized output "
                f"({stdout_size} bytes > {MAX_VERDICT_BYTES})"
            )
        try:
            decoded = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError) as err:
            raise HarnessError(f"verifier returned invalid JSON: {err}") from err
        return _decode_verdict(decoded)

    @classmethod
    def from_dict(cls, data: Any) -> "Command":
        """Decode the declarative ``verifier:`` block.

        Go unmarshals into exported field names case-insensitively; unknown
        keys fail closed so a typo cannot silently disable the check.
        """
        if not isinstance(data, dict):
            raise HarnessError("verifier must be a mapping")
        allowed = {"path", "args", "dir", "env", "timeout"}
        unknown = sorted(set(data) - allowed)
        if unknown:
            raise HarnessError(f"verifier: unknown field {unknown[0]!r}")
        path = data.get("path") or ""
        if not path:
            raise HarnessError("verifier path is required")
        timeout = data.get("timeout", 0)
        if isinstance(timeout, str):
            timeout = _duration_seconds(timeout)
        elif isinstance(timeout, (int, float)):
            timeout = float(timeout) / 1e9
        else:
            timeout = 0.0
        return cls(
            path=str(path),
            args=[str(item) for item in (data.get("args") or [])],
            dir=str(data.get("dir") or ""),
            env=[str(item) for item in (data.get("env") or [])],
            timeout=timeout,
        )

    def redaction_values(self, environ: Optional[dict[str, str]] = None) -> list[str]:
        """Return effective environment values that may be echoed by this verifier."""
        source = os.environ if environ is None else environ
        values: list[str] = []
        for entry in self.env:
            key, sep, value = entry.partition("=")
            effective = value if sep else source.get(key, "")
            if effective:
                values.append(effective)
        return values

    @staticmethod
    def _redact_diagnostic(text: str, values: list[str]) -> str:
        for value in sorted(set(values), key=len, reverse=True):
            if value:
                text = text.replace(value, "[REDACTED]")
        return text

    def binding_digest(self) -> str:
        """Stable identity of the adapter configuration resume must re-bind.

        Covers the command shape and referenced environment *keys*, never the
        values, so secret rotation does not invalidate a resume.
        """

        keys = sorted(entry.partition("=")[0] for entry in self.env)
        payload: dict[str, Any] = {"path": self.path}
        if self.args:
            payload["args"] = list(self.args)
        if self.dir:
            payload["dir"] = self.dir
        if keys:
            payload["env_keys"] = keys
        if self.timeout:
            payload["timeout"] = int(round(self.timeout * 1_000_000_000))
        encoded = json.dumps(
            payload,
            sort_keys=False,
            separators=(",", ":"),
            ensure_ascii=False,
            allow_nan=False,
        ).encode("utf-8")
        return hashlib.sha256(encoded).hexdigest()

    def _timeout_seconds(self, ctx: Any) -> float:
        timeout = self.timeout
        if timeout <= 0:
            timeout = DEFAULT_TIMEOUT_SECONDS
        remaining = _ctx_remaining(ctx)
        if remaining is not None and remaining < timeout:
            return max(0.0, remaining)
        return timeout


def _ctx_remaining(ctx: Any) -> Optional[float]:
    """Best-effort remaining-seconds view of a Python cancellation context."""

    if ctx is None:
        return None
    if isinstance(ctx, bool):
        return None
    if isinstance(ctx, (int, float)):
        return float(ctx)
    for name in ("remaining_seconds", "remaining"):
        attr = getattr(ctx, name, None)
        if attr is None:
            continue
        value = attr() if callable(attr) else attr
        if isinstance(value, (int, float)):
            return float(value)
    return None


def _request_payload(request: Any) -> bytes:
    task = getattr(request, "task", None)
    target = getattr(request, "target", None)
    claims = getattr(request, "claims", None) or []

    task_json: dict[str, Any] = {"id": "", "objective": ""}
    if task is not None:
        task_json = {"id": str(getattr(task, "id", "") or ""),
                     "objective": str(getattr(task, "objective", "") or "")}
        accept_pattern = getattr(task, "accept_pattern", "") or ""
        if accept_pattern:
            task_json["accept_pattern"] = accept_pattern

    target_json = _target_payload(target)
    payload: dict[str, Any] = {
        "run_id": str(getattr(request, "run_id", "") or ""),
        "task": task_json,
        "target": target_json,
        "evidence_dir": str(getattr(request, "evidence_dir", "") or ""),
    }
    if claims:
        payload["claims"] = [_claim_payload(claim) for claim in claims]
    return json.dumps(
        payload,
        sort_keys=False,
        separators=(",", ":"),
        ensure_ascii=False,
        allow_nan=False,
    ).encode("utf-8")


def _target_payload(target: Any) -> dict[str, Any]:
    if target is None:
        return {"target_id": "", "isolation": ""}
    out: dict[str, Any] = {
        "target_id": str(getattr(target, "target_id", "") or ""),
        "isolation": str(getattr(target, "isolation", "") or ""),
    }
    addresses = getattr(target, "addresses", None) or []
    if addresses:
        out["addresses"] = list(addresses)
    runtime = getattr(target, "runtime", None)
    if runtime is not None:
        out["runtime"] = _runtime_payload(runtime)
    return out


def _runtime_payload(runtime: Any) -> dict[str, Any]:
    out: dict[str, Any] = {}
    for key in (
        "container_name",
        "network",
        "egress_proxy",
        "compose_project",
        "compose_file",
        "compose_override",
    ):
        value = getattr(runtime, key, "") or ""
        if value:
            out[key] = value
    return out


def _claim_payload(claim: Any) -> dict[str, Any]:
    out: dict[str, Any] = {
        "id": str(getattr(claim, "id", "") or ""),
        "run_id": str(getattr(claim, "run_id", "") or ""),
        "task_id": str(getattr(claim, "task_id", "") or ""),
        "kind": str(getattr(claim, "kind", "") or ""),
        "description": str(getattr(claim, "description", "") or ""),
    }
    source_intent_id = getattr(claim, "source_intent_id", "") or ""
    if source_intent_id:
        out["source_intent_id"] = source_intent_id
    observation_ids = getattr(claim, "observation_ids", None) or []
    if observation_ids:
        out["observation_ids"] = list(observation_ids)
    artifact_ids = getattr(claim, "artifact_ids", None) or []
    if artifact_ids:
        out["artifact_ids"] = list(artifact_ids)
    created_at = getattr(claim, "created_at", None)
    out["created_at"] = _rfc3339(created_at)
    return out


def _rfc3339(value: Optional[datetime]) -> str:
    if value is None:
        # Go's zero time.Time encoding.
        return "0001-01-01T00:00:00Z"
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc).isoformat().replace("+00:00", "Z")


_VERDICT_BOOL_FIELDS = ("success", "complete")
_VERDICT_INT_FIELDS = ("level",)


def _verdict_bool(value: Any, name: str) -> Optional[bool]:
    """A verdict flag must be a JSON boolean; anything else fails closed.

    ``"false"`` is a non-empty string and therefore truthy, so coercing it
    silently would let a verifier that returned a refusal be recorded as a
    success. That is the one decision this adapter exists to protect.
    """
    if value is None:
        return None if name == "complete" else False
    if not isinstance(value, bool):
        raise HarnessError(
            f"verifier returned invalid verdict: {name} must be a JSON boolean, "
            f"got {type(value).__name__}"
        )
    return value


def _verdict_int(value: Any, name: str) -> int:
    if isinstance(value, bool) or not isinstance(value, int):
        raise HarnessError(
            f"verifier returned invalid verdict: {name} must be an integer, "
            f"got {type(value).__name__}"
        )
    return value


def _decode_verdict(decoded: Any) -> Verdict:
    if not isinstance(decoded, dict):
        raise HarnessError(
            "verifier returned invalid JSON: verdict must be a JSON object"
        )
    allowed = {f.name for f in fields(Verdict)}
    values = {key: value for key, value in decoded.items() if key in allowed}
    if "success" not in values:
        raise HarnessError("verifier returned invalid verdict: success is required")
    values["success"] = _verdict_bool(values["success"], "success")
    if values.get("complete") is not None:
        values["complete"] = _verdict_bool(values["complete"], "complete")
    if "level" in values:
        values["level"] = _verdict_int(values["level"], "level")
    claims = values.get("claims")
    if isinstance(claims, list):
        claim_fields = {f.name for f in fields(ClaimVerdict)}
        decoded_claims: list[Any] = []
        for item in claims:
            if not isinstance(item, dict):
                decoded_claims.append(item)
                continue
            claim_values = {k: v for k, v in item.items() if k in claim_fields}
            if "claim_id" in claim_values and not isinstance(claim_values["claim_id"], str):
                raise HarnessError(
                    "verifier returned invalid verdict: claim_id must be a string"
                )
            if "level" in claim_values:
                claim_values["level"] = _verdict_int(claim_values["level"], "claim level")
            decoded_claims.append(ClaimVerdict(**claim_values))
        values["claims"] = decoded_claims
    try:
        return Verdict(**values)
    except TypeError as err:
        raise HarnessError(f"verifier returned invalid verdict: {err}") from err


def _duration_seconds(value: str) -> float:
    import re

    units = {"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "ms": 1e-3, "s": 1.0, "m": 60.0, "h": 3600.0}
    total = 0.0
    pos = 0
    pattern = re.compile(r"([0-9]*\.?[0-9]+)(ns|us|µs|ms|s|m|h)")
    for match in pattern.finditer(value.strip()):
        if match.start() != pos:
            raise HarnessError(f"invalid verifier timeout {value!r}")
        total += float(match.group(1)) * units[match.group(2)]
        pos = match.end()
    if pos != len(value.strip()):
        raise HarnessError(f"invalid verifier timeout {value!r}")
    return total
