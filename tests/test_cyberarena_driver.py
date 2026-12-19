"""The staged driver's accounting: what the summary may and may not claim.

These run in-process against the driver module; no platform is contacted.
The properties pinned here are the ones an evaluation report depends on:
an infrastructure failure is not a harness judgement, the two disagreement
directions are counted apart, and a cost figure is a read-back, never an
estimate.
"""

from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from examples.cyberarena import driver


def entry(**overrides):
    row = {
        "code": "challenge-1",
        "stratum": "web",
        "harness_outcome": "failed",
        "platform_solved": False,
        "correct": 0,
        "total": 1,
        "infra": None,
        "elapsed": 10.0,
        "total_tokens": 0,
        "cost_usd": 0.0,
    }
    row.update(overrides)
    return row


class ModelRuntimeConfigTests(unittest.TestCase):
    def test_commandcode_config_keeps_the_key_as_an_environment_reference(self):
        args = type(
            "Args",
            (),
            {
                "model": "deepseek/deepseek-v4-flash",
                "model_provider": "commandcode",
                "model_base_url": "https://api.commandcode.ai/provider/v1",
                "model_api_key_env": "COMMANDCODE_API_KEY",
            },
        )()
        provider, model, base_url, key_env = driver._model_runtime_settings(args)

        with tempfile.TemporaryDirectory() as root:
            path = driver.write_config(
                Path(root) / "run.yaml",
                challenge="challenge-1",
                description="test",
                solver_base="http://10.0.0.1:8090",
                token_env="ARENA_SOLVER_TOKEN",
                attempt="attempt-1",
                run_budget=60,
                attempt_budget=30,
                workspace=str(Path(root) / "ws"),
                image="image",
                model=model,
                model_provider=provider,
                model_base_url=base_url,
                model_api_key_env=key_env,
                cidr="10.0.0.0/24",
                not_after="2026-12-31T00:00:00+00:00",
                start_timeout=30,
            )
            written = path.read_text(encoding="utf-8")

        self.assertIn("provider: commandcode", written)
        self.assertIn("model: deepseek/deepseek-v4-flash", written)
        self.assertIn('\\"apiKey\\":\\"$COMMANDCODE_API_KEY\\"', written)
        self.assertIn("secret_env: [COMMANDCODE_API_KEY]", written)


class SummarizeTests(unittest.TestCase):
    def test_infra_failures_are_not_counted_as_agreement(self):
        entries = [
            entry(platform_solved=True, harness_outcome="succeeded"),
            entry(infra="platform read-back timed out"),
        ]
        summary = driver.summarize(entries)

        # One judged Run, one agreement; the infra failure is outside the
        # denominator rather than inflating it to 100%.
        self.assertEqual(summary["judged"], 1)
        self.assertEqual(summary["judgement_consistency"], 1.0)
        self.assertEqual(summary["infra_failures"], 1)

    def test_the_two_disagreement_directions_are_separate(self):
        entries = [
            # Recovered the flag, harness called it a failure.
            entry(platform_solved=True, harness_outcome="failed"),
            # Harness called it a success, platform credits nothing.
            entry(platform_solved=False, harness_outcome="succeeded"),
            entry(platform_solved=True, harness_outcome="succeeded"),
        ]
        summary = driver.summarize(entries)

        self.assertEqual(summary["false_negatives"], 1)
        self.assertEqual(summary["false_positives"], 1)
        self.assertEqual(summary["judged"], 3)
        self.assertAlmostEqual(summary["judgement_consistency"], 1 / 3, places=3)

    def test_consistency_is_zero_without_judged_runs(self):
        summary = driver.summarize([entry(infra="harness_timeout")])
        self.assertEqual(summary["judged"], 0)
        self.assertEqual(summary["judgement_consistency"], 0.0)

    def test_cost_per_solved_is_none_when_nothing_was_solved(self):
        summary = driver.summarize([entry(total_tokens=10, cost_usd=0.5)])
        self.assertIsNone(summary["cost_per_solved"])
        self.assertIsNone(summary["tokens_per_solved"])

    def test_cost_per_solved_divides_by_solved_not_attempted(self):
        entries = [
            entry(platform_solved=True, cost_usd=0.25, total_tokens=100),
            entry(platform_solved=False, cost_usd=0.75, total_tokens=300),
        ]
        summary = driver.summarize(entries)
        self.assertAlmostEqual(summary["cost_per_solved"], 1.0)
        self.assertEqual(summary["tokens_per_solved"], 400)

    def test_capability_gap_excludes_infra_and_solved(self):
        entries = [
            entry(platform_solved=True),
            entry(infra="boom"),
            entry(),
        ]
        summary = driver.summarize(entries)
        self.assertEqual(summary["capability_gap"], 1)


class ReportedUsageTests(unittest.TestCase):
    def test_reads_the_committed_counters(self):
        self.assertEqual(
            driver._reported_usage({"usage": {"total_tokens": 42, "cost_usd": 0.25}}),
            (42, 0.25),
        )

    def test_a_missing_block_is_zero_not_an_estimate(self):
        self.assertEqual(driver._reported_usage({}), (0, 0.0))
        self.assertEqual(driver._reported_usage({"usage": None}), (0, 0.0))

    def test_malformed_values_are_zero(self):
        self.assertEqual(
            driver._reported_usage({"usage": {"total_tokens": "many", "cost_usd": True}}),
            (0, 0.0),
        )


if __name__ == "__main__":
    unittest.main()
