"""Journal record contract tests.

Ported from ``core/record_test.go`` plus fail-closed and canonical-encoding
cases. The Python chain uses canonical JSON (sorted keys), so it is
self-consistent rather than byte-identical to a Go-written chain.
"""

from datetime import datetime, timezone
import json
import unittest

from red_harness.core import (
    Artifact,
    Claim,
    ClaimVerdict,
    CorruptJournal,
    Edge,
    HarnessError,
    Intent,
    IntentState,
    Observation,
    Phase,
    TargetBinding,
    Usage,
    canonical_json,
)
from red_harness.records import (
    AgentEventRecord,
    ClaimCreatedRecord,
    EdgeCreatedRecord,
    IntentProposedRecord,
    ObservationCreatedRecord,
    RECORD_CONTRACTS,
    Record,
    RecordType,
    RunCreatedRecord,
    RunFinalizedRecord,
    RunInterruptedRecord,
    RunPhaseRecord,
    RunResumedRecord,
    RunStateRecord,
    chain_hash,
    decode_record,
    encode_record,
    new_record,
    record_schema_version,
    record_types,
    verify_record_chain,
)

MANIFEST_DIGEST = "a" * 64


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def created(**overrides) -> RunCreatedRecord:
    values = {
        "task_id": "task-1",
        "target_id": "target-1",
        "manifest_digest": MANIFEST_DIGEST,
        "reasoner_id": "reasoner",
        "executor_id": "executor",
        "policy_digest": "policy",
    }
    values.update(overrides)
    return RunCreatedRecord(**values)


class NewRecordChainTests(unittest.TestCase):
    def test_new_record_decode_and_chain(self):
        timestamp = at(1)
        first = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, timestamp, created(), MANIFEST_DIGEST
        )
        second = encode_record(
            "run-1",
            2,
            RecordType.RUN_PHASE,
            timestamp,
            RunPhaseRecord(from_=Phase.QUEUED, to=Phase.PROVISIONING, at=timestamp),
            first.hash,
        )
        records = [first, second]
        verify_record_chain(MANIFEST_DIGEST, records)
        decoded = decode_record(first)
        self.assertIsInstance(decoded, RunCreatedRecord)
        self.assertEqual(decoded.task_id, "task-1")
        self.assertEqual(len(first.hash), 64)
        int(first.hash, 16)

    def test_new_record_is_an_alias(self):
        self.assertIs(new_record, encode_record)

    def test_envelope_round_trips_through_to_dict(self):
        record = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, at(1), created(), MANIFEST_DIGEST
        )
        data = record.to_dict()
        self.assertEqual(data["run_id"], "run-1")
        self.assertEqual(data["seq"], 1)
        self.assertEqual(data["type"], "run.created")
        self.assertEqual(data["schema_version"], 1)
        self.assertEqual(data["payload"]["task_id"], "task-1")
        self.assertTrue(data["at"].endswith("Z"))
        self.assertEqual(data["prev_hash"], MANIFEST_DIGEST)


class VerifyChainRejectsTamperingTests(unittest.TestCase):
    def setUp(self):
        self.first = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, at(1), created(), MANIFEST_DIGEST
        )

    def test_tampered_payload_is_rejected(self):
        tampered = self.first
        tampered.payload = b'{"task_id":"other"}'
        with self.assertRaises(CorruptJournal):
            verify_record_chain(MANIFEST_DIGEST, [tampered])

    def test_broken_prev_hash_is_rejected(self):
        tampered = self.first
        tampered.prev_hash = "b" * 64
        with self.assertRaises(CorruptJournal):
            verify_record_chain(MANIFEST_DIGEST, [tampered])

    def test_unknown_schema_version_is_rejected(self):
        tampered = self.first
        tampered.schema_version = 2
        with self.assertRaises(HarnessError):
            verify_record_chain(MANIFEST_DIGEST, [tampered])

    def test_short_manifest_digest_is_rejected(self):
        with self.assertRaises(HarnessError):
            verify_record_chain("short", [self.first])

    def test_sequence_gap_is_rejected(self):
        second = encode_record(
            "run-1",
            3,
            RecordType.RUN_PHASE,
            at(1),
            RunPhaseRecord(from_=Phase.QUEUED, to=Phase.PROVISIONING, at=at(1)),
            self.first.hash,
        )
        with self.assertRaises(CorruptJournal):
            verify_record_chain(MANIFEST_DIGEST, [self.first, second])

    def test_mixed_run_ids_are_rejected(self):
        other = encode_record(
            "run-2",
            2,
            RecordType.RUN_PHASE,
            at(1),
            RunPhaseRecord(from_=Phase.QUEUED, to=Phase.PROVISIONING, at=at(1)),
            self.first.hash,
        )
        with self.assertRaises(HarnessError):
            verify_record_chain(MANIFEST_DIGEST, [self.first, other])

    def test_empty_run_id_is_rejected(self):
        record = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, at(1), RunCreatedRecord(), MANIFEST_DIGEST
        )
        record.run_id = ""
        with self.assertRaises(HarnessError):
            verify_record_chain(MANIFEST_DIGEST, [record])

    def test_chain_hash_requires_a_sha256_previous_hash(self):
        with self.assertRaises(HarnessError):
            chain_hash("short", self.first)


class NewRecordRejectsInvalidInputTests(unittest.TestCase):
    def test_invalid_cases(self):
        cases = [
            ("unknown type", "nope", RunCreatedRecord(), MANIFEST_DIGEST),
            ("wrong payload", RecordType.RUN_CREATED, RunPhaseRecord(), MANIFEST_DIGEST),
            ("short prev", RecordType.RUN_CREATED, RunCreatedRecord(), "short"),
            ("empty run", RecordType.RUN_CREATED, RunCreatedRecord(), MANIFEST_DIGEST),
        ]
        for name, typ, payload, prev in cases:
            with self.subTest(name=name):
                run_id = "" if name == "empty run" else "run-1"
                with self.assertRaises(HarnessError):
                    encode_record(run_id, 1, typ, at(1), payload, prev)

    def test_zero_sequence_is_rejected(self):
        with self.assertRaises(HarnessError):
            encode_record("run-1", 0, RecordType.RUN_CREATED, at(1), RunCreatedRecord(), MANIFEST_DIGEST)

    def test_missing_time_is_rejected(self):
        with self.assertRaises(HarnessError):
            encode_record("run-1", 1, RecordType.RUN_CREATED, None, RunCreatedRecord(), MANIFEST_DIGEST)

    def test_payload_subclass_is_rejected(self):
        class Subclass(RunCreatedRecord):
            pass

        with self.assertRaises(HarnessError):
            encode_record("run-1", 1, RecordType.RUN_CREATED, at(1), Subclass(), MANIFEST_DIGEST)


class RecordTypesAndVersionsTests(unittest.TestCase):
    def test_types_are_sorted_and_non_empty(self):
        types = record_types()
        self.assertTrue(types)
        self.assertEqual(types, sorted(types))
        self.assertEqual(len(types), len(set(types)))
        self.assertEqual(len(types), len(RECORD_CONTRACTS))

    def test_every_go_constant_is_registered(self):
        constants = {
            value
            for name, value in vars(RecordType).items()
            if not name.startswith("_") and isinstance(value, str)
        }
        self.assertEqual(constants, set(RECORD_CONTRACTS))

    def test_claim_created_version(self):
        self.assertEqual(record_schema_version(RecordType.CLAIM_CREATED), (1, True))

    def test_unknown_type_has_no_version(self):
        self.assertEqual(record_schema_version("nope"), (0, False))


class DecodeFailClosedTests(unittest.TestCase):
    def record(self, typ, version=1, payload=b"{}") -> Record:
        return Record(
            run_id="run-1",
            seq=1,
            type=typ,
            schema_version=version,
            at=at(1),
            payload=payload,
            prev_hash=MANIFEST_DIGEST,
        )

    def test_unknown_type(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record("nope"))

    def test_wrong_version(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record(RecordType.RUN_CREATED, version=2))

    def test_invalid_json(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record(RecordType.RUN_CREATED, payload=b"{"))

    def test_empty_payload(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record(RecordType.RUN_CREATED, payload=b""))

    def test_non_object_payload(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record(RecordType.RUN_CREATED, payload=b"[]"))

    def test_wrong_field_type(self):
        with self.assertRaises(HarnessError):
            decode_record(self.record(RecordType.RUN_CREATED, payload=b'{"task_id":1}'))

    def test_malformed_variants_never_leak_other_exceptions(self):
        payloads = [b"{}", b"", b"[]", b"null", b"{", b'{"task_id":1}', b'{"at":"nope"}']
        for typ in (RecordType.RUN_CREATED, RecordType.RUN_PHASE, RecordType.INTENT_PROPOSED, "nope"):
            for version in (0, 1, 2):
                for payload in payloads:
                    with self.subTest(typ=typ, version=version, payload=payload):
                        try:
                            decode_record(self.record(typ, version=version, payload=payload))
                        except HarnessError:
                            pass
                        except Exception as err:  # pragma: no cover - failure path
                            self.fail(f"leaked {type(err).__name__}: {err}")

    def test_null_payload_decodes_to_zero_payload(self):
        decoded = decode_record(self.record(RecordType.RUN_CREATED, payload=b"null"))
        self.assertEqual(decoded, RunCreatedRecord())


class CanonicalPayloadTests(unittest.TestCase):
    def payload(self, record) -> dict:
        return json.loads(record.payload)

    def test_keys_are_sorted(self):
        record = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, at(1), created(), MANIFEST_DIGEST
        )
        keys = list(self.payload(record))
        self.assertEqual(keys, sorted(keys))

    def test_no_html_escaping(self):
        record = encode_record(
            "run-1",
            1,
            RecordType.RUN_INTERRUPTED,
            at(1),
            RunInterruptedRecord(reason="<script>&\u00e9\u2603", at=at(1)),
            MANIFEST_DIGEST,
        )
        self.assertIn("é☃".encode(), record.payload)
        self.assertIn(b"<script>&", record.payload)
        self.assertNotIn(b"\\u003c", record.payload)

    def test_omitempty_drops_zero_values(self):
        record = encode_record(
            "run-1", 1, RecordType.RUN_STATE, at(1), RunStateRecord(), MANIFEST_DIGEST
        )
        self.assertEqual(self.payload(record), {"usage": {}})

    def test_required_fields_are_kept_when_empty(self):
        record = encode_record(
            "run-1", 1, RecordType.RUN_CREATED, at(1), RunCreatedRecord(), MANIFEST_DIGEST
        )
        self.assertEqual(
            set(self.payload(record)),
            {
                "task_id",
                "target_id",
                "manifest_digest",
                "reasoner_id",
                "executor_id",
                "policy_digest",
            },
        )
        self.assertEqual(self.payload(record)["task_id"], "")

    def test_omitempty_keeps_zero_list_element_fields(self):
        record = encode_record(
            "run-1",
            1,
            RecordType.RUN_FINALIZED,
            at(1),
            RunFinalizedRecord(
                outcome="failed",
                verdict_claims=[ClaimVerdict(claim_id="c-1", level=0, note="")],
                at=at(1),
            ),
            MANIFEST_DIGEST,
        )
        claims = self.payload(record)["verdict_claims"]
        self.assertEqual(claims, [{"claim_id": "c-1", "level": 0}])

    def test_empty_list_elements_are_kept_in_non_empty_lists(self):
        record = encode_record(
            "run-1",
            1,
            RecordType.RUN_RESUMED,
            at(1),
            # An empty string element is zero but still a list element.
            RunResumedRecord(head_seq=3, normalizations=[""]),
            MANIFEST_DIGEST,
        )
        self.assertEqual(self.payload(record)["normalizations"], [""])

    def test_timestamps_are_rfc3339_utc(self):
        from red_harness.records import RunInterruptedRecord

        interrupted = encode_record(
            "run-1",
            1,
            RecordType.RUN_INTERRUPTED,
            at(1),
            RunInterruptedRecord(reason="stop", at=at(2)),
            MANIFEST_DIGEST,
        )
        self.assertEqual(self.payload(interrupted)["at"], "1970-01-01T00:00:02Z")
        self.assertTrue(interrupted.to_dict()["at"].endswith("Z"))

    def test_agent_event_raw_message_round_trips(self):
        record = encode_record(
            "run-1",
            1,
            RecordType.AGENT_EVENT,
            at(1),
            AgentEventRecord(native_type="turn", data=b'{"text":"hi"}'),
            MANIFEST_DIGEST,
        )
        self.assertEqual(self.payload(record), {"native_type": "turn", "data": {"text": "hi"}})
        decoded = decode_record(record)
        self.assertEqual(decoded.data, canonical_json({"text": "hi"}))

    def test_invalid_raw_message_fails_closed(self):
        with self.assertRaises(HarnessError):
            encode_record(
                "run-1",
                1,
                RecordType.AGENT_EVENT,
                at(1),
                AgentEventRecord(native_type="turn", data=b"{"),
                MANIFEST_DIGEST,
            )


class NestedEntityTests(unittest.TestCase):
    def test_claim_record_round_trip(self):
        claim = Claim(
            id="claim-1",
            run_id="run-1",
            task_id="task-1",
            kind="finding",
            description="found <b>it</b>",
            observation_ids=["obs-1"],
            created_at=at(1),
        )
        record = encode_record(
            "run-1", 1, RecordType.CLAIM_CREATED, at(1), ClaimCreatedRecord(claim=claim), MANIFEST_DIGEST
        )
        decoded = decode_record(record)
        self.assertIsInstance(decoded, ClaimCreatedRecord)
        self.assertEqual(decoded.claim.id, "claim-1")
        self.assertEqual(decoded.claim.observation_ids, ["obs-1"])
        self.assertEqual(decoded.claim.created_at, at(1))

    def test_intent_class_maps_to_go_class_key(self):
        intent = Intent(
            id="intent-1",
            run_id="run-1",
            from_claim_ids=["claim-1"],
            description="probe",
            state=IntentState.OPEN,
            class_="info",
            created_at=at(1),
        )
        record = encode_record(
            "run-1",
            1,
            RecordType.INTENT_PROPOSED,
            at(1),
            IntentProposedRecord(intent=intent),
            MANIFEST_DIGEST,
        )
        self.assertEqual(json.loads(record.payload)["intent"]["class"], "info")
        decoded = decode_record(record)
        self.assertEqual(decoded.intent.class_, "info")

    def test_edge_maps_from_key(self):
        edge = Edge(run_id="run-1", from_id="a", rel="spawns", to_id="b", created_at=at(1))
        record = encode_record(
            "run-1", 1, RecordType.EDGE_CREATED, at(1), EdgeCreatedRecord(edge=edge), MANIFEST_DIGEST
        )
        payload = json.loads(record.payload)["edge"]
        self.assertEqual(payload["from"], "a")
        self.assertNotIn("from_id", payload)
        decoded = decode_record(record)
        self.assertEqual(decoded.edge.from_id, "a")
        self.assertEqual(decoded.edge.rel, "spawns")

    def test_target_binding_is_typed(self):
        from red_harness.records import TargetProvisionedRecord

        binding = TargetBinding(target_id="target-1", isolation="caller_managed", addresses=["10.0.0.1"])
        record = encode_record(
            "run-1",
            1,
            RecordType.TARGET_PROVISIONED,
            at(1),
            TargetProvisionedRecord(binding=binding),
            MANIFEST_DIGEST,
        )
        decoded = decode_record(record)
        self.assertIsInstance(decoded.binding, TargetBinding)
        self.assertEqual(decoded.binding.addresses, ["10.0.0.1"])

    def test_observation_with_evidence_round_trips(self):
        artifact = Artifact(
            id="a" * 64,
            run_id="run-1",
            attempt_id="attempt-1",
            session_id="session-1",
            name="out.txt",
            media_type="text/plain",
            size=3,
            sha256="a" * 64,
            created_at=at(1),
        )
        observation = Observation(
            id="obs-1",
            run_id="run-1",
            intent_id="intent-1",
            attempt_id="attempt-1",
            kind="command",
            summary="ran it",
            target="10.0.0.1",
            evidence=[artifact],
            created_at=at(1),
        )
        record = encode_record(
            "run-1",
            1,
            RecordType.OBSERVATION_CREATED,
            at(1),
            ObservationCreatedRecord(observation=observation),
            MANIFEST_DIGEST,
        )
        decoded = decode_record(record)
        self.assertEqual(decoded.observation.evidence[0].name, "out.txt")
        self.assertFalse(decoded.observation.evidence[0].redacted)


if __name__ == "__main__":
    unittest.main()
