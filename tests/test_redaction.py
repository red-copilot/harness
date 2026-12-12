"""Tests for the redaction port (core/redactor.go, core/redact.go)."""

from __future__ import annotations

import io
import json
import unittest
from dataclasses import dataclass, field
from datetime import datetime, timezone
from types import SimpleNamespace
from typing import Any, Optional

from red_harness.core import (
    REDACTED_VALUE,
    AgentDescriptor,
    Artifact,
    Claim,
    ClaimKind,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Observation,
    Outcome,
    TargetSpec,
    Task,
    Verdict,
    VerdictAuthority,
    VerifierDescriptor,
    default_run_policy,
)
from red_harness.journal import Manifest, RecordType, new_record, verify_record_chain
from red_harness.redaction import (
    ArtifactInput,
    Batch,
    Finalization,
    LogRecord,
    Redactor,
    contains_secret_like_value,
    redact_claim,
    redact_intent,
    redact_intent_attempt,
    redact_json_preserve,
    redact_observation,
    redact_result,
    redact_run_result,
)

MANIFEST_DIGEST = "a" * 64
OTHER_DIGEST = "b" * 64


def at(seconds: int = 1) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def make_manifest(secret: str) -> Manifest:
    return Manifest(
        schema_version=5,
        run_id="run-1",
        task=Task(id="task-1", objective="use " + secret),
        target=TargetSpec(id="web", isolation="caller_managed", addresses=["10.0.0.5"]),
        policy=default_run_policy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=VerifierDescriptor(id="verifier"),
        created_at=at(),
    )


class RedactorScalarTests(unittest.TestCase):
    def test_keeps_flag_like_evidence(self):
        # A flag is the Run's deliverable, not a secret to scrub.
        redactor = Redactor()
        evidence = "GET /download.php?id=../../flag.txt -> flag{abc123}"
        self.assertEqual(redactor.redact(evidence), evidence)
        self.assertFalse(redactor.contains(evidence))

    def test_redacts_registered_secret_only(self):
        redactor = Redactor("oc_sk_abc123")
        got = redactor.redact("Authorization: Bearer oc_sk_abc123; flag{keep}")
        self.assertNotIn("oc_sk_abc123", got)
        self.assertIn(REDACTED_VALUE, got)
        self.assertIn("flag{keep}", got)

    def test_empty_and_duplicate_secrets_are_ignored(self):
        redactor = Redactor("", "", "abc", "abc", "ab")
        self.assertEqual(redactor.values, ["abc", "ab"])
        self.assertEqual(Redactor().values, [])
        self.assertEqual(Redactor().redact("flag{abc}"), "flag{abc}")

    def test_short_registered_secret_is_redacted(self):
        redactor = Redactor("abc")
        got = redactor.redact("prefix abc suffix")
        self.assertNotIn("abc", got)
        self.assertTrue(redactor.contains("prefix abc suffix"))

    def test_longest_secret_wins(self):
        redactor = Redactor("abc", "abcdef")
        self.assertEqual(redactor.values, ["abcdef", "abc"])
        self.assertEqual(redactor.redact("abcdef"), REDACTED_VALUE)

    def test_contains_detects_known_secret_and_credential_shape(self):
        redactor = Redactor("supersecret")
        self.assertTrue(redactor.contains("prefix supersecret suffix"))
        self.assertTrue(redactor.contains("token=abc"))
        self.assertTrue(redactor.contains(b"prefix supersecret suffix"))
        self.assertFalse(redactor.contains("a bare flag{abc}"))
        self.assertTrue(contains_secret_like_value("Authorization: Bearer x"))
        self.assertFalse(contains_secret_like_value("flag{abc}"))


class RedactorJSONTests(unittest.TestCase):
    def test_preserves_structure_and_flag_evidence(self):
        redactor = Redactor("supersecret")
        got = redactor.redact_json(
            b'{"outer":{"token":"supersecret"},"flag":"flag{abc}"}'
        )
        self.assertNotIn(b"supersecret", got)
        self.assertIn(b"flag{abc}", got)
        payload = json.loads(got)
        self.assertEqual(payload["outer"]["token"], REDACTED_VALUE)
        self.assertEqual(payload["flag"], "flag{abc}")

    def test_redacts_object_keys_and_handles_collisions(self):
        redactor = Redactor("supersecret")
        got = redactor.redact_json(
            b'{"supersecret":"value","[REDACTED]":"existing"}'
        )
        self.assertNotIn(b"supersecret", got)
        payload = json.loads(got)
        self.assertEqual(len(payload), 2)
        self.assertEqual(payload[REDACTED_VALUE], "existing")
        self.assertEqual(payload[REDACTED_VALUE + "#2"], "value")

    def test_nested_lists_and_maps(self):
        redactor = Redactor("s3cret")
        document = {
            "items": [{"note": "s3cret"}, ["s3cret", 1, True, None]],
            "s3cret-key": {"inner": ["ok", "s3cret"]},
        }
        got = json.loads(redactor.redact_json(json.dumps(document).encode()))
        self.assertEqual(got["items"][0]["note"], REDACTED_VALUE)
        self.assertEqual(got["items"][1][0], REDACTED_VALUE)
        self.assertEqual(got["items"][1][1], 1)
        self.assertIs(got["items"][1][2], True)
        self.assertIsNone(got["items"][1][3])
        self.assertEqual(got[REDACTED_VALUE + "-key"]["inner"][1], REDACTED_VALUE)

    def test_empty_document_is_returned_unchanged(self):
        redactor = Redactor("secret")
        self.assertEqual(redactor.redact_json(b""), b"")

    def test_invalid_json_falls_back_to_byte_redaction(self):
        redactor = Redactor("s3cret")
        raw = b"not json \xff s3cret rest"
        got = redactor.redact_json(raw)
        self.assertNotIn(b"s3cret", got)
        self.assertIn(b"\xff", got)
        self.assertIn(REDACTED_VALUE.encode(), got)

    def test_module_level_helper_without_redactor(self):
        self.assertEqual(redact_json_preserve(None, b'{"a":"b"}'), b'{"a":"b"}')

    def test_output_is_go_style_compact_and_sorted(self):
        redactor = Redactor()
        got = redactor.redact_json(b'{"b": "<x>", "a": 1}')
        self.assertEqual(got, b'{"a":1,"b":"\\u003cx\\u003e"}')

    def test_numbers_follow_go_float_formatting(self):
        redactor = Redactor()
        self.assertEqual(redactor.redact_json(b'{"n": 1.0}'), b'{"n":1}')
        self.assertEqual(redactor.redact_json(b'{"n": 1e20}'), b'{"n":100000000000000000000}')
        self.assertEqual(redactor.redact_json(b'{"n": 1e21}'), b'{"n":1e+21}')
        self.assertEqual(redactor.redact_json(b'{"n": 1e-7}'), b'{"n":1e-7}')
        self.assertEqual(redactor.redact_json(b'{"n": 0.000001}'), b'{"n":0.000001}')

    def test_invalid_surrogate_is_replaced_like_go(self):
        got = Redactor().redact_json(b'"\\ud800"')
        self.assertEqual(json.loads(got), "\ufffd")


class ArtifactSealTests(unittest.TestCase):
    def test_text_artifact_is_redacted_and_resized(self):
        secret = "supersecret"
        sealed = Redactor(secret).seal_artifact(
            ArtifactInput(
                run_id="run-1",
                attempt_id="attempt-1",
                name="proof.txt",
                content=io.BytesIO(("token=" + secret).encode()),
            )
        )
        artifact = sealed.artifact
        self.assertNotIn(secret.encode(), artifact.content)
        self.assertEqual(artifact.content, ("token=" + REDACTED_VALUE).encode())
        self.assertEqual(artifact.size, len("token=" + REDACTED_VALUE))
        self.assertEqual(artifact.name, "proof.txt")

    def test_binary_artifact_containing_secret_is_rejected(self):
        secret = "supersecret"
        with self.assertRaises(HarnessError):
            Redactor(secret).seal_artifact(
                ArtifactInput(content=b"\xff\xfe" + secret.encode())
            )

    def test_binary_artifact_without_secret_is_kept(self):
        sealed = Redactor("supersecret").seal_artifact(
            ArtifactInput(content=b"\xff\xfe\x00binary")
        )
        self.assertEqual(sealed.artifact.content, b"\xff\xfe\x00binary")
        self.assertEqual(sealed.artifact.size, 9)

    def test_missing_content_is_rejected(self):
        with self.assertRaises(HarnessError):
            Redactor().seal_artifact(ArtifactInput(content=None))

    def test_log_text_is_redacted(self):
        secret = "supersecret"
        record = LogRecord(run_id="run-1", text="token=" + secret)
        sealed = Redactor(secret).seal_log(record)
        self.assertNotIn(secret, sealed.log.text)
        self.assertIn(REDACTED_VALUE, sealed.log.text)
        self.assertEqual(record.text, "token=" + secret)


class SealManifestTests(unittest.TestCase):
    def test_manifest_is_redacted_and_remains_valid(self):
        secret = "supersecret"
        sealed = Redactor(secret).seal_manifest(make_manifest(secret))
        self.assertNotIn(secret, sealed.manifest.task.objective)
        self.assertIn(REDACTED_VALUE, sealed.manifest.task.objective)
        sealed.manifest.validate()
        # The input manifest is untouched.
        self.assertEqual(make_manifest(secret).task.objective, "use " + secret)


class SealBatchTests(unittest.TestCase):
    def _records(self, secret: str):
        first = new_record(
            "run-1",
            1,
            RecordType.CLAIM_CREATED,
            at(),
            {"claim": {"description": "use " + secret}},
            MANIFEST_DIGEST,
        )
        second = new_record(
            "run-1",
            2,
            RecordType.CLAIM_CREATED,
            at(),
            {"claim": {"description": "use " + secret}},
            first.hash,
        )
        return first, second

    def test_batch_is_redacted_and_rechained(self):
        secret = "supersecret"
        first, second = self._records(secret)
        batch = Batch(run_id="run-1", expected_head=0, records=[first, second])
        sealed = Redactor(secret).seal_batch(batch)
        records = sealed.batch.records
        verify_record_chain(MANIFEST_DIGEST, records)
        encoded = json.dumps([r.to_dict() for r in records])
        self.assertNotIn(secret, encoded)
        self.assertIn(REDACTED_VALUE, encoded)
        # Original records still carry the secret and their old hashes.
        self.assertEqual(batch.records[0].hash, first.hash)
        self.assertIn(secret, batch.records[0].payload["claim"]["description"])

    def test_batch_state_error_is_redacted_without_mutating_input(self):
        secret = "supersecret"
        first, _ = self._records(secret)
        state = SimpleNamespace(run_id="run-1", error="boom " + secret)
        batch = Batch(run_id="run-1", expected_head=0, records=[first], state=state)
        sealed = Redactor(secret).seal_batch(batch)
        self.assertNotIn(secret, sealed.batch.state.error)
        self.assertIn(secret, state.error)

    def test_batch_rejects_a_tampered_hash(self):
        first, _ = self._records("supersecret")
        first.payload["claim"]["description"] = "tampered"
        with self.assertRaises(HarnessError):
            Redactor("supersecret").seal_batch(
                Batch(run_id="run-1", expected_head=0, records=[first])
            )

    def test_batch_rejects_mismatched_run_id(self):
        first, _ = self._records("supersecret")
        with self.assertRaises(HarnessError):
            Redactor("supersecret").seal_batch(
                Batch(run_id="other", expected_head=0, records=[first])
            )

    def test_batch_rejects_empty_records(self):
        with self.assertRaises(HarnessError):
            Redactor().seal_batch(Batch(run_id="run-1", expected_head=0, records=[]))


class SealFinalizationTests(unittest.TestCase):
    def _final_record(self, outcome: str, error: str = "") -> Any:
        return new_record(
            "run-1",
            3,
            RecordType.RUN_FINALIZED,
            at(),
            {"outcome": outcome, "error": error},
            OTHER_DIGEST,
        )

    def _finalization(
        self, outcome: str, verdict: Optional[Verdict], secret: str = ""
    ) -> Finalization:
        return Finalization(
            run_id="run-1",
            expected_head=2,
            outcome=outcome,
            finished_at=at(),
            error="boom " + secret if secret else "",
            verdict=verdict,
            records=[self._final_record(outcome, "boom " + secret if secret else "")],
        )

    def test_error_verdict_and_records_are_redacted(self):
        secret = "supersecret"
        finalization = self._finalization(
            Outcome.FAILED,
            Verdict(
                success=False,
                message="failed " + secret,
                progress="pending " + secret,
                evidence=json.dumps({"token": secret, "flag": "flag{keep}"}).encode(),
            ),
            secret,
        )
        sealed = Redactor(secret).seal_finalization(finalization)
        got = sealed.finalization
        self.assertNotIn(secret, got.error)
        self.assertNotIn(secret, got.verdict.message)
        self.assertNotIn(secret, got.verdict.progress)
        self.assertNotIn(secret, got.verdict.evidence.decode())
        self.assertIn("flag{keep}", got.verdict.evidence.decode())
        self.assertNotIn(secret, json.dumps([r.to_dict() for r in got.records]))
        # Input is untouched.
        self.assertIn(secret, finalization.error)
        self.assertIn(secret, finalization.verdict.message)

    def test_successful_authoritative_verdict_is_accepted(self):
        finalization = self._finalization(
            Outcome.SUCCEEDED,
            Verdict(authority=VerdictAuthority.VERIFIER, success=True),
        )
        sealed = Redactor().seal_finalization(finalization)
        self.assertTrue(sealed.finalization.verdict.success)

    def test_failed_outcome_with_successful_verdict_is_rejected(self):
        finalization = self._finalization(
            Outcome.FAILED,
            Verdict(authority=VerdictAuthority.VERIFIER, success=True),
        )
        with self.assertRaises(HarnessError):
            Redactor().seal_finalization(finalization)

    def test_finalization_requires_expected_head(self):
        finalization = self._finalization(Outcome.FAILED, None)
        finalization.expected_head = 0
        with self.assertRaises(HarnessError):
            Redactor().seal_finalization(finalization)


class StructuredRedactionTests(unittest.TestCase):
    def test_redact_observation_and_artifact_redact_identity_fields(self):
        secret = "supersecret"
        observation = Observation(
            id="obs-" + secret,
            run_id="run-" + secret,
            intent_id="intent-" + secret,
            attempt_id="attempt-" + secret,
            kind="kind-" + secret,
            summary="summary " + secret,
            target="target " + secret,
            evidence=[
                Artifact(
                    id="art-1",
                    run_id="run-" + secret,
                    attempt_id="attempt-" + secret,
                    session_id="session-" + secret,
                    name="name " + secret,
                    media_type="type " + secret,
                    sha256="c" * 64,
                )
            ],
            created_at=at(),
        )
        got = redact_observation(Redactor(secret), observation)
        self.assertNotIn(secret, got.id)
        self.assertNotIn(secret, got.summary)
        self.assertNotIn(secret, got.evidence[0].name)
        self.assertEqual(got.evidence[0].id, "art-1")
        self.assertEqual(got.evidence[0].sha256, "c" * 64)

    def test_redact_claim_intent_and_attempt(self):
        secret = "supersecret"
        claim = Claim(
            id="claim-" + secret,
            run_id="run-" + secret,
            task_id="task-" + secret,
            kind=ClaimKind.FINDING,
            description="found " + secret,
            source_intent_id="intent-" + secret,
            observation_ids=["obs-" + secret],
            artifact_ids=["art-" + secret],
        )
        intent = Intent(
            id="intent-" + secret,
            run_id="run-" + secret,
            from_claim_ids=["claim-" + secret],
            description="probe " + secret,
            state=IntentState.OPEN,
            executor_id="exec-" + secret,
            result_claim_id="result-" + secret,
            attempt_ids=["attempt-" + secret],
            error="err " + secret,
        )
        attempt = IntentAttempt(
            id="attempt-" + secret,
            run_id="run-" + secret,
            intent_id="intent-" + secret,
            session_id="session-" + secret,
            phase=IntentAttemptPhase.CONCLUDED,
            started_at=at(),
            conclusion="concluded " + secret,
            error="err " + secret,
        )
        redactor = Redactor(secret)
        redact_claim(redactor, claim)
        redact_intent(redactor, intent)
        redact_intent_attempt(redactor, attempt)
        for value in (
            claim.id,
            claim.description,
            claim.observation_ids[0],
            intent.description,
            intent.from_claim_ids[0],
            intent.error,
            attempt.conclusion,
            attempt.error,
        ):
            self.assertNotIn(secret, value)

    def test_redact_result_redacts_in_place(self):
        secret = "supersecret"
        result = SimpleNamespace(
            error="terminal " + secret,
            verdict=Verdict(message="leaked " + secret),
            claims=[
                Claim(
                    id="claim-" + secret,
                    run_id="run-1",
                    task_id="task-1",
                    kind=ClaimKind.FINDING,
                    description="found " + secret,
                )
            ],
            intents=[],
            observations=[],
            artifacts=[],
            intent_attempts=[],
            sessions=[SimpleNamespace(error="session " + secret)],
        )
        got = redact_result(Redactor(secret), result)
        self.assertIs(got, result)
        self.assertNotIn(secret, got.error)
        self.assertNotIn(secret, got.verdict.message)
        self.assertNotIn(secret, got.claims[0].description)
        self.assertNotIn(secret, got.claims[0].id)
        self.assertNotIn(secret, got.sessions[0].error)


@dataclass
class LocalRunResult:
    run_id: str
    verdict: Optional[Verdict]
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    error: str = ""


class RedactRunResultTests(unittest.TestCase):
    def test_redacts_text_but_preserves_ids_and_input(self):
        secret = "oc_sk_runresult"
        result = LocalRunResult(
            run_id="run-1",
            verdict=Verdict(
                authority=VerdictAuthority.VERIFIER,
                success=True,
                message="leaked " + secret,
                evidence=json.dumps(
                    {"token": secret, "flag": "flag{keep}"}
                ).encode(),
            ),
            claims=[
                Claim(
                    id="claim-1",
                    run_id="run-1",
                    task_id="task-1",
                    kind=ClaimKind.FINDING,
                    description="found " + secret,
                    observation_ids=["obs-1"],
                    artifact_ids=["art-1"],
                )
            ],
            intents=[
                Intent(
                    id="intent-1",
                    run_id="run-1",
                    from_claim_ids=["claim-1"],
                    description="probe " + secret,
                    state=IntentState.OPEN,
                    attempt_ids=["attempt-1"],
                    error="err " + secret,
                )
            ],
            attempts=[
                IntentAttempt(
                    id="attempt-1",
                    run_id="run-1",
                    intent_id="intent-1",
                    session_id="session-1",
                    phase=IntentAttemptPhase.CONCLUDED,
                    started_at=at(),
                    conclusion="concluded " + secret,
                    error="err " + secret,
                )
            ],
            observations=[
                Observation(
                    id="obs-1",
                    run_id="run-1",
                    intent_id="intent-1",
                    attempt_id="attempt-1",
                    kind="kind",
                    summary="summary " + secret,
                    target="target " + secret,
                    evidence=[
                        Artifact(
                            id="art-1",
                            run_id="run-1",
                            attempt_id="attempt-1",
                            name="name " + secret,
                            media_type="type " + secret,
                            sha256="d" * 64,
                        )
                    ],
                    created_at=at(),
                )
            ],
            artifacts=[
                Artifact(
                    id="art-1",
                    run_id="run-1",
                    attempt_id="attempt-1",
                    name="name " + secret,
                    media_type="type " + secret,
                    sha256="d" * 64,
                )
            ],
            error="terminal " + secret,
        )
        out = redact_run_result(Redactor(secret), result)
        for value in (
            out.error,
            out.verdict.message,
            out.verdict.evidence.decode(),
            out.claims[0].description,
            out.intents[0].description,
            out.intents[0].error,
            out.attempts[0].conclusion,
            out.attempts[0].error,
            out.observations[0].summary,
            out.observations[0].target,
            out.observations[0].evidence[0].name,
            out.observations[0].evidence[0].media_type,
            out.artifacts[0].name,
            out.artifacts[0].media_type,
        ):
            self.assertNotIn(secret, value)
        self.assertIn("flag{keep}", out.verdict.evidence.decode())
        self.assertEqual(out.run_id, "run-1")
        self.assertEqual(out.verdict.authority, VerdictAuthority.VERIFIER)
        self.assertEqual(out.claims[0].id, "claim-1")
        self.assertEqual(out.intents[0].id, "intent-1")
        self.assertEqual(out.attempts[0].id, "attempt-1")
        self.assertEqual(out.observations[0].id, "obs-1")
        self.assertEqual(out.artifacts[0].sha256, "d" * 64)
        # The input and slices it shares are untouched.
        self.assertIn(secret, result.verdict.message)
        self.assertIn(secret, result.claims[0].description)
        self.assertIn(secret, result.observations[0].summary)
        self.assertEqual(result.claims[0].observation_ids, ["obs-1"])


if __name__ == "__main__":
    unittest.main()
