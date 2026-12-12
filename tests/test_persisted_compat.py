"""Persisted Manifest and Checkpoint encoding compatibility gates."""

import json
import unittest
from datetime import UTC, datetime
from pathlib import Path

from red_harness.core import (
    AgentDescriptor,
    HarnessError,
    State,
    TargetSpec,
    Task,
    VerifierDescriptor,
    default_run_policy,
)
from red_harness.journal import (
    Board,
    Checkpoint,
    Manifest,
    checkpoint_from_dict,
    manifest_from_dict,
)

FIXTURES = Path(__file__).parent / "fixtures" / "persisted"


def fixture(name: str) -> dict[str, str]:
    return json.loads((FIXTURES / name).read_text(encoding="utf-8"))


def historical_manifest() -> Manifest:
    return Manifest(
        schema_version=5,
        run_id="historical-run-1",
        task=Task(id="task-1", objective="verify target"),
        target=TargetSpec(id="target-1", isolation="caller_managed"),
        policy=default_run_policy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=VerifierDescriptor(id="verifier"),
        created_at=datetime(2024, 1, 2, 3, 4, 5, tzinfo=UTC),
    )


def historical_checkpoint() -> Checkpoint:
    return Checkpoint(
        schema_version=1,
        state=State(
            run_id="historical-run-1",
            phase="running",
            head_seq=7,
            head_hash="a" * 64,
        ),
        board=Board(run_id="historical-run-1"),
    )


class PersistedCompatibilityTests(unittest.TestCase):
    def test_manifest_canonical_roundtrip_matches_historical_fixture(self):
        expected = fixture("manifest-v5.json")
        original = historical_manifest()
        original.validate()

        self.assertEqual(original.canonical_json().decode("utf-8"), expected["canonical_json"])
        self.assertEqual(original.digest(), expected["sha256"])

        restored = manifest_from_dict(json.loads(expected["canonical_json"]))
        restored.validate()
        self.assertEqual(restored.canonical_json(), expected["canonical_json"].encode("utf-8"))
        self.assertEqual(restored.digest(), expected["sha256"])

    def test_manifest_optional_fields_remain_omitted(self):
        encoded = historical_manifest().canonical_dict()

        self.assertNotIn("scope", encoded)
        self.assertNotIn("scope", encoded["policy"])
        self.assertNotIn("verification", encoded["policy"])
        self.assertNotIn("max_proposals", encoded["policy"]["exploration"])
        self.assertNotIn("stop_signal_file", encoded["policy"]["exploration"])
        self.assertNotIn("accept_pattern", encoded["task"])
        self.assertNotIn("addresses", encoded["target"])
        self.assertNotIn("config_digest", encoded["verifier"])

    def test_manifest_changed_value_changes_digest_and_invalid_schema_fails(self):
        original = historical_manifest()
        changed = historical_manifest()
        changed.run_id = "historical-run-2"
        self.assertNotEqual(original.digest(), changed.digest())

        changed.schema_version = 4
        with self.assertRaises(HarnessError):
            changed.digest()

    def test_checkpoint_canonical_roundtrip_matches_historical_fixture(self):
        expected = fixture("checkpoint-v1.json")
        original = historical_checkpoint()
        original.validate()

        self.assertEqual(original.canonical_json().decode("utf-8"), expected["canonical_json"])
        self.assertEqual(original.digest(), expected["sha256"])

        restored = checkpoint_from_dict(json.loads(expected["canonical_json"]))
        restored.validate()
        self.assertEqual(restored.canonical_json(), expected["canonical_json"].encode("utf-8"))
        self.assertEqual(restored.digest(), expected["sha256"])

    def test_checkpoint_optional_fields_remain_omitted(self):
        encoded = json.loads(historical_checkpoint().canonical_json())

        self.assertNotIn("outcome", encoded["state"])
        self.assertNotIn("usage", encoded["state"])
        self.assertNotIn("started_at", encoded["state"])
        self.assertNotIn("finished_at", encoded["state"])
        self.assertNotIn("error", encoded["state"])
        self.assertNotIn("claims", encoded["board"])
        self.assertNotIn("intents", encoded["board"])

    def test_checkpoint_changed_revision_changes_digest_and_invalid_values_fail(self):
        original = historical_checkpoint()
        changed = historical_checkpoint()
        changed.board.revision = 1
        self.assertNotEqual(original.digest(), changed.digest())

        changed.schema_version = 2
        with self.assertRaises(HarnessError):
            changed.digest()

        mismatched = historical_checkpoint()
        mismatched.board.run_id = "another-run"
        with self.assertRaises(HarnessError):
            mismatched.validate()


if __name__ == "__main__":
    unittest.main()
