"""The minimal closed loop, driven without a model.

`examples/mcl/prototype/script.py` runs the real kernel, store, scope gate and
verifier against a local fixture, with the two agent sessions scripted. This
test is the oracle for that loop: the journal must show authorization before
execution, one denied out-of-scope proposal, one evidenced fact, and a success
whose authority is the verifier's own replay. A verifier that refuses must
fail the Run even though the evidence is identical.
"""

import tempfile
import unittest
from pathlib import Path

from examples.mcl.prototype import script

_REFUSING_VERIFIER = """#!/bin/sh
cat >/dev/null
printf '%s\\n' '{"success":false,"level":1,"score":0,"message":"replay did not reproduce the finding"}'
"""


class MCLPrototypeTests(unittest.TestCase):
    def test_closed_loop_is_authorized_evidenced_and_verified(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            report = script.run(Path(tmp) / "harness.db")

        self.assertEqual(report["outcome"], "succeeded", report["error"])
        self.assertEqual(report["error"], "")
        self.assertEqual(report["authority"], "verifier")
        self.assertEqual(report["level"], 3)
        self.assertEqual(report["trace"], list(script.EXPECTED))
        self.assertEqual(report["denied"], ["out_of_scope"])
        self.assertEqual(report["facts"], 1)

    def test_refusing_verifier_fails_the_run(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            verifier = root / "refuse.sh"
            verifier.write_text(_REFUSING_VERIFIER, encoding="utf-8")
            verifier.chmod(0o755)
            report = script.run(root / "harness.db", verifier=verifier)

        self.assertEqual(report["outcome"], "failed")
        self.assertNotEqual(report["outcome"], "succeeded")
        self.assertIn("verifier.completed", report["trace"])
        self.assertIn("run.finalized", report["trace"])


if __name__ == "__main__":
    unittest.main()
