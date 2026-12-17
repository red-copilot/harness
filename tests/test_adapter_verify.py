"""Tests for the external command verifier (port of verify/command_test.go)."""

import json
import tempfile
import time
import unittest
from pathlib import Path

from red_harness.adapters import verify
from red_harness.adapters.verify import Command
from red_harness.core import HarnessError, Task
from red_harness.engine.ports import VerifyRequest


def _write_executable(path: Path, script: str) -> str:
    path.write_text(script, encoding="utf-8")
    path.chmod(0o700)
    return str(path)


class VerifierTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.dir = Path(self._tmp.name)

    def test_passes_json_and_returns_verdict(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\n"
            "read -r line\n"
            "printf '%s' \"$line\" > \"$CAPTURE\"\n"
            "printf '{\"success\":true,\"score\":42,\"message\":\"verified\","
            "\"evidence\":[{\"kind\":\"flag\"}]}'\n",
        )
        capture = self.dir / "request.json"
        verifier = Command(path=script, env=[f"CAPTURE={capture}"])
        verdict = verifier.verify(
            VerifyRequest(
                run_id="run_1",
                task=Task(id="task", objective="solve"),
                target=None,
                evidence_dir=str(self.dir),
            )
        )
        self.assertTrue(verdict.success)
        self.assertEqual(verdict.score, 42)
        self.assertEqual(verdict.message, "verified")

        request = json.loads(capture.read_text(encoding="utf-8"))
        self.assertEqual(request["run_id"], "run_1")
        self.assertEqual(request["task"]["id"], "task")
        self.assertEqual(request["task"]["objective"], "solve")
        self.assertEqual(request["evidence_dir"], str(self.dir))
        self.assertIn("target", request)

    def test_fails_closed_on_nonzero_exit(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\nexit 3\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(VerifyRequest(run_id="r", task=None, target=None))
        self.assertIn("verifier process", str(ctx.exception))

    def test_fails_closed_on_invalid_json(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\necho not-json\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(VerifyRequest(run_id="r", task=None, target=None))
        self.assertIn("invalid JSON", str(ctx.exception))

    def test_rejects_missing_script(self):
        with self.assertRaises(HarnessError):
            Command(path=str(self.dir / "missing")).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )

    def test_timeout_fails_closed(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\nsleep 5\ncat >/dev/null\n",
        )
        started = time.monotonic()
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script, timeout=0.2).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        elapsed = time.monotonic() - started
        self.assertIn("timed out", str(ctx.exception))
        self.assertLess(elapsed, 3.0)

    def test_oversized_output_fails_closed(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\n"
            "head -c 1500000 /dev/zero | tr '\\0' 'a'\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertIn("oversized", str(ctx.exception))

    def test_unknown_verdict_fields_are_ignored(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\n"
            "printf '{\"success\":true,\"future_field\":1}'\n",
        )
        verdict = Command(path=script).verify(
            VerifyRequest(run_id="r", task=None, target=None)
        )
        self.assertTrue(verdict.success)

    def test_string_success_fails_closed(self):
        """``"false"`` is a non-empty string and therefore truthy.

        A verifier is an external process; a shell script that emits
        ``{"success":"false"}`` must be rejected, never recorded as a success.
        """
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"success\":\"false\",\"level\":2}'\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertIn("success must be a JSON boolean", str(ctx.exception))

    def test_string_level_fails_closed(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"success\":true,\"level\":\"3\"}'\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertIn("level must be an integer", str(ctx.exception))

    def test_string_complete_fails_closed(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\n"
            "printf '%s' '{\"success\":true,\"level\":2,\"complete\":\"false\"}'\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertIn("complete must be a JSON boolean", str(ctx.exception))

    def test_missing_success_fails_closed(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"level\":3}'\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertIn("success is required", str(ctx.exception))

    def test_partial_verdict_is_decoded_but_not_completion(self):
        script = _write_executable(
            self.dir / "verify.sh",
            "#!/bin/sh\ncat >/dev/null\n"
            "printf '%s' '{\"success\":true,\"level\":3,\"complete\":false,\"progress\":\"1/3\"}'\n",
        )
        verdict = Command(path=script).verify(
            VerifyRequest(run_id="r", task=None, target=None)
        )
        self.assertTrue(verdict.success)
        self.assertIs(verdict.complete, False)
        self.assertEqual(verdict.progress, "1/3")

    def test_env_secret_is_redacted_from_stderr(self):
        secret = "verifier-canary-secret"
        script = _write_executable(
            self.dir / "leak.sh",
            "#!/bin/sh\ncat >/dev/null\nprintf '%s\n' \"$CANARY\" >&2\nexit 1\n",
        )
        with self.assertRaises(HarnessError) as ctx:
            Command(path=script, env=[f"CANARY={secret}"]).verify(
                VerifyRequest(run_id="r", task=None, target=None)
            )
        self.assertNotIn(secret, str(ctx.exception))
        self.assertIn("[REDACTED]", str(ctx.exception))

    def test_binding_digest_is_stable_and_env_value_insensitive(self):
        base = Command(
            path="/bin/check",
            args=["--flag"],
            dir="/tmp",
            env=["TOKEN=old", "OTHER=1"],
            timeout=5.0,
        )
        self.assertTrue(base.binding_digest())

        rotated = Command(
            path="/bin/check",
            args=["--flag"],
            dir="/tmp",
            env=["OTHER=1", "TOKEN=new"],
            timeout=5.0,
        )
        self.assertEqual(base.binding_digest(), rotated.binding_digest())

        changed_args = Command(
            path="/bin/check",
            args=["--other"],
            dir="/tmp",
            env=["TOKEN=old", "OTHER=1"],
            timeout=5.0,
        )
        self.assertNotEqual(base.binding_digest(), changed_args.binding_digest())

        changed_keys = Command(
            path="/bin/check",
            args=["--flag"],
            dir="/tmp",
            env=["TOKEN=old", "ADDED=1"],
            timeout=5.0,
        )
        self.assertNotEqual(base.binding_digest(), changed_keys.binding_digest())

    def test_empty_path_is_rejected(self):
        with self.assertRaises(HarnessError):
            Command().verify(VerifyRequest(run_id="r", task=None, target=None))

    def test_constants_are_bounded(self):
        self.assertEqual(verify.DEFAULT_TIMEOUT_SECONDS, 60.0)
        self.assertGreater(verify.MAX_VERDICT_BYTES, 0)
        self.assertLess(verify.MAX_STDERR_BYTES, verify.MAX_VERDICT_BYTES)


if __name__ == "__main__":
    unittest.main()
