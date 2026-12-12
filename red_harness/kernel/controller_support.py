"""Pure helpers shared by the Run controller mixins: budgets, graph and evidence checks."""

from __future__ import annotations

import copy
import json
from typing import Any, Optional

from ..core import (
    MAX_FACT_VALUE_BYTES,
    Claim,
    ClaimKind,
    ClaimVerdict,
    EdgeRel,
    IntentAttemptPhase,
    Node,
    NodeKind,
    NodeState,
    Usage,
    Verdict,
    VerificationLevel,
    canonical_json,
    sha256_hex,
)
from ..engine.util import truncate_utf8
from ..journal import node_claim_id
from ..redaction import _redact_evidence
from .controller_types import ControllerError


# --- module helpers -----------------------------------------------------------
def budget_breach(budget: Any, used: Usage) -> Optional[BaseException]:
    total_tokens = used.total_tokens
    if total_tokens == 0:
        total_tokens = used.input_tokens + used.output_tokens
    if budget.max_tokens > 0 and total_tokens > budget.max_tokens:
        return ControllerError(
            f"token budget exceeded: {total_tokens} > {budget.max_tokens}"
        )
    if budget.max_model_calls > 0 and used.model_calls > budget.max_model_calls:
        return ControllerError(
            f"model call budget exceeded: {used.model_calls} > {budget.max_model_calls}"
        )
    if budget.max_tool_calls > 0 and used.tool_calls > budget.max_tool_calls:
        return ControllerError(
            f"tool call budget exceeded: {used.tool_calls} > {budget.max_tool_calls}"
        )
    if budget.max_cost_usd > 0 and used.cost_usd > budget.max_cost_usd:
        return ControllerError(
            f"cost budget exceeded: {used.cost_usd:.4f} > {budget.max_cost_usd:.4f}"
        )
    return None


def _situation_signature(board: Any) -> str:
    findings = 0
    hints = 0
    met_goals = 0
    total_goals = 0
    settled = 0
    for claim in board.claims:
        if claim.kind in (ClaimKind.FINDING, ClaimKind.NEGATIVE):
            findings += 1
    for attempt in board.attempts:
        if attempt.phase != IntentAttemptPhase.RUNNING:
            settled += 1
    for node in board.nodes:
        if node.kind == NodeKind.HINT:
            hints += 1
        elif node.kind == NodeKind.GOAL:
            total_goals += 1
            if node.state == NodeState.MET:
                met_goals += 1
    return (
        f"findings={findings} hints={hints} goals={met_goals}/{total_goals} "
        f"settled={settled}"
    )


def _node_has_provenance(board: Any, node: Node) -> bool:
    claim_id = node_claim_id(node)
    if not claim_id:
        return False
    _index, claim = board.find_claim(claim_id)
    if claim is None:
        return False
    return bool(claim.observation_ids or claim.artifact_ids)


def _claim_has_confirmed_evidence_node(board: Any, claim_id: str) -> bool:
    for node in board.nodes:
        if node.kind not in (NodeKind.FACT, NodeKind.FINDING):
            continue
        if node.state != NodeState.CONFIRMED:
            continue
        if node_claim_id(node) != claim_id:
            continue
        if _node_has_provenance(board, node):
            return True
    return False


def _graph_verification(board: Any) -> tuple[int, list[ClaimVerdict]]:
    """Derive the evidence level of an in-graph success.

    A claim backed by archived artifacts is "observed"; a claim with
    observations but no artifacts is only "executed". The verdict takes the
    weakest proving claim, so one thin proof cannot be averaged away by
    stronger ones.
    """
    level = VerificationLevel.NONE
    first = True
    seen: set[str] = set()
    nodes = {node.id: node for node in board.nodes}
    claims_by_id = {claim.id: claim for claim in board.claims}
    claims: list[ClaimVerdict] = []
    for edge in board.edges:
        if edge.rel != EdgeRel.PROVES:
            continue
        node = nodes.get(edge.from_id)
        if node is None:
            continue
        claim_id = node_claim_id(node)
        if not claim_id or claim_id in seen:
            continue
        seen.add(claim_id)
        claim_level = VerificationLevel.NONE
        claim = claims_by_id.get(claim_id)
        if claim is not None:
            if claim.artifact_ids and claim.observation_ids:
                claim_level = VerificationLevel.OBSERVED
            elif claim.observation_ids:
                claim_level = VerificationLevel.EXECUTED
        claims.append(
            ClaimVerdict(claim_id=claim_id, level=claim_level, note="graph proof")
        )
        if first or claim_level < level:
            level = claim_level
            first = False
    return level, claims


def _verdict_digest(verdict: Verdict) -> str:
    try:
        return sha256_hex(canonical_json(verdict))
    except (TypeError, ValueError):
        return ""


def _referenced_observations(report: Any) -> list[Any]:
    if report.claim is None or not report.claim.observation_refs:
        return []
    by_id = {observation.local_id: observation for observation in report.observations}
    return [
        by_id[reference]
        for reference in report.claim.observation_refs
        if reference in by_id
    ]


def _bounded_claims(claims: list[Claim], policy: Any) -> tuple[list[Claim], int, int]:
    """Bound the claim context and report what was dropped.

    The operator's ``max_board_items`` is honoured, not clamped to a constant.
    """
    limit = policy.context.max_board_items
    if limit <= 0:
        limit = 64
    out: list[Claim] = []
    for claim in claims:
        if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
            out.append(claim)
    for claim in claims:
        if len(out) >= limit:
            break
        if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
            continue
        out.append(claim)
    used = 0
    bounded: list[Claim] = []
    max_bytes = policy.context.max_board_bytes
    for claim in out:
        clone = copy.deepcopy(claim)
        clone.description = _truncate(clone.description, policy.context.max_claim_bytes)
        cost = len(clone.description.encode("utf-8")) + len(clone.id.encode("utf-8")) + 32
        if len(bounded) >= 2 and max_bytes > 0 and used + cost > max_bytes:
            continue
        used += cost
        bounded.append(clone)
    return bounded, len(out), len(out) - len(bounded)


_MAX_REASON_FACTS = 32


def _bounded_facts(observations: list[Any]) -> list[Any]:
    """Project observation facts into the planner context, bounded."""
    out: list[Any] = []
    for observation in observations:
        for fact in observation.facts:
            if len(out) >= _MAX_REASON_FACTS:
                return out
            clone = copy.deepcopy(fact)
            clone.value = _truncate(clone.value, MAX_FACT_VALUE_BYTES)
            out.append(clone)
    return out


def _truncate(value: str, limit: int) -> str:
    """Cut *value* to a byte budget without splitting a code point.

    The budgets this serves (``max_claim_bytes``, ``max_board_bytes``, the
    4 KiB hint cap) are bytes, not characters. A character-count cut silently
    triples the budget on CJK text, so the cut is delegated to the same
    UTF-8-aware helper the engine renderers use.
    """
    return truncate_utf8(value, limit)


def _json_object(value: Any) -> Any:
    """Canonical JSON object (Go ``json.RawMessage``) for an opaque payload."""
    return json.loads(canonical_json(value).decode("utf-8"))


def _decode_event_data(native_type: str, data: Any) -> Any:
    if data is None or data == b"" or data == "":
        return None
    if isinstance(data, (bytes, bytearray)):
        try:
            return json.loads(bytes(data).decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise ControllerError(
                f"decode agent event {native_type!r}: {err}"
            ) from err
    if isinstance(data, str):
        try:
            return json.loads(data)
        except ValueError:
            return data
    return data


def _redacted_verdict(redactor: Any, verdict: Optional[Verdict]) -> Optional[Verdict]:
    if verdict is None:
        return None
    out = copy.deepcopy(verdict)
    out.message = redactor.redact(out.message or "")
    if out.evidence is not None and len(out.evidence) > 0:
        out.evidence = _redact_evidence(redactor, out.evidence)
    return out


def _join_errors(errors: list[Optional[BaseException]]) -> Optional[BaseException]:
    present = [error for error in errors if error is not None]
    if not present:
        return None
    if len(present) == 1:
        return present[0]
    return ControllerError("; ".join(str(error) for error in present))


def _call_or_none(target: Any, name: str) -> Any:
    method = getattr(target, name, None)
    if not callable(method):
        return None
    try:
        return method()
    except Exception:  # noqa: BLE001 - optional adapter surface
        return None
