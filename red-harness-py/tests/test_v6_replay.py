"""Full vs incremental replay tests, ported from ``core/v6/replay_test.go``."""

from __future__ import annotations

import random
import unittest

from test_v6_helpers import ChainFixture

from red_harness.v6.event import EventHintCreated, HintCreatedPayload
from red_harness.v6.projection import NewProjection, Replay
from red_harness.v6.sealed import SealText
from red_harness.v6.types import Hint, HintActive


class ReplayTest(unittest.TestCase):
    def test_replay_split_property(self) -> None:
        for seed in range(100):
            rng = random.Random(seed)
            chain = ChainFixture()
            count = rng.randrange(6)
            for index in range(count):
                at = chain.next_at()
                hint = Hint(
                    id=f"h-{index}",
                    project_id=chain.project.id,
                    author="operator",
                    body=SealText(chain.redactor, f"hint {index}"),
                    state=HintActive,
                    created_at=at,
                )
                chain.append(
                    EventHintCreated,
                    f"c-hint-{index}",
                    "operator",
                    HintCreatedPayload(hint=hint),
                )
            full = Replay(chain.events)
            split = rng.randrange(len(chain.events) + 1)
            incremental = NewProjection()
            for event in chain.events[:split]:
                incremental.Apply(event)
            for event in chain.events[split:]:
                incremental.Apply(event)
            self.assertEqual(full, incremental)
            self.assertEqual(full.Digest(), incremental.Digest())


if __name__ == "__main__":
    unittest.main()
