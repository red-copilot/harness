"""Event-chain verification tests, ported from ``core/v6/chain_test.go``."""

from __future__ import annotations

import random
import unittest
from dataclasses import replace

from test_v6_helpers import ChainFixture

from red_harness.v6.errors import ChainError, ProjectionError
from red_harness.v6.event import (
    EventWorkerRegistered,
    VerifyProjectChain,
    WorkerRegisteredPayload,
)
from red_harness.v6.projection import NewProjection


class ChainTest(unittest.TestCase):
    def test_chain_verification_property(self) -> None:
        # Go used testing/quick over int64 seeds; iterate seeds deterministically.
        for seed in range(100):
            rng = random.Random(seed)
            chain = ChainFixture()
            count = 1 + rng.randrange(5)
            for index in range(count):
                chain.append(
                    EventWorkerRegistered,
                    f"c-worker-{index}",
                    "server",
                    WorkerRegisteredPayload(
                        worker_id=f"w-{index}",
                        kind="mock",
                        capabilities=["explore"],
                    ),
                )
            VerifyProjectChain(chain.events)
            target = rng.randrange(len(chain.events))
            tampered = [replace(event) for event in chain.events]
            tampered[target] = replace(tampered[target], actor="attacker")
            with self.assertRaises(ChainError):
                VerifyProjectChain(tampered)

    def test_chain_detects_missing_and_duplicated_events(self) -> None:
        chain = ChainFixture()
        chain.add_finding("f-1", "one")
        chain.add_finding("f-2", "two")
        VerifyProjectChain(chain.events)

        missing = [replace(event) for event in chain.events]
        del missing[1]
        with self.assertRaises(ChainError):
            VerifyProjectChain(missing)

        duplicated = [replace(event) for event in chain.events]
        duplicated.append(duplicated[1])
        with self.assertRaises(ChainError):
            VerifyProjectChain(duplicated)

    def test_chain_rejects_wrong_genesis_and_payload_mutation(self) -> None:
        chain = ChainFixture()
        chain.add_finding("f-1", "one")
        wrong_genesis = [replace(event) for event in chain.events]
        wrong_genesis[0] = replace(wrong_genesis[0], prev_hash="sha256:" + f"{7:064x}")
        with self.assertRaises(ChainError):
            VerifyProjectChain(wrong_genesis)

        mutated = [replace(event) for event in chain.events]
        mutated[1] = replace(mutated[1], payload=b'{"fact":{"id":"f-1"}}')
        with self.assertRaises(ChainError):
            VerifyProjectChain(mutated)

    def test_projection_rejects_non_canonical_hash(self) -> None:
        chain = ChainFixture()
        projection = NewProjection()
        event = replace(chain.events[0])
        replacement = "0"
        if event.hash[-1:] == replacement:
            replacement = "1"
        event = replace(event, hash=event.hash[:-1] + replacement)
        self.assertNotEqual(event.hash, chain.events[0].hash)
        with self.assertRaisesRegex(ProjectionError, "event hash does not match recomputed"):
            projection.Apply(event)


if __name__ == "__main__":
    unittest.main()
