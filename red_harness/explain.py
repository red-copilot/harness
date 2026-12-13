"""Fixed-taxonomy Run failure explanation.

Port of ``internal/report/explain.go``. A class per incident stops being
comparable; comparing failures is the point.
"""

from __future__ import annotations

from dataclasses import dataclass, field

from .core import ClaimKind, Outcome
from .journal import RecordType, decode_record

CLASS_SOLVED = "solved"
CLASS_SCOPE_DENIED = "scope_denied"
CLASS_NO_INTENT = "no_intent"
CLASS_ATTEMPT_FAILED = "attempt_failed"
CLASS_NO_CLAIM = "no_claim"
CLASS_VERIFIER_REJECTED = "verifier_rejected"
CLASS_BUDGET = "budget"
CLASS_STAGNATED = "stagnated"
CLASS_CLEANUP = "cleanup"
CLASS_UNKNOWN = "unknown"


@dataclass
class Explanation:
    run_id: str
    outcome: str = ""
    cls: str = ""
    why: str = ""
    evidence: list[int] = field(default_factory=list)
    next: str = ""

    def to_dict(self) -> dict:
        out = {
            "run_id": self.run_id,
            "outcome": self.outcome,
            "class": self.cls,
            "why": self.why,
            "next": self.next,
        }
        if self.evidence:
            out["evidence"] = self.evidence
        return out


def explain(run_id: str, records: list) -> Explanation:
    counts: dict[str, int] = {}
    first: dict[str, int] = {}
    attempt_error = ""
    final_error = ""
    outcome = ""
    verifier_failed = False
    finding = False
    denied_reason = ""
    cleanup_error = ""
    progress = ""
    budget_error = ""

    watched = {
        RecordType.INTENT_DENIED,
        RecordType.ATTEMPT_FAILED,
        RecordType.CLAIM_CREATED,
        RecordType.RUN_FINALIZED,
        RecordType.CLEANUP_FAILED,
        RecordType.OBJECTIVE_PARTIAL,
        RecordType.BUDGET_REFUSED,
    }
    for record in records:
        counts[record.type] = counts.get(record.type, 0) + 1
        first.setdefault(record.type, record.seq)
        if record.type not in watched:
            continue
        try:
            payload = decode_record(record)
        except Exception:  # noqa: BLE001
            continue
        if record.type == RecordType.INTENT_DENIED:
            if not denied_reason:
                denied_reason = payload.get("reason", "") or ""
        elif record.type == RecordType.ATTEMPT_FAILED:
            if not attempt_error:
                attempt_error = payload.get("error", "") or ""
        elif record.type == RecordType.CLAIM_CREATED:
            claim = payload.get("claim") or {}
            if claim.get("kind") == ClaimKind.FINDING:
                finding = True
        elif record.type == RecordType.OBJECTIVE_PARTIAL:
            progress = f"{payload.get('accepted', 0)}/{payload.get('total', 0)}"
        elif record.type == RecordType.RUN_FINALIZED:
            outcome = str(payload.get("outcome", "") or "")
            final_error = payload.get("error", "") or ""
            if outcome != Outcome.SUCCEEDED and "verifier" in final_error:
                verifier_failed = True
        elif record.type == RecordType.CLEANUP_FAILED:
            cleanup_error = payload.get("error", "") or ""
        elif record.type == RecordType.BUDGET_REFUSED:
            budget_error = payload.get("error", "") or ""

    result = Explanation(run_id=run_id, outcome=outcome)
    if outcome == Outcome.SUCCEEDED:
        result.cls = CLASS_SOLVED
        result.why = "the Run proved its objective"
        result.next = "nothing to fix"
    elif budget_error:
        result.cls = CLASS_BUDGET
        result.why = budget_error
        result.evidence = [first[RecordType.BUDGET_REFUSED]]
        result.next = "raise the budget or reduce per-attempt cost"
    elif counts.get(RecordType.INTENT_DENIED, 0) > 0 and counts.get(RecordType.ATTEMPT_STARTED, 0) == 0:
        result.cls = CLASS_SCOPE_DENIED
        result.why = "every proposed Intent was refused before it ran: " + denied_reason
        result.evidence = [first[RecordType.INTENT_DENIED]]
        result.next = "check the ScopeManifest against the target address and intent class"
    elif counts.get(RecordType.ATTEMPT_FAILED, 0) > 0:
        result.cls = CLASS_ATTEMPT_FAILED
        index = attempt_error.find(":")
        if index > 0:
            result.cls = CLASS_ATTEMPT_FAILED + ":" + attempt_error[:index].strip()
        result.why = attempt_error
        result.evidence = _non_zero(
            first.get(RecordType.ATTEMPT_FAILED, 0),
            first.get(RecordType.OBSERVATION_CREATED, 0),
        )
        result.next = next_for_attempt_error(attempt_error)
    elif counts.get(RecordType.ATTEMPT_STARTED, 0) > 0 and counts.get(RecordType.OBSERVATION_CREATED, 0) == 0:
        result.cls = CLASS_NO_CLAIM
        result.why = "attempts ran but produced no archived observation"
        result.evidence = [first[RecordType.ATTEMPT_STARTED]]
        result.next = "the explore report is missing evidence files or a claim"
    elif verifier_failed:
        result.cls = CLASS_VERIFIER_REJECTED
        result.why = "the verifier rejected the evidence"
        result.evidence = [first.get(RecordType.VERIFIER_COMPLETED, 0)]
        result.next = "show the verifier the artefact it expects, or raise the verification level"
    elif (
        counts.get(RecordType.REASON_COMPLETED, 0) > 0
        and counts.get(RecordType.INTENT_PROPOSED, 0) == 0
        and not finding
    ):
        result.cls = CLASS_NO_INTENT
        result.why = "the planner completed rounds without proposing any Intent"
        result.evidence = [first[RecordType.REASON_COMPLETED]]
        result.next = "check free slots, the objective wording and the planner prompt"
    elif outcome == Outcome.STAGNATED:
        result.cls = CLASS_STAGNATED
        result.why = "the board stopped growing and the planner stopped proposing"
        result.evidence = [first.get(RecordType.RUN_FINALIZED, 0)]
        result.next = (
            "look for repeated actions; the Run needs a different direction, not more turns"
        )
    elif outcome == Outcome.TIMED_OUT or "wall time" in final_error:
        result.cls = CLASS_BUDGET
        result.why = "the Run hit its wall-clock budget"
        result.next = "raise the budget or reduce per-attempt cost"
    elif cleanup_error and not family_of(final_error):
        result.cls = CLASS_CLEANUP
        result.why = cleanup_error
        result.next = "infrastructure: teardown failed, the result itself is not a capability signal"
    else:
        result.cls = CLASS_UNKNOWN
        result.why = final_error
        result.next = "add the missing journal event rather than guessing"
    if progress:
        result.why += f" (partial credit {progress})"
    result.why = one_line(result.why)
    result.next = one_line(result.next)
    result.evidence = [value for value in result.evidence if value != 0]
    return result


def one_line(text: str, limit: int = 300) -> str:
    collapsed = " ".join(text.split())
    if len(collapsed) > limit:
        collapsed = collapsed[:limit] + "..."
    return collapsed


def next_for_attempt_error(text: str) -> str:
    if "fact_provenance" in text:
        return "archive the cited file in the same observation; facts without it are dropped"
    if "duplicate artifact" in text:
        return "the same file was archived twice for one attempt; dedupe the evidence list"
    if "no claim" in text:
        return "the executor concluded without a finding or negative claim"
    if "tool" in text:
        return "raise the tool-call budget or split the Intent"
    return "read the attempt error and the events before it"


def family_of(text: str) -> str:
    text = text.strip()
    index = text.find(":")
    if index > 0:
        return text[:index]
    return text


def summarize(explanations: list[Explanation]) -> list[tuple[str, int]]:
    counts: dict[str, int] = {}
    for explanation in explanations:
        counts[explanation.cls] = counts.get(explanation.cls, 0) + 1
    rows = sorted(counts.items(), key=lambda item: (-item[1], item[0]))
    return rows


def _non_zero(*values: int) -> list[int]:
    return [value for value in values if value]
