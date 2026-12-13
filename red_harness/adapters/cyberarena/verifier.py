"""Flag verifier: submit archived candidates and trust the platform's read-back.

The verifier only reads :attr:`VerifyRequest.evidence_dir`, which the kernel
materializes from sealed, redacted, hash-verified artifacts. A workspace-born
flag becomes visible there because the kernel harvests ``task.accept_pattern``
matches into evidence, so this adapter never scans a live workspace.

The platform's submission echo is not the verdict (it can say ``correct`` for
a flag recorded as ``rejected``). Acceptance is judged on the platform's own
read-back counts after the submissions, plus an explicit duplicate verdict for
a flag the platform already holds.
"""

from __future__ import annotations

import os
import re
from typing import Any, Iterable, Mapping, Optional

from ...core import (
    HarnessError,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
)
from .config import CyberArenaConfig
from .management import ManagementClient
from .solver import SolverClient

__all__ = ["FlagVerifier", "MAX_CANDIDATES", "MAX_EVIDENCE_BYTES"]

#: A Run rarely has more than a handful of candidate flags; anything beyond
#: this is a scan artifact, not a finding.
MAX_CANDIDATES = 8

#: Bound per-file reads in the evidence directory.
MAX_EVIDENCE_BYTES = 4 << 20

#: Platform submission verdicts that mean "this flag is already accepted".
_ACCEPTED_VERDICTS = ("accepted", "duplicate", "already_submitted", "already_accepted")
_REJECTED_VERDICTS = ("rejected", "invalid", "wrong")


class FlagVerifier:
    """Judge a Run by asking the platform about its archived flag candidates."""

    def __init__(
        self,
        config: CyberArenaConfig,
        *,
        token: str = "",
        client: Optional[Any] = None,
        environ: Optional[Mapping[str, str]] = None,
    ) -> None:
        self.config = config
        self._token = token
        self._client = client
        self._environ = environ

    def client(self) -> Any:
        if self._client is None:
            token = self._token or self.config.resolve_token(self._environ or os.environ)
            if self.config.api == "management":
                self._client = ManagementClient(self.config, token)
            else:
                self._client = SolverClient(self.config, token)
        return self._client

    def binding_digest(self) -> str:
        return self.config.binding_digest()

    def verify(self, request: Any) -> Verdict:
        task = getattr(request, "task", None)
        pattern = str(getattr(task, "accept_pattern", "") or "").strip()
        if not pattern:
            raise HarnessError(
                "cyberarena verifier requires task.accept_pattern so the kernel "
                "harvests candidate flags into evidence"
            )
        try:
            matcher = re.compile(pattern)
        except re.error as err:
            raise HarnessError(f"accept_pattern {pattern!r}: {err}") from err

        challenge_id = self._challenge_id(request)
        evidence_dir = str(getattr(request, "evidence_dir", "") or "")
        candidates = _collect(evidence_dir, matcher)
        if not candidates:
            return Verdict(
                authority=VerdictAuthority.VERIFIER,
                success=False,
                level=VerificationLevel.NONE,
                message="no archived evidence matched the accepted flag shape",
            )

        client = self.client()
        before = self._snapshot(client, challenge_id)
        outcomes: list[str] = []
        duplicates = 0
        for flag in candidates:
            document = self._submit(client, challenge_id, flag)
            verdict = _submission_verdict(document)
            if verdict:
                outcomes.append(verdict)
            if verdict in _ACCEPTED_VERDICTS and verdict != "accepted":
                duplicates += 1
        after = self._snapshot(client, challenge_id)

        correct = _int(after.get("correct"))
        total = _int(after.get("total"))
        baseline = _int(before.get("correct"))
        gained = max(0, correct - baseline)
        accepted = gained + duplicates
        solved = bool(after.get("solved")) or (total > 0 and correct >= total)
        points = after.get("points") or 0
        score = float(points) if solved else 0.0

        if accepted <= 0:
            return Verdict(
                authority=VerdictAuthority.VERIFIER,
                success=False,
                level=VerificationLevel.NONE,
                progress=f"{correct}/{total}" if total else "",
                message=(
                    f"submitted {len(candidates)} candidate(s); platform recorded "
                    f"no accepted flag ({', '.join(outcomes) or 'no verdict'})"
                ),
            )
        return Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=VerificationLevel.REPLAYED,
            score=score,
            complete=solved,
            progress=f"{correct}/{total}" if total else "",
            message=(
                f"platform accepted {accepted} of {len(candidates)} candidate(s) "
                f"({correct}/{total or correct})"
            ),
        )

    # -- helpers -----------------------------------------------------------
    def _challenge_id(self, request: Any) -> str:
        target = getattr(request, "target", None)
        target_id = str(getattr(target, "target_id", "") or "").strip()
        configured = self.config.challenge or target_id
        if not configured:
            raise HarnessError("cyberarena verifier: no challenge is bound")
        if target_id and configured != target_id:
            raise HarnessError(
                f"cyberarena verifier: platform.challenge {configured!r} does not "
                f"match target binding {target_id!r}"
            )
        return configured

    def _snapshot(self, client: Any, challenge_id: str) -> dict[str, Any]:
        if self.config.api == "management":
            row = client.challenge(challenge_id)
            correct = _int(row.get("correctFlagCount"))
            total = _int(row.get("flagCount"))
            return {
                "correct": correct,
                "total": total,
                "solved": total > 0 and correct >= total,
                "points": row.get("points") or row.get("total_score") or 0,
            }
        row = client.challenge(challenge_id)
        return {
            "correct": _int(row.correct_flag_count),
            "total": _int(row.flag_count),
            "solved": bool(row.completed),
            "points": row.points,
        }

    def _submit(self, client: Any, challenge_id: str, flag: str) -> Any:
        if self.config.api == "management":
            return client.submit(challenge_id, flag)
        return client.submit(challenge_id, flag)


def _collect(evidence_dir: str, matcher: "re.Pattern[str]") -> list[str]:
    if not evidence_dir or not os.path.isdir(evidence_dir):
        raise HarnessError("cyberarena verifier: evidence directory is missing")
    found: list[str] = []
    for base, _, names in os.walk(evidence_dir):
        for name in sorted(names):
            if len(found) >= MAX_CANDIDATES:
                return found
            path = os.path.join(base, name)
            try:
                if not os.path.isfile(path) or os.path.getsize(path) > MAX_EVIDENCE_BYTES:
                    continue
                with open(path, "rb") as handle:
                    text = handle.read(MAX_EVIDENCE_BYTES).decode("utf-8", "ignore")
            except OSError:
                continue
            for match in matcher.findall(text):
                value = (
                    match
                    if isinstance(match, str)
                    else next((group for group in match if group), "")
                )
                if value and value not in found:
                    found.append(value)
                    if len(found) >= MAX_CANDIDATES:
                        return found
    return found


def _submission_verdict(document: Any) -> str:
    """Read the platform's recorded verdict from a submission response."""

    if not isinstance(document, Mapping):
        return ""
    inner_echo = document.get("echo")
    echo: Mapping[str, Any] = inner_echo if isinstance(inner_echo, Mapping) else document
    inner = echo.get("submission")
    submission: Mapping[str, Any] = inner if isinstance(inner, Mapping) else {}
    for source in (submission, echo):
        value = str(source.get("verdict") or "").strip().lower()
        if value:
            return value
        code = str(source.get("code") or "").strip().lower()
        if code in _ACCEPTED_VERDICTS or code in _REJECTED_VERDICTS:
            return code
    return ""


def _int(value: Any) -> int:
    if isinstance(value, bool):
        return 0
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    return 0


def unique(values: Iterable[str]) -> list[str]:
    seen: set[str] = set()
    ordered: list[str] = []
    for value in values:
        if value in seen:
            continue
        seen.add(value)
        ordered.append(value)
    return ordered
