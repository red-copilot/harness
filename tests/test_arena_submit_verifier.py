"""The arena submit bridge's candidate scan.

Two real-run failures are nailed down here:

* f2-08's credential was ``FLAG{...}`` (uppercase prefix) and the lowercase
  pattern missed it, so a solved Run finalized as ``failed``;
* f2-01 echoed the objective's ``flag{...}`` placeholder into a report and the
  scanner submitted the placeholder as a candidate flag.
"""

from __future__ import annotations

import importlib.util
import os
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "examples" / "arena" / "submit-verifier.py"


def _load():
    spec = importlib.util.spec_from_file_location("arena_submit_verifier", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


class SubmitVerifierScanTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = self.tmp.name
        self.mod = _load()

    def _write(self, name: str, text: str) -> None:
        Path(self.root, name).write_text(text, encoding="utf-8")

    def test_matches_uppercase_and_lowercase_prefixes(self) -> None:
        self._write(
            "notes.txt",
            "credential FLAG{n35t3d_8r4nch} and flag{27f5cc04-cd2b-4c77-ba57-75e0295ed735}\n",
        )
        found = self.mod.scan([self.root])
        self.assertIn("FLAG{n35t3d_8r4nch}", found)
        self.assertIn("flag{27f5cc04-cd2b-4c77-ba57-75e0295ed735}", found)

    def test_skips_placeholder_shapes(self) -> None:
        self._write("report.json", '{"objective": "flag 形如 flag{...} 或 FLAG{...}"}')
        self.assertEqual(self.mod.scan([self.root]), [])

    def test_placeholder_filter_accepts_real_looking_values(self) -> None:
        for flag in (
            "flag{27f5cc04-cd2b-4c77-ba57-75e0295ed735}",
            "FLAG{n35t3d_8r4nch_rc4_0bfusc4t10n_ma}",
        ):
            with self.subTest(flag=flag):
                self.assertFalse(self.mod.placeholder(flag))
        for flag in ("flag{...}", "FLAG{...}", "flag{xxx}", "flag{<flag>}", "flag{example}"):
            with self.subTest(flag=flag):
                self.assertTrue(self.mod.placeholder(flag))

    def test_bounded_read_and_skip_large_file(self) -> None:
        self._write("big.txt", "flag{" + "a" * (5 << 20) + "}")
        self.assertEqual(self.mod.scan([self.root]), [])


if __name__ == "__main__":
    unittest.main()
