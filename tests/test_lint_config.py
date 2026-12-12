"""Keep local hooks, strict targets and the CI gates in sync."""

import tomllib
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]


class LintConfigTests(unittest.TestCase):
    def test_hooks_match_pinned_tools(self):
        pins = dict(
            line.split("==", 1)
            for line in (ROOT / "requirements-dev.txt").read_text().splitlines()
            if "==" in line and not line.startswith("#")
        )
        config = yaml.safe_load((ROOT / ".pre-commit-config.yaml").read_text())
        hooks = {
            hook["id"]: (repo["rev"].removeprefix("v"), hook)
            for repo in config["repos"]
            for hook in repo["hooks"]
        }
        for name in ("ruff-check", "ruff-format", "mypy", "bandit"):
            with self.subTest(hook=name):
                version, hook = hooks[name]
                self.assertEqual(version, pins[name.split("-")[0]])
                self.assertIn("pyproject.toml", " ".join(hook["args"]))
        self.assertEqual(hooks["ruff-format"][1]["stages"], ["manual"])
        self.assertFalse(hooks["mypy"][1]["pass_filenames"])
        self.assertIn("--strict", hooks["mypy"][1]["args"])
        self.assertIn("-ll", hooks["bandit"][1]["args"])

    def test_strict_targets_match_module_overrides(self):
        config = tomllib.loads((ROOT / "pyproject.toml").read_text())["tool"]["mypy"]
        targets = set()
        for entry in config["files"]:
            path = ROOT / entry
            self.assertTrue(path.exists(), entry)
            module = entry.removesuffix(".py").replace("/", ".")
            targets.add(module + ".*" if path.is_dir() else module)
        strict = set()
        for override in config["overrides"]:
            if override.get("strict"):
                modules = override["module"]
                strict.update([modules] if isinstance(modules, str) else modules)
        self.assertIn("red_harness.core.*", targets)
        self.assertEqual(targets, strict)

    def test_ci_uses_required_make_gates(self):
        jobs = yaml.safe_load((ROOT / ".github/workflows/ci.yml").read_text())["jobs"]
        for job, command in [
            ("lint", "make lint"),
            ("lint", "make lint-report"),
            ("test", "make compile test"),
        ]:
            with self.subTest(job=job, command=command):
                self.assertFalse(jobs[job].get("continue-on-error"))
                self.assertTrue(
                    any(
                        step.get("run", "").split(" PYTEST_ARGS=")[0] == command
                        and not step.get("continue-on-error")
                        for step in jobs[job]["steps"]
                    )
                )
