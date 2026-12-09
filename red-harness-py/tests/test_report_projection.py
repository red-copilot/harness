"""Report projection and explain taxonomy tests.

Ported from internal/report/report_test.go and explain_test.go.
"""

import json
import unittest
from datetime import datetime, timezone

from red_harness.core import (
    Claim,
    ClaimKind,
    ClaimVerdict,
    Outcome,
    VerificationLevel,
    Verdict,
    VerdictAuthority,
)
from red_harness.explain import (
    CLASS_ATTEMPT_FAILED,
    CLASS_NO_INTENT,
    CLASS_SCOPE_DENIED,
    CLASS_SOLVED,
    Explanation,
    explain,
    summarize,
)
from red_harness.journal import Board, RecordType, new_record
from red_harness.report import (
    FINDING_CONFIRMED,
    FINDING_NEEDS_REVIEW,
    ChainStatus,
    Input,
    RunRecord,
    findings,
    json_bytes,
    levels_from_journal,
    markdown,
)

AT = datetime(2026, 12, 8, 1, 0, 0, tzinfo=timezone.utc)


def finding_board():
    return Board(
        run_id="run-1",
        claims=[
            Claim(id="cl-origin", run_id="run-1", task_id="t", kind=ClaimKind.ORIGIN, description="objective"),
            Claim(
                id="cl-finding",
                run_id="run-1",
                task_id="t",
                kind=ClaimKind.FINDING,
                description="/login has no rate limiting",
                observation_ids=["att-1:obs:obs-1"],
                artifact_ids=["sha-a"],
            ),
        ],
    )


def report_input(verdict, level):
    return Input(
        run=RunRecord(id="run-1", phase="terminal", outcome="succeeded"),
        board=finding_board(),
        verdict=verdict,
        chain=ChainStatus(ok=True, head_seq=12),
        min_level=VerificationLevel.OBSERVED,
        level=level,
        claims=[ClaimVerdict(claim_id="cl-finding", level=level, note="5/5 replays")],
    )


class FindingTests(unittest.TestCase):
    def test_confirmed_only_at_required_level(self):
        confirmed = findings(report_input(Verdict(success=True), VerificationLevel.OBSERVED))
        self.assertEqual(len(confirmed), 1)
        self.assertEqual(confirmed[0].status, FINDING_CONFIRMED)
        self.assertEqual(confirmed[0].level, VerificationLevel.OBSERVED)
        self.assertEqual(confirmed[0].level_name, "observed")

        below = findings(report_input(Verdict(success=True), VerificationLevel.EXECUTED))
        self.assertEqual(below[0].status, FINDING_NEEDS_REVIEW)

        no_verdict = report_input(None, VerificationLevel.OBSERVED)
        no_verdict.claims = []
        self.assertEqual(findings(no_verdict)[0].status, FINDING_NEEDS_REVIEW)

    def test_no_per_claim_entry_needs_review(self):
        inp = report_input(Verdict(success=True), VerificationLevel.OBSERVED)
        inp.claims = [ClaimVerdict(claim_id="cl-other", level=VerificationLevel.OBSERVED)]
        self.assertEqual(findings(inp)[0].status, FINDING_NEEDS_REVIEW)

    def test_untraceable_finding_needs_review(self):
        inp = report_input(Verdict(success=True), VerificationLevel.OBSERVED)
        inp.board.claims[1].artifact_ids = []
        self.assertEqual(findings(inp)[0].status, FINDING_NEEDS_REVIEW)


class JournalLevelTests(unittest.TestCase):
    def test_levels_from_journal(self):
        record = new_record(
            "run-1",
            3,
            RecordType.RUN_FINALIZED,
            AT,
            {
                "outcome": Outcome.SUCCEEDED,
                "verification_level": VerificationLevel.REPLAYED,
                "verdict_claims": [{"claim_id": "cl-finding", "level": VerificationLevel.REPLAYED}],
                "at": AT,
            },
            "a" * 64,
        )
        level, claims = levels_from_journal([record])
        self.assertEqual(level, VerificationLevel.REPLAYED)
        self.assertEqual(len(claims), 1)
        self.assertEqual(claims[0]["claim_id"], "cl-finding")

        self.assertEqual(levels_from_journal([]), (VerificationLevel.NONE, []))

    def test_legacy_record_has_no_level(self):
        old = new_record(
            "run-1",
            4,
            RecordType.RUN_FINALIZED,
            AT,
            {"outcome": Outcome.FAILED, "error": "no goal", "at": AT},
            "a" * 64,
        )
        self.assertEqual(levels_from_journal([old]), (VerificationLevel.NONE, []))


class RenderTests(unittest.TestCase):
    def test_markdown_and_json(self):
        inp = report_input(
            Verdict(success=True, authority=VerdictAuthority.VERIFIER),
            VerificationLevel.OBSERVED,
        )
        body = markdown(inp).decode("utf-8")
        for want in ("## Findings", "cl-finding", "confirmed", "observed", "att-1:obs:obs-1", "sha-a"):
            self.assertIn(want, body)
        decoded = json.loads(json_bytes(inp))
        self.assertEqual(len(decoded["findings"]), 1)
        self.assertEqual(decoded["findings"][0]["status"], FINDING_CONFIRMED)
        self.assertEqual(decoded["verification_level"], "observed")
        self.assertEqual(decoded["min_level_for_success"], "observed")


def _records(entries):
    out = []
    for index, (kind, payload) in enumerate(entries):
        out.append(
            new_record(
                "run-1",
                index + 1,
                kind,
                AT,
                payload,
                "0" * 64 if index == 0 else out[-1].hash,
            )
        )
    return out


class ExplainTests(unittest.TestCase):
    def test_names_the_failure_not_the_teardown(self):
        journal = _records(
            [
                (RecordType.ATTEMPT_STARTED, {"attempt": {"id": "a-1", "intent_id": "i-1"}}),
                (RecordType.ATTEMPT_FAILED, {"attempt_id": "a-1", "error": "context deadline exceeded"}),
                (RecordType.CLEANUP_FAILED, {"error": "abort session executor-1: pi exited"}),
                (
                    RecordType.RUN_FINALIZED,
                    {"outcome": Outcome.FAILED, "error": "abort session executor-1: pi exited", "at": AT},
                ),
            ]
        )
        item = explain("run-1", journal)
        self.assertEqual(item.cls, CLASS_ATTEMPT_FAILED)
        self.assertIn("deadline exceeded", item.why)
        self.assertNotIn("abort", item.why)
        self.assertTrue(item.evidence)

    def test_separates_scope_from_capability(self):
        journal = _records(
            [
                (RecordType.INTENT_DENIED, {"intent_id": "i-1", "reason": "out_of_scope"}),
                (RecordType.INTENT_ABANDONED, {"intent_id": "i-1", "reason": "out_of_scope"}),
                (RecordType.RUN_FINALIZED, {"outcome": Outcome.STAGNATED, "at": AT}),
            ]
        )
        item = explain("run-1", journal)
        self.assertEqual(item.cls, CLASS_SCOPE_DENIED)
        self.assertIn("ScopeManifest", item.next)

    def test_recognises_success(self):
        journal = _records(
            [
                (RecordType.CLAIM_CREATED, {"claim": {"id": "c-1", "run_id": "run-1", "task_id": "t", "kind": ClaimKind.FINDING, "description": "x"}}),
                (RecordType.RUN_FINALIZED, {"outcome": Outcome.SUCCEEDED, "at": AT}),
            ]
        )
        self.assertEqual(explain("run-1", journal).cls, CLASS_SOLVED)

    def test_summarize_ordered_by_frequency(self):
        rows = summarize(
            [Explanation("r", cls=CLASS_NO_INTENT), Explanation("r", cls=CLASS_NO_INTENT), Explanation("r", cls="budget")]
        )
        self.assertEqual(len(rows), 2)
        self.assertEqual(rows[0][0], CLASS_NO_INTENT)


if __name__ == "__main__":
    unittest.main()
