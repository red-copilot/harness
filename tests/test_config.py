"""Strict config decoding tests (port of internal/cli/config_v1_test.go)."""

import tempfile
import unittest
from pathlib import Path

from red_harness.config import _duration_seconds, load_config
from red_harness.core import HarnessError
from red_harness.intentest.retrieval import OfflineIntentGraph


def write(tmp: Path, text: str) -> Path:
    path = tmp / "run.yaml"
    path.write_text(text, encoding="utf-8")
    return path


BASE = """
apiVersion: harness/v4
task:
  id: task-1
  objective: find the flag
target:
  id: target-1
  addresses: ["10.0.0.1:80"]
reasoner:
  id: reasoner
executor:
  id: executor
"""


class ConfigTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)

    def test_accepts_v4_and_defaults_isolation(self):
        cfg = load_config(write(self.dir, BASE))
        self.assertEqual(cfg.apiVersion, "harness/v4")
        self.assertEqual(cfg.target.isolation, "caller_managed")
        self.assertEqual(cfg.task.accept_pattern, "")

    def test_intent_graph_resolves_beside_the_config(self):
        (self.dir / "graph.yaml").write_text(
            "steps:\n  - id: a\n    description: probe\nchains:\n"
            "  - id: c\n    goal_tags: [flag]\n    steps: [a]\n",
            encoding="utf-8",
        )
        cfg = load_config(write(self.dir, BASE + "\nintent_graph: graph.yaml\n"))
        self.assertEqual(cfg.intent_graph, str((self.dir / "graph.yaml").resolve()))
        self.assertIn("a", OfflineIntentGraph.load(cfg.intent_graph).steps)

    def test_skills_resolves_beside_the_config(self):
        (self.dir / "skills" / "submit-flag").mkdir(parents=True)
        (self.dir / "skills" / "submit-flag" / "SKILL.md").write_text(
            "---\nname: submit-flag\ndescription: submit\n---\nbody\n", encoding="utf-8"
        )
        cfg = load_config(write(self.dir, BASE + "\nskills: skills\n"))
        self.assertEqual(cfg.skills, str((self.dir / "skills").resolve()))
        self.assertIsNotNone(cfg.to_kernel_spec().materialize_skills)

    def test_without_skills_the_spec_carries_no_hook(self):
        cfg = load_config(write(self.dir, BASE))
        self.assertIsNone(cfg.to_kernel_spec().materialize_skills)

    def test_skills_rejects_a_missing_directory(self):
        with self.assertRaises(HarnessError):
            load_config(write(self.dir, BASE + "\nskills: no-such-dir\n"))

    def test_default_api_version(self):
        cfg = load_config(write(self.dir, BASE.replace("apiVersion: harness/v4\n", "")))
        self.assertEqual(cfg.apiVersion, "harness/v4")

    def test_rejects_legacy_keys(self):
        for key in ("workflow", "pi", "agents", "targets", "exploration"):
            with self.subTest(key):
                with self.assertRaises(HarnessError) as ctx:
                    load_config(write(self.dir, BASE + f"\n{key}: {{}}\n"))
                self.assertIn("legacy key", str(ctx.exception))

    def test_rejects_unknown_top_level_field(self):
        with self.assertRaises(HarnessError) as ctx:
            load_config(write(self.dir, BASE + "\nmystery: 1\n"))
        self.assertIn("unknown field", str(ctx.exception))

    def test_rejects_unknown_policy_field(self):
        with self.assertRaises(HarnessError):
            load_config(write(self.dir, BASE + "\npolicy:\n  nope: 1\n"))

    def test_rejects_bad_api_version(self):
        with self.assertRaises(HarnessError):
            load_config(write(self.dir, BASE.replace("harness/v4", "harness/v1")))

    def test_policy_durations_and_mapping(self):
        cfg = load_config(
            write(
                self.dir,
                BASE
                + """
policy:
  max_total_intents: 7
  max_concurrent_attempts: 2
  max_wall_time_per_attempt: 10m
  planner_heartbeat: 1500000000
  settle_grace: 20s
""",
            )
        )
        policy = cfg.policy.to_run_policy()
        self.assertEqual(policy.exploration.max_total_intents, 7)
        self.assertEqual(policy.exploration.max_concurrent_attempts, 2)
        self.assertEqual(policy.exploration.max_wall_time_per_attempt, 600.0)
        self.assertEqual(policy.exploration.planner_heartbeat, 1.5)
        self.assertEqual(policy.exploration.settle_grace, 20.0)

    def test_scope_parses_rfc3339_and_rejects_bad_time(self):
        cfg = load_config(
            write(
                self.dir,
                BASE
                + """
scope:
  id: eng-1
  authorization_ref: auth-1
  cidrs: ["10.0.0.0/8"]
  allowed_classes: ["info"]
  not_before: "2026-01-01T00:00:00Z"
""",
            )
        )
        scope = cfg.scope.to_scope()
        self.assertEqual(scope.id, "eng-1")
        self.assertIsNotNone(scope.not_before)

        bad = load_config(
            write(
                self.dir,
                BASE
                + """
scope:
  id: eng-1
  authorization_ref: auth-1
  not_before: "not-a-time"
""",
            )
        )
        with self.assertRaises(HarnessError):
            bad.scope.to_scope()

    def test_enforced_egress_is_wired_and_recorded(self):
        from red_harness.adapters.docker import EgressProvisioner

        text = BASE.replace(
            '  id: target-1\n  addresses: ["10.0.0.1:80"]',
            '  kind: image\n  id: target-1\n  image: target:test\n'
            '  addresses: ["target:18080"]',
        ) + """
scope:
  id: eng-1
  authorization_ref: auth-1
  cidrs: ["10.0.0.0/8"]
  egress:
    enforce: true
    allow: ["api.example.test:443"]
    image: proxy:test
"""
        cfg = load_config(write(self.dir, text))
        spec = cfg.to_kernel_spec(owner="db-owner")
        self.assertIsInstance(spec.provisioner, EgressProvisioner)
        self.assertEqual(
            spec.scope.to_dict()["egress"],
            {
                "enforce": True,
                "allow": ["api.example.test:443"],
                "image": "proxy:test",
            },
        )
        self.assertEqual(spec.scope.enforcement()["egress"], "enforced")

    def test_enforced_egress_fails_closed_for_unsupported_target(self):
        text = BASE + """
scope:
  id: eng-1
  authorization_ref: auth-1
  cidrs: ["10.0.0.0/8"]
  egress:
    enforce: true
    allow: ["api.example.test:443"]
    image: proxy:test
"""
        cfg = load_config(write(self.dir, text))
        with self.assertRaises(HarnessError):
            cfg.to_kernel_spec()

    def test_egress_rejects_malformed_declarations(self):
        for value in ("false", "[]"):
            with self.subTest(value=value):
                text = BASE + f"\\nscope:\\n  egress: {value}\\n"
                with self.assertRaises(HarnessError):
                    load_config(write(self.dir, text))
        text = BASE + """
scope:
  id: eng-1
  authorization_ref: auth-1
  cidrs: ["10.0.0.0/8"]
  egress:
    enforce: "true"
"""
        with self.assertRaises(HarnessError):
            load_config(write(self.dir, text))

    def test_budget_seconds(self):
        cfg = load_config(write(self.dir, BASE + "\nbudget:\n  wall_time_seconds: 30\n  max_tokens: 100\n"))
        budget = cfg.budget.to_budget()
        self.assertEqual(budget.wall_time, 30.0)
        self.assertEqual(budget.max_tokens, 100)

    def test_duration_forms(self):
        self.assertEqual(_duration_seconds(1_500_000_000), 1.5)
        self.assertEqual(_duration_seconds("1.5s"), 1.5)
        self.assertEqual(_duration_seconds("1m30s"), 90.0)
        with self.assertRaises(HarnessError):
            _duration_seconds("soon")


if __name__ == "__main__":
    unittest.main()
