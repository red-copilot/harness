"""Self-contained Run report projection.

Port of ``internal/report/report.go``. It operates only on already-redacted
read-model values: the store never hands it a raw secret.
"""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from datetime import datetime, timezone
from typing import Any, Optional

from .core import (
    ClaimKind,
    EdgeRel,
    NodeKind,
    VerificationLevel,
    dataclass_dict,
)
from .journal import RecordType, decode_record


@dataclass
class ChainStatus:
    run_id: str = ""
    ok: bool = False
    head_seq: int = 0
    head_hash: str = ""
    manifest_digest: str = ""
    records: int = 0
    verified_at: str = ""
    error: str = ""

    def to_dict(self) -> dict:
        return dataclass_dict(self)


@dataclass
class RunRecord:
    """The read-model fields the report needs, independent of storage schema."""

    id: str
    phase: str
    outcome: str = ""
    error: str = ""
    spec: Any = None
    created_at: Optional[datetime] = None


@dataclass
class Input:
    run: RunRecord
    board: Any
    verdict: Any = None
    chain: ChainStatus = field(default_factory=ChainStatus)
    generated_at: datetime = field(default_factory=lambda: datetime.now(timezone.utc))
    min_level: int = VerificationLevel.NONE
    level: int = VerificationLevel.NONE
    claims: list[Any] = field(default_factory=list)


def build_input(
    run: RunRecord,
    board: Any,
    records: list[Any],
    verdict: Any,
    state: Any,
    manifest: Any,
    chain_ok: bool,
) -> Input:
    level, claims = levels_from_journal(records)
    result = Input(
        run=run,
        board=board,
        verdict=verdict,
        generated_at=datetime.now(timezone.utc),
        level=level,
        claims=claims,
    )
    if state is not None:
        result.chain.head_seq = state.head_seq
        result.chain.head_hash = state.head_hash
        result.chain.records = int(state.head_seq)
    result.chain.ok = chain_ok
    if not chain_ok:
        result.chain.error = "journal chain verification failed"
    if manifest is not None:
        result.min_level = _min_level_for_success(manifest)
    return result


def _min_level_for_success(manifest: Any) -> int:
    policy = getattr(manifest, "policy", None)
    if policy is None:
        return VerificationLevel.NONE
    if hasattr(policy, "min_level_for_success"):
        return policy.min_level_for_success()
    verification = getattr(policy, "verification", None)
    return getattr(verification, "min_level_for_success", 0) if verification else 0


def levels_from_journal(records: list[Any]) -> tuple[int, list[Any]]:
    """Verification level and per-claim judgements from the last
    run.finalized record; old journals carry neither."""
    for record in reversed(records):
        if record.type != RecordType.RUN_FINALIZED:
            continue
        try:
            payload = decode_record(record)
        except Exception:  # noqa: BLE001 - a damaged final record yields none
            return VerificationLevel.NONE, []
        return (
            int(payload.get("verification_level") or 0),
            payload.get("verdict_claims") or [],
        )
    return VerificationLevel.NONE, []


@dataclass
class Finding:
    claim_id: str
    kind: str
    description: str
    level: int = VerificationLevel.NONE
    level_name: str = "none"
    status: str = ""
    observation_ids: list[str] = field(default_factory=list)
    artifact_ids: list[str] = field(default_factory=list)
    note: str = ""

    def to_dict(self) -> dict:
        return dataclass_dict(self)


FINDING_CONFIRMED = "confirmed"
FINDING_NEEDS_REVIEW = "needs_review"


def findings(inp: Input) -> list[Finding]:
    levels = {_field(claim, "claim_id"): claim for claim in inp.claims}
    out: list[Finding] = []
    for claim in inp.board.claims:
        if claim.kind not in (ClaimKind.FINDING, ClaimKind.NEGATIVE):
            continue
        finding = Finding(
            claim_id=claim.id,
            kind=claim.kind,
            description=claim.description,
            observation_ids=list(claim.observation_ids),
            artifact_ids=list(claim.artifact_ids),
        )
        entry = levels.get(claim.id)
        if entry is not None:
            finding.level = int(_field(entry, "level") or 0)
            finding.note = _field(entry, "note") or ""
        elif not inp.claims:
            finding.level = inp.level
        verdict = inp.verdict
        confirmed = (
            verdict is not None
            and bool(getattr(verdict, "success", False))
            and bool(claim.observation_ids)
            and bool(claim.artifact_ids)
            and finding.level >= inp.min_level
        )
        finding.status = FINDING_CONFIRMED if confirmed else FINDING_NEEDS_REVIEW
        finding.level_name = VerificationLevel.name(finding.level)
        out.append(finding)
    return out


def markdown(inp: Input) -> bytes:
    lines: list[str] = []
    lines.append(f"# 行动报告：{inp.run.id}\n\n")
    lines.append(f"- 生成时间：{_rfc3339(inp.generated_at)}\n")
    lines.append(f"- 任务：{_or_dash(_task_id(inp.run))}\n")
    lines.append(f"- 目标：{_or_dash(_target_id(inp.run))}\n")
    lines.append(f"- 阶段：{_or_dash(inp.run.phase)}\n")
    lines.append(f"- 结果：{_or_dash(inp.run.outcome)}\n")
    if inp.run.error:
        lines.append(f"- 错误：{inp.run.error}\n")
    lines.append("\n## 结论\n\n")
    if inp.verdict is None:
        lines.append("无 verdict。\n")
    else:
        lines.append(f"- 权威：{_or_dash(getattr(inp.verdict, 'authority', ''))}\n")
        lines.append(f"- 成功：{'true' if getattr(inp.verdict, 'success', False) else 'false'}\n")
        score = getattr(inp.verdict, "score", 0.0) or 0.0
        if score != 0:
            lines.append(f"- 评分：{score:.0f}\n")
        message = getattr(inp.verdict, "message", "") or ""
        if message:
            lines.append(f"- 说明：{message}\n")

    lines.append("\n## Goal 与证明\n\n")
    goal_count = 0
    for node in inp.board.nodes:
        if node.kind != NodeKind.GOAL:
            continue
        goal_count += 1
        line = f"- {node.id}（{node.state}）"
        if node.reason:
            line += f"：{node.reason}"
        lines.append(line + "\n")
        for edge in inp.board.edges:
            if edge.rel != EdgeRel.PROVES or edge.to_id != node.id:
                continue
            trace = f"  - proves ← {edge.from_id}"
            claim = _claim_for_node(inp.board, edge.from_id)
            if claim is not None:
                trace += f"（claim {claim.id}）"
                if claim.artifact_ids:
                    trace += " artifacts=" + ",".join(claim.artifact_ids)
            lines.append(trace + "\n")
    if goal_count == 0:
        lines.append("无 goal 节点。\n")

    lines.append("\n## Findings\n\n")
    rows = findings(inp)
    if not rows:
        lines.append("无 finding。\n")
    else:
        lines.append("| Claim | 类型 | 等级 | 状态 | 证据链 |\n|---|---|---|---|---|\n")
        for finding in rows:
            lines.append(
                f"| {finding.claim_id} | {finding.kind} | {finding.level_name} | "
                f"{finding.status} | {_finding_trace(finding)} |\n"
            )

    lines.append("\n## 证据\n\n")
    if not inp.board.artifacts:
        lines.append("无归档证据。\n")
    else:
        lines.append("| 名称 | 媒体类型 | 大小 | SHA-256 |\n|---|---|---:|---|\n")
        for artifact in inp.board.artifacts:
            lines.append(
                f"| {_escape_pipes(artifact.name)} | {artifact.media_type} | "
                f"{artifact.size} | `{artifact.sha256}` |\n"
            )

    lines.append("\n## 审计链\n\n")
    lines.append(f"- 校验通过：{'true' if inp.chain.ok else 'false'}\n")
    lines.append(f"- head_seq：{inp.chain.head_seq}\n")
    if inp.chain.head_hash:
        lines.append(f"- head_hash：`{inp.chain.head_hash}`\n")
    lines.append(f"- 记录数：{inp.chain.records}\n")
    if inp.chain.error:
        lines.append(f"- 错误：{inp.chain.error}\n")
    return "".join(lines).encode("utf-8")


def json_bytes(inp: Input) -> bytes:
    document = {
        "generated_at": _rfc3339(inp.generated_at),
        "run_id": inp.run.id,
        "task_id": _task_id(inp.run),
        "target_id": _target_id(inp.run),
        "phase": inp.run.phase,
        "outcome": inp.run.outcome,
        "error": inp.run.error,
        "verdict": dataclass_dict(inp.verdict) if inp.verdict is not None else None,
        "verification_level": VerificationLevel.name(inp.level),
        "min_level_for_success": VerificationLevel.name(inp.min_level),
        "findings": [finding.to_dict() for finding in findings(inp)],
        "goals": [goal.to_dict() for goal in _goals(inp.board)],
        "artifacts": [dataclass_dict(artifact) for artifact in inp.board.artifacts],
        "chain": inp.chain.to_dict(),
    }
    return json.dumps(document, indent=2, sort_keys=True, default=str).encode("utf-8")


@dataclass
class Proof:
    evidence_id: str
    claim_id: str = ""
    artifact_ids: list[str] = field(default_factory=list)

    def to_dict(self) -> dict:
        return dataclass_dict(self)


@dataclass
class GoalReport:
    id: str
    state: str
    reason: str = ""
    proofs: list[Proof] = field(default_factory=list)

    def to_dict(self) -> dict:
        return dataclass_dict(self)


def _goals(board: Any) -> list[GoalReport]:
    out: list[GoalReport] = []
    for node in board.nodes:
        if node.kind != NodeKind.GOAL:
            continue
        entry = GoalReport(id=node.id, state=node.state, reason=node.reason)
        for edge in board.edges:
            if edge.rel != EdgeRel.PROVES or edge.to_id != node.id:
                continue
            proof = Proof(evidence_id=edge.from_id)
            claim = _claim_for_node(board, edge.from_id)
            if claim is not None:
                proof.claim_id = claim.id
                proof.artifact_ids = list(claim.artifact_ids)
            entry.proofs.append(proof)
        out.append(entry)
    return out


def _claim_for_node(board: Any, node_id: str):
    for claim in board.claims:
        if claim.id == node_id:
            return claim
    return None


def _field(value: Any, name: str) -> Any:
    if isinstance(value, dict):
        return value.get(name)
    return getattr(value, name, None)


def _task_id(run: RunRecord) -> str:
    spec = run.spec
    if not spec:
        return ""
    if isinstance(spec, (bytes, bytearray)):
        try:
            spec = json.loads(spec)
        except (ValueError, UnicodeError):
            return ""
    if isinstance(spec, dict):
        return str((spec.get("task") or {}).get("id") or "")
    return ""


def _target_id(run: RunRecord) -> str:
    spec = run.spec
    if not spec:
        return ""
    if isinstance(spec, (bytes, bytearray)):
        try:
            spec = json.loads(spec)
        except (ValueError, UnicodeError):
            return ""
    if isinstance(spec, dict):
        return str((spec.get("target") or {}).get("id") or "")
    return ""


def _or_dash(value: str) -> str:
    return value or "—"


def _escape_pipes(value: str) -> str:
    return value.replace("|", "\\|")


def _finding_trace(finding: Finding) -> str:
    if not finding.observation_ids and not finding.artifact_ids:
        return "—"
    trace = ",".join(finding.observation_ids)
    if finding.artifact_ids:
        trace += " → " + ",".join(finding.artifact_ids)
    return _escape_pipes(trace)


def _rfc3339(value: datetime) -> str:
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
