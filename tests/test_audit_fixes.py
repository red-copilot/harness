"""Regression tests for the adversarial audit fixes.

Each case pins a fail-closed boundary that previously accepted an impossible
journal batch, served a forged verdict, or turned a hostile report into a
denial of service.
"""

from __future__ import annotations

import io
import json
import os
import tempfile
import time
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path

from test_proof_fixtures import proof_items

import tests.test_store as T
from red_harness.cli.main import main as cli_main
from red_harness.core import (
    Claim,
    ClaimKind,
    CorruptJournal,
    GoalProof,
    HarnessError,
    IntentProposal,
    Phase,
    State,
    Verdict,
    VerdictAuthority,
    validate_success_verdict_with_policy,
)
from red_harness.core.board import ReasonReport, validate_reason_report
from red_harness.core.facts import FactProposal, Taint, validate_fact_proposal
from red_harness.engine.explore import attempt_report_from_dict
from red_harness.engine.reason import parse_reason_report, reason_report_from_dict
from red_harness.engine.report import ReportError, decode_report
from red_harness.journal import RecordType
from red_harness.kernel.objective import incomplete_message, verdict_progress
from red_harness.runtime import OSWorkspace
from red_harness.store import V5Store
from red_harness.v6.types import Target as V6Target
from red_harness.v6.types_scope import ScopeDenial, ScopeManifest


def run_cli(argv):
    out = io.StringIO()
    err = io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        code = cli_main(argv)
    return code, out.getvalue(), err.getvalue()


def _create(store: V5Store, run_id: str = "run-1") -> State:
    manifest = T.manifest(run_id)
    digest = manifest.digest()
    records = T.records(
        run_id,
        1,
        digest,
        T.at(2),
        [
            (
                RecordType.RUN_CREATED,
                {
                    "task_id": "task-1",
                    "target_id": "target-1",
                    "manifest_digest": digest,
                    "reasoner_id": "reasoner",
                    "executor_id": "executor",
                },
            )
        ],
    )
    return store.create(manifest, records)


def _to_verifying(store: V5Store, state: State, *, proven: bool = False) -> State:
    for target in ("provisioning", "running", "verifying"):
        source = state.phase
        tail: list[tuple[str, dict]] = [
            (
                RecordType.RUN_PHASE,
                {"from": source, "to": target, "at": T.at(3)},
            )
        ]
        if target == "running" and proven:
            tail.extend(proof_items("run-1", T.at(3)))
        state = store.append(
            T.records(
                "run-1",
                state.head_seq + 1,
                state.head_hash,
                T.at(3),
                tail,
            ),
            expected_head=state.head_seq,
            state=State(
                run_id="run-1",
                phase=target,
                goal_candidate=(target == "verifying"),
            ),
        )
    return state


class StoreSemanticValidationTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name) / "harness.db"
        self.store = V5Store.open_fresh(self.path)
        self.addCleanup(self.store.close)

    def test_duplicate_claim_batch_is_rejected_before_commit(self) -> None:
        state = _create(self.store)
        origin = Claim(
            id="origin",
            run_id="run-1",
            task_id="task-1",
            kind=ClaimKind.ORIGIN,
            description="goal",
            created_at=T.at(3),
        )
        batch = T.records(
            "run-1",
            state.head_seq + 1,
            state.head_hash,
            T.at(3),
            [
                (RecordType.CLAIM_CREATED, T.claim_payload(origin)),
                (RecordType.CLAIM_CREATED, T.claim_payload(origin)),
            ],
        )
        with self.assertRaises(HarnessError):
            self.store.append(batch, expected_head=state.head_seq)
        # Nothing was committed: the journal still replays and the head is untouched.
        self.assertEqual(self.store.state("run-1").head_seq, state.head_seq)
        self.store.replay("run-1")

    def test_forged_graph_success_without_goals_is_rejected(self) -> None:
        state = _to_verifying(self.store, _create(self.store))
        final = T.records(
            "run-1",
            state.head_seq + 1,
            state.head_hash,
            T.at(4),
            [(RecordType.RUN_FINALIZED, {"outcome": "succeeded", "at": T.at(4)})],
        )
        forged = Verdict(
            authority=VerdictAuthority.GRAPH,
            success=True,
            level=2,
            score=100,
            message="no goals exist",
        )
        with self.assertRaises(HarnessError):
            self.store.finalize(
                final,
                outcome="succeeded",
                expected_head=state.head_seq,
                verdict=forged,
                finished_at=T.at(4),
            )
        self.assertEqual(self.store.state("run-1").phase, Phase.VERIFYING)
        self.store.replay("run-1")

    def test_verdict_rejects_unverifiable_legacy_snapshot(self) -> None:
        state = _to_verifying(self.store, _create(self.store), proven=True)
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=2,
            score=100,
        )
        final = T.records(
            "run-1",
            state.head_seq + 1,
            state.head_hash,
            T.at(4),
            [(RecordType.RUN_FINALIZED, {"outcome": "succeeded", "at": T.at(4)})],
        )
        self.store.finalize(
            final,
            outcome="succeeded",
            expected_head=state.head_seq,
            verdict=verdict,
            finished_at=T.at(4),
        )
        # A legacy payload that cannot be reconstructed byte-for-byte must not
        # be served as authoritative.
        with self.assertRaises(CorruptJournal):
            self.store.verdict("run-1")

    def test_verify_chain_detects_read_model_tamper(self) -> None:
        self.store_create_with_claim()
        self.store.verify_chain("run-1")
        self.store._conn.execute("DELETE FROM rm_claims")
        with self.assertRaises(CorruptJournal):
            self.store.verify_chain("run-1")
        self.store.rebuild_read_model("run-1")
        self.store.verify_chain("run-1")
        self.assertEqual([claim.id for claim in self.store.board("run-1").claims], ["origin"])

    def store_create_with_claim(self) -> State:
        state = _create(self.store)
        origin = Claim(
            id="origin",
            run_id="run-1",
            task_id="task-1",
            kind=ClaimKind.ORIGIN,
            description="goal",
            created_at=T.at(3),
        )
        return self.store.append(
            T.records(
                "run-1",
                state.head_seq + 1,
                state.head_hash,
                T.at(3),
                [(RecordType.CLAIM_CREATED, T.claim_payload(origin))],
            ),
            expected_head=state.head_seq,
            board_revision=1,
            state=State(run_id="run-1", phase=Phase.QUEUED, board_revision=1),
        )

    def test_lock_symlink_is_refused(self) -> None:
        db = Path(self.tmp.name) / "other.db"
        victim = Path(self.tmp.name) / "victim"
        victim.write_text("original")
        os.symlink(victim, str(db) + ".lock")
        with self.assertRaises(HarnessError):
            V5Store.open_writer(db)
        self.assertEqual(victim.read_text(), "original")

    def test_aliased_path_shares_one_writer_lock(self) -> None:
        db = Path(self.tmp.name) / "real.db"
        writer = V5Store.open_writer(db)
        self.addCleanup(writer.close)
        alias = Path(self.tmp.name) / "alias.db"
        os.symlink(db, alias)
        with self.assertRaises(HarnessError):
            V5Store.open_writer(alias)


class ReportHardeningTests(unittest.TestCase):
    def test_brace_flood_is_linear(self) -> None:
        started = time.monotonic()
        with self.assertRaises(ReportError):
            decode_report(b"{" * 100_000)
        elapsed = time.monotonic() - started
        # The old probe-from-every-brace parser took minutes on this input.
        self.assertLess(elapsed, 5.0)

    def test_nested_and_sequential_objects_still_parse(self) -> None:
        self.assertEqual(decode_report('{"a":{"b":1}}'), {"a": {"b": 1}})
        self.assertEqual(decode_report('{"a":1} {"b":2}'), {"a": 1})

    def test_intents_and_proofs_together_are_rejected(self) -> None:
        report = ReasonReport(
            board_revision=1,
            intents=[IntentProposal(from_ids=["origin"], description="d")],
            proofs=[GoalProof(goal_id="goal", evidence_id="ev")],
        )
        with self.assertRaises(HarnessError):
            validate_reason_report(report, True, 1)

    def test_malformed_report_fields_fail_closed(self) -> None:
        with self.assertRaises(HarnessError):
            reason_report_from_dict({"board_revision": "abc"})
        with self.assertRaises(HarnessError):
            reason_report_from_dict({"intents": "abc"})
        with self.assertRaises(HarnessError):
            reason_report_from_dict(
                {"intents": [{"from": "c1", "description": "d"}]}
            )
        with self.assertRaises(HarnessError):
            attempt_report_from_dict(
                {
                    "intent_id": "i",
                    "claim": {
                        "kind": "finding",
                        "description": "d",
                        "observation_refs": ["o"],
                    },
                    "observations": [
                        {
                            "local_id": "o",
                            "evidence_files": ["f"],
                            "facts": [{"confidence": "abc"}],
                        }
                    ],
                }
            )
        with self.assertRaises(HarnessError):
            attempt_report_from_dict({"observations": 5})

    def test_parse_reason_report_rejects_bad_revision(self) -> None:
        request = _reason_request()
        with self.assertRaises(HarnessError):
            parse_reason_report(b'{"board_revision":"abc"}', request)

    def test_nan_fact_confidence_is_rejected(self) -> None:
        with self.assertRaises(HarnessError):
            validate_fact_proposal(
                FactProposal(
                    kind="k",
                    subject="s",
                    predicate="p",
                    value="v",
                    confidence=float("nan"),
                    taint=Taint.CLEAN,
                    evidence_files=["f"],
                )
            )

    def test_verdict_score_type_and_nan_are_rejected(self) -> None:
        for score in ("100", float("nan"), float("inf"), True):
            with self.subTest(score=score):
                with self.assertRaises(HarnessError):
                    validate_success_verdict_with_policy(
                        Verdict(
                            authority=VerdictAuthority.VERIFIER,
                            success=True,
                            score=score,
                            level=2,
                        ),
                        0,
                    )

    def test_progress_without_complete_flag_is_partial(self) -> None:
        verdict = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=2,
            progress="1/3",
        )
        self.assertEqual(verdict_progress(verdict), (1, 3, False))
        self.assertIn("partial 1/3", incomplete_message(verdict))
        complete = Verdict(
            authority=VerdictAuthority.VERIFIER,
            success=True,
            level=2,
            progress="3/3",
        )
        self.assertEqual(verdict_progress(complete), (3, 3, True))
        self.assertEqual(incomplete_message(complete), "")


def _reason_request():
    from red_harness.core import TargetBinding, Task
    from red_harness.core.blackboard import ReasonRequest

    return ReasonRequest(
        task=Task(id="t", objective="o"),
        target=TargetBinding(target_id="x"),
        free_slots=1,
        can_create_intent=True,
        board_revision=42,
    )


class RuntimeBoundaryTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.ws = OSWorkspace()
        self.session = os.path.join(self.tmp.name, "session")
        os.makedirs(self.session)

    def test_read_report_rejects_symlink_and_hardlink(self) -> None:
        host = os.path.join(self.tmp.name, "host.txt")
        with open(host, "w", encoding="utf-8") as handle:
            handle.write("HOST-SECRET")
        os.symlink(host, os.path.join(self.session, "report.json"))
        with self.assertRaises(HarnessError):
            self.ws.read_report(self.session, 1 << 20)
        os.unlink(os.path.join(self.session, "report.json"))
        os.link(host, os.path.join(self.session, "report.json"))
        with self.assertRaises(HarnessError):
            self.ws.read_report(self.session, 1 << 20)
        os.unlink(os.path.join(self.session, "report.json"))
        with open(os.path.join(self.session, "report.json"), "w", encoding="utf-8") as handle:
            handle.write('{"ok":true}')
        self.assertEqual(self.ws.read_report(self.session, 1 << 20), b'{"ok":true}')

    def test_read_report_rejects_fifo_without_waiting_for_writer(self) -> None:
        fifo = os.path.join(self.session, "report.json")
        os.mkfifo(fifo)
        started = time.monotonic()
        with self.assertRaisesRegex(HarnessError, "regular file"):
            self.ws.read_report(self.session, 1 << 20)
        self.assertLess(time.monotonic() - started, 0.5)

    def test_config_rejects_scalar_addresses_and_bad_mounts(self) -> None:
        from red_harness.config import AgentFileSpec, TargetFileConfig

        with self.assertRaises(HarnessError):
            TargetFileConfig.from_dict({"addresses": "10.0.0.1:80"})
        with self.assertRaises(HarnessError):
            AgentFileSpec.from_dict({"mounts": ["/etc:/etc"]}, "agent")
        with self.assertRaises(HarnessError):
            AgentFileSpec.from_dict({"mounts": [{"bad": "x"}]}, "agent")


class ReviewCliTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.db = Path(self.tmp.name) / "harness.db"

    def test_review_exits_nonzero_on_corrupt_chain(self) -> None:
        with V5Store.open_fresh(self.db) as store:
            _create(store)
        import sqlite3

        conn = sqlite3.connect(self.db)
        conn.execute("DROP TRIGGER run_journal_no_update")
        conn.execute("UPDATE run_journal SET hash=?", ("f" * 64,))
        conn.commit()
        conn.close()
        code, out, _ = run_cli(["runs", "review", "--db", str(self.db), "--id", "run-1"])
        self.assertEqual(code, 1)
        result = json.loads(out)
        self.assertIn("journal_unreadable", result["issues"])
        self.assertNotIn("chain", result)


class SucceededReceiptBindingTests(unittest.TestCase):
    def test_receipt_binds_a_succeeded_run(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        db = Path(tmp.name) / "harness.db"
        with V5Store.open_fresh(db) as store:
            state = _to_verifying(store, _create(store), proven=True)
            verdict = Verdict(
                authority=VerdictAuthority.VERIFIER,
                success=True,
                level=2,
                score=100,
                message="ok",
            )
            final = T.records(
                "run-1",
                state.head_seq + 1,
                state.head_hash,
                T.at(4),
                [
                    (
                        RecordType.RUN_FINALIZED,
                        {
                            "outcome": "succeeded",
                            "at": T.at(4),
                            "verification_level": 2,
                            "verdict_claims": [],
                        },
                    )
                ],
            )
            state = store.finalize(
                final,
                outcome="succeeded",
                expected_head=state.head_seq,
                verdict=verdict,
                finished_at=T.at(4),
            )
        index = Path(tmp.name) / "index.json"
        index.write_text(
            json.dumps(
                {
                    "version": 1,
                    "challenges": [
                        {
                            "task_id": "task-1",
                            "total": 1,
                            "runs": [{"db": "harness.db", "run_id": "run-1"}],
                            "receipts": [
                                {
                                    "receipt_id": "r1",
                                    "availability": "known",
                                    "accepted": 1,
                                    "run_id": "run-1",
                                    "head_hash": state.head_hash,
                                }
                            ],
                        }
                    ],
                }
            )
        )
        code, out, err = run_cli(["runs", "review", "--batch", str(index)])
        self.assertEqual(code, 0, err)
        batch = json.loads(out)
        self.assertEqual(batch["counts"], {"complete": 1})
        task = batch["challenges"][0]
        self.assertEqual((task["accepted"], task["status"]), (1, "complete"))
        self.assertEqual(task["receipts"][0]["binding"], "run")


class V6ScopeTests(unittest.TestCase):
    def test_declared_port_allowlist_requires_a_named_port(self) -> None:
        now = datetime.now(timezone.utc)
        scope = ScopeManifest(
            id="s",
            authorization_ref="a",
            cidrs=["10.0.0.0/24"],
            ports=[443],
        )
        with self.assertRaises(ScopeDenial):
            scope.Check(V6Target(id="t", addresses=["10.0.0.10"]), now)
        scope.Check(V6Target(id="t", addresses=["10.0.0.10:443"]), now)


if __name__ == "__main__":
    unittest.main()
