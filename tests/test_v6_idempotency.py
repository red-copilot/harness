"""Command idempotency tests, ported from ``core/v6/idempotency_test.go``."""

from __future__ import annotations

import unittest

from red_harness.v6.errors import V6Error
from red_harness.v6.idempotency import (
    CommandFingerprint,
    CommandIndex,
    CommandReceipt,
    CommandRecord,
)


def fingerprint_for(value: str) -> str:
    return CommandFingerprint({"value": value})


class IdempotencyTest(unittest.TestCase):
    def test_command_idempotency_property(self) -> None:
        for seed in range(1000):
            command_id = f"c-{seed}"
            index = CommandIndex()
            first, replayed = index.Observe(
                CommandRecord(
                    command_id=command_id,
                    fingerprint=fingerprint_for("first"),
                    receipt=CommandReceipt(project_id="p-1", event_seq=1, revision=1),
                )
            )
            self.assertFalse(replayed)
            duplicate, replayed = index.Observe(
                CommandRecord(
                    command_id=command_id,
                    fingerprint=fingerprint_for("changed"),
                    receipt=CommandReceipt(project_id="p-2", event_seq=9, revision=9),
                )
            )
            self.assertTrue(replayed)
            lookup, ok = index.Lookup(command_id)
            self.assertEqual(duplicate, first)
            self.assertTrue(ok)
            self.assertEqual(lookup, first)
            self.assertEqual(index.Len(), 1)

    def test_command_index_dedupes_before_validating_replay(self) -> None:
        index = CommandIndex()
        first = CommandRecord(
            command_id="c-1",
            fingerprint=fingerprint_for("first"),
            receipt=CommandReceipt(project_id="p-1", event_seq=1, revision=1),
        )
        _, replayed = index.Observe(first)
        self.assertFalse(replayed)
        replayed_record, replayed = index.Observe(
            CommandRecord(command_id="c-1", fingerprint="invalid")
        )
        self.assertTrue(replayed)
        self.assertEqual(replayed_record, first)

    def test_invalid_record_fails_closed(self) -> None:
        index = CommandIndex()
        with self.assertRaises(V6Error):
            index.Observe(CommandRecord(command_id="", fingerprint=fingerprint_for("x")))


if __name__ == "__main__":
    unittest.main()
