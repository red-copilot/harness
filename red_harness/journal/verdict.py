"""Final verdict snapshots and legacy digest reconstruction."""

import json
from dataclasses import dataclass, replace
from typing import Any

from ..core import (
    CorruptJournal,
    HarnessError,
    Verdict,
    canonical_json,
    dataclass_dict,
    sha256_hex,
)
from ..records import RunFinalizedRecord, decode_payload


@dataclass(frozen=True)
class FinalVerdict:
    finalization: str
    digest: str
    verdict: Verdict | None = None


def verdict_snapshot(verdict: Verdict) -> dict[str, Any]:
    if isinstance(verdict.evidence, (bytes, bytearray)):
        verdict = replace(verdict, evidence=json.loads(verdict.evidence))
    snapshot = dataclass_dict(verdict)
    if verdict.complete is False:
        snapshot["complete"] = False
    if verdict.evidence is not None:
        snapshot["evidence"] = dataclass_dict(verdict.evidence)
    return snapshot


def verdict_digest(verdict: Verdict) -> str:
    return sha256_hex(canonical_json(verdict_snapshot(verdict)))


def decode_verdict(snapshot: Any) -> Verdict:
    if not isinstance(snapshot, dict):
        raise CorruptJournal("invalid final verdict snapshot")
    verdict = decode_payload(Verdict, snapshot, "final verdict")
    if "score" in snapshot:
        verdict.score = snapshot["score"]
    if canonical_json(verdict_snapshot(verdict)) != canonical_json(snapshot):
        raise CorruptJournal("invalid final verdict snapshot fields")
    return verdict


def restore_verdict(projected: Verdict, payload: dict[str, Any], digest: str) -> FinalVerdict:
    """Match the stored digest without imposing a new canonical form on legacy runs."""
    if "verdict" in payload or "verdict_sha256" in payload:
        try:
            verdict = decode_verdict(payload.get("verdict"))
            projection = (
                verdict.success == projected.success
                and verdict.authority == projected.authority
                and float(verdict.score) == projected.score
                and verdict.message == projected.message
                and canonical_json(verdict.evidence) == canonical_json(projected.evidence)
            )
            terminal = decode_payload(RunFinalizedRecord, payload, "final verdict")
            if (
                projection
                and terminal.verification_level == verdict.level
                and terminal.verdict_claims == verdict.claims
                and digest == payload.get("verdict_sha256") == verdict_digest(verdict)
            ):
                return FinalVerdict("verified", "verified", verdict)
        except (HarnessError, ValueError, TypeError, OverflowError):
            pass
        return FinalVerdict("verified", "invalid")

    terminal = decode_payload(RunFinalizedRecord, payload, "legacy final verdict")
    verdict = replace(projected, level=terminal.verification_level, claims=terminal.verdict_claims)
    if sha256_hex(canonical_json(verdict)) == digest:
        return FinalVerdict("verified", "verified", verdict)
    if isinstance(verdict.score, float) and verdict.score.is_integer():
        integer_score = replace(verdict, score=int(verdict.score))
        if sha256_hex(canonical_json(integer_score)) == digest:
            return FinalVerdict("verified", "verified", integer_score)
    return FinalVerdict("verified", "legacy_unverifiable", verdict)
