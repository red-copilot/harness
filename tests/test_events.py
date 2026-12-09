"""Canonical event contract tests.

``core/events.go`` has no dedicated ``_test.go`` file, so these cases cover the
same contract surface as ``core/record_test.go``: happy-path construction,
version registry, deterministic ordering and fail-closed construction/decoding.
"""

import json
import unittest
from datetime import datetime, timezone

from red_harness.core import (
    HarnessError,
    Intent,
    IntentProposal,
    IntentState,
    Phase,
    TargetBinding,
    canonical_json,
)
from red_harness.events import (
    EVENT_CONTRACTS,
    AgentEventPayload,
    AgentRole,
    AgentSessionStartedPayload,
    AuthorityProgressPayload,
    Completion,
    ContextTruncatedPayload,
    Event,
    EventType,
    IntentPayload,
    IntentRejectedPayload,
    ReasonPayload,
    RunCreatedPayload,
    RunFinalizedPayload,
    RunPhasePayload,
    RunProvisionedPayload,
    decode_event,
    event_schema_version,
    event_types,
    new_event,
)


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


class NewEventTests(unittest.TestCase):
    def test_new_event_round_trips(self):
        event = new_event(
            "run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload(task_id="t", target_id="g")
        )
        self.assertEqual(event.schema_version, 1)
        self.assertEqual(event.type, "run.created")
        self.assertEqual(event.run_id, "run-1")
        self.assertEqual(event.time, at(1))
        self.assertIsInstance(event.data, bytes)
        self.assertEqual(json.loads(event.data), {"task_id": "t", "target_id": "g"})
        decoded = decode_event(event)
        self.assertIsInstance(decoded, RunCreatedPayload)
        self.assertEqual(decoded.task_id, "t")

    def test_time_is_normalized_to_utc(self):
        local = datetime(1970, 1, 1, 0, 0, 1, tzinfo=timezone.utc)
        event = new_event("run-1", EventType.RUN_PHASE, local, RunPhasePayload(phase=Phase.RUNNING))
        self.assertEqual(event.time.tzinfo, timezone.utc)
        self.assertTrue(event.to_dict()["time"].endswith("Z"))

    def test_sequence_is_not_assigned_by_new_event(self):
        event = new_event("run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload())
        self.assertEqual(event.seq, 0)

    def test_unknown_event_type_is_rejected(self):
        with self.assertRaises(HarnessError):
            new_event("run-1", "nope", at(1), RunCreatedPayload())

    def test_missing_time_is_rejected(self):
        with self.assertRaises(HarnessError):
            new_event("run-1", EventType.RUN_CREATED, None, RunCreatedPayload())

    def test_wrong_payload_type_is_rejected(self):
        with self.assertRaises(HarnessError):
            new_event("run-1", EventType.RUN_CREATED, at(1), RunPhasePayload())

    def test_payload_subclass_is_rejected(self):
        class Subclass(RunCreatedPayload):
            pass

        with self.assertRaises(HarnessError):
            new_event("run-1", EventType.RUN_CREATED, at(1), Subclass())

    def test_non_dataclass_payload_is_rejected(self):
        with self.assertRaises(HarnessError):
            new_event("run-1", EventType.RUN_CREATED, at(1), {"task_id": "t"})

    def test_invalid_raw_message_fails_closed(self):
        with self.assertRaises(HarnessError):
            new_event(
                "run-1",
                EventType.AGENT,
                at(1),
                AgentEventPayload(native_type="turn", data=b"{"),
            )


class EventTypesAndVersionsTests(unittest.TestCase):
    def test_types_are_sorted_and_unique(self):
        types = event_types()
        self.assertTrue(types)
        self.assertEqual(types, sorted(types))
        self.assertEqual(len(types), len(set(types)))
        self.assertEqual(len(types), len(EVENT_CONTRACTS))

    def test_every_go_constant_is_registered(self):
        constants = {
            value
            for name, value in vars(EventType).items()
            if not name.startswith("_") and isinstance(value, str)
        }
        self.assertEqual(constants, set(EVENT_CONTRACTS))

    def test_versions(self):
        expected = {
            EventType.RUN_CREATED: 1,
            EventType.RUN_PROVISIONED: 2,
            EventType.AGENT: 2,
            EventType.REASON_STARTED: 2,
            EventType.REASON_COMPLETED: 2,
            EventType.REASON_REJECTED: 2,
            EventType.INTENT_CREATED: 2,
            EventType.INTENT_REJECTED: 2,
            EventType.ATTEMPT_STARTED: 2,
            EventType.ATTEMPT_CONCLUDED: 2,
            EventType.ATTEMPT_FAILED: 2,
            EventType.CLAIM_CREATED: 1,
        }
        for typ, version in expected.items():
            with self.subTest(typ=typ):
                self.assertEqual(event_schema_version(typ), (version, True))
                self.assertEqual(new_event("run-1", typ, at(1), EVENT_CONTRACTS[typ].payload()).schema_version, version)

    def test_unknown_type_has_no_version(self):
        self.assertEqual(event_schema_version("nope"), (0, False))


class CanonicalEventPayloadTests(unittest.TestCase):
    def payload(self, event) -> dict:
        return json.loads(event.data)

    def test_keys_are_sorted(self):
        event = new_event(
            "run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload(task_id="t", target_id="g")
        )
        keys = list(self.payload(event))
        self.assertEqual(keys, sorted(keys))

    def test_no_html_escaping(self):
        event = new_event(
            "run-1",
            EventType.RUN_CREATED,
            at(1),
            RunCreatedPayload(task_id="<script>&", target_id="é☃"),
        )
        self.assertIn(b"<script>&", event.data)
        self.assertIn("é☃".encode(), event.data)
        self.assertNotIn(b"\\u003c", event.data)

    def test_omitempty_drops_zero_values(self):
        event = new_event(
            "run-1", EventType.CONTEXT_TRUNCATED, at(1), ContextTruncatedPayload(context="board")
        )
        # dropped has no omitempty; candidates/kept/attempt_id do.
        self.assertEqual(self.payload(event), {"context": "board", "dropped": 0})

    def test_required_fields_are_kept_when_empty(self):
        event = new_event("run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload())
        self.assertEqual(self.payload(event), {"task_id": "", "target_id": ""})

    def test_raw_message_round_trips(self):
        event = new_event(
            "run-1",
            EventType.AGENT,
            at(1),
            AgentEventPayload(native_type="turn", data=b'{"text":"hi"}'),
        )
        self.assertEqual(self.payload(event), {"native_type": "turn", "data": {"text": "hi"}})
        decoded = decode_event(event)
        self.assertEqual(decoded.data, canonical_json({"text": "hi"}))

    def test_completion_omitempty(self):
        event = new_event(
            "run-1", EventType.AUTHORITY_COMPLETED, at(1), AuthorityProgressPayload(completion=Completion())
        )
        self.assertEqual(self.payload(event), {"completion": {}})
        event = new_event(
            "run-1",
            EventType.AUTHORITY_COMPLETED,
            at(1),
            AuthorityProgressPayload(completion=Completion(done=True, progress=2, total=3)),
        )
        self.assertEqual(self.payload(event)["completion"], {"done": True, "progress": 2, "total": 3})


class TypedPayloadDecodeTests(unittest.TestCase):
    def test_reason_payload_maps_intent_from_key(self):
        event = new_event(
            "run-1",
            EventType.REASON_COMPLETED,
            at(1),
            ReasonPayload(
                board_revision=4,
                can_create_intent=True,
                intents=[IntentProposal(
                    from_ids=["claim-1"], description="probe", class_="info", target="10.0.0.1"
                )],
            ),
        )
        payload = json.loads(event.data)
        self.assertEqual(payload["intents"][0]["from"], ["claim-1"])
        self.assertEqual(payload["intents"][0]["class"], "info")
        decoded = decode_event(event)
        self.assertEqual(decoded.intents[0].from_ids, ["claim-1"])
        self.assertEqual(decoded.intents[0].class_, "info")

    def test_intent_payload_is_typed(self):
        intent = Intent(
            id="intent-1",
            run_id="run-1",
            from_claim_ids=["claim-1"],
            description="probe",
            state=IntentState.OPEN,
            created_at=at(1),
        )
        event = new_event("run-1", EventType.INTENT_CREATED, at(1), IntentPayload(intent=intent))
        decoded = decode_event(event)
        self.assertIsInstance(decoded.intent, Intent)
        self.assertEqual(decoded.intent.id, "intent-1")

    def test_run_provisioned_target_is_typed(self):
        binding = TargetBinding(target_id="target-1", isolation="caller_managed", addresses=["10.0.0.1"])
        event = new_event(
            "run-1", EventType.RUN_PROVISIONED, at(1), RunProvisionedPayload(target=binding)
        )
        self.assertEqual(json.loads(event.data)["target"]["target_id"], "target-1")
        decoded = decode_event(event)
        self.assertIsInstance(decoded.target, TargetBinding)

    def test_agent_session_role_is_kept(self):
        event = new_event(
            "run-1",
            EventType.AGENT_SESSION_STARTED,
            at(1),
            AgentSessionStartedPayload(session_id="s-1", role=AgentRole.EXECUTOR),
        )
        self.assertEqual(json.loads(event.data), {"session_id": "s-1", "role": "executor"})
        self.assertTrue(AgentRole.valid(AgentRole.REASONER))
        self.assertFalse(AgentRole.valid("operator"))

    def test_run_finalized_payload(self):
        event = new_event(
            "run-1",
            EventType.RUN_FINALIZED,
            at(1),
            RunFinalizedPayload(outcome="succeeded"),
        )
        self.assertEqual(json.loads(event.data), {"outcome": "succeeded"})

    def test_intent_rejected_requires_reason(self):
        event = new_event(
            "run-1",
            EventType.INTENT_REJECTED,
            at(1),
            IntentRejectedPayload(board_revision=2, reason="slot not free"),
        )
        self.assertEqual(
            json.loads(event.data), {"board_revision": 2, "reason": "slot not free"}
        )


class EventEnvelopeTests(unittest.TestCase):
    def test_to_dict_omits_empty_optional_fields(self):
        event = new_event("run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload(task_id="t"))
        data = event.to_dict()
        self.assertNotIn("session_id", data)
        self.assertNotIn("raw", data)
        self.assertEqual(data["data"], {"task_id": "t", "target_id": ""})
        self.assertEqual(data["source"], "")

    def test_to_dict_includes_session_id_and_raw(self):
        event = new_event("run-1", EventType.AGENT, at(1), AgentEventPayload(native_type="turn"))
        event.session_id = "session-1"
        event.source = "executor"
        event.raw = b'{"native":"turn"}'
        data = event.to_dict()
        self.assertEqual(data["session_id"], "session-1")
        self.assertEqual(data["source"], "executor")
        self.assertEqual(data["raw"], {"native": "turn"})

    def test_invalid_raw_envelope_fails_closed(self):
        event = Event(type=EventType.AGENT, raw=b"{")
        with self.assertRaises(HarnessError):
            event.to_dict()


class DecodeEventFailClosedTests(unittest.TestCase):
    def test_unknown_type(self):
        with self.assertRaises(HarnessError):
            decode_event(Event(type="nope", schema_version=1, data=b"{}"))

    def test_wrong_version(self):
        event = new_event("run-1", EventType.RUN_CREATED, at(1), RunCreatedPayload())
        event.schema_version = 2
        with self.assertRaises(HarnessError):
            decode_event(event)

    def test_malformed_payload(self):
        with self.assertRaises(HarnessError):
            decode_event(Event(type=EventType.RUN_CREATED, schema_version=1, data=b"{"))

    def test_non_object_payload(self):
        with self.assertRaises(HarnessError):
            decode_event(Event(type=EventType.RUN_CREATED, schema_version=1, data=b"[]"))

    def test_missing_payload_decodes_to_zero_payload(self):
        decoded = decode_event(Event(type=EventType.RUN_CREATED, schema_version=1, data=None))
        self.assertEqual(decoded, RunCreatedPayload())


if __name__ == "__main__":
    unittest.main()
