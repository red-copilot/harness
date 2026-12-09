"""Tests for the .env loader."""

import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from red_harness.env import load_env_file, parse_env_line


class EnvFileTests(unittest.TestCase):
    def test_parses_comments_exports_and_quotes(self):
        self.assertIsNone(parse_env_line(""))
        self.assertIsNone(parse_env_line("  # comment"))
        self.assertEqual(parse_env_line("A=1"), ("A", "1"))
        self.assertEqual(parse_env_line("export B=two"), ("B", "two"))
        self.assertEqual(parse_env_line("C='three word'"), ("C", "three word"))
        self.assertEqual(parse_env_line('D="four\\nword"'), ("D", "four\nword"))
        with self.assertRaises(ValueError):
            parse_env_line("9BAD=1")
        with self.assertRaises(ValueError):
            parse_env_line("NOEQUALS")

    def test_does_not_override_existing_values(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / ".env"
            path.write_text("RED_HARNESS_TEST_A=new\nRED_HARNESS_TEST_B=set\n", encoding="utf-8")
            env = {"RED_HARNESS_TEST_B": "keep"}
            with mock.patch.dict(os.environ, env, clear=False):
                os.environ.pop("RED_HARNESS_TEST_A", None)
                load_env_file(path)
                self.assertEqual(os.environ["RED_HARNESS_TEST_A"], "new")
                self.assertEqual(os.environ["RED_HARNESS_TEST_B"], "keep")
                os.environ.pop("RED_HARNESS_TEST_A", None)

    def test_missing_file_is_a_noop(self):
        load_env_file("/nonexistent/path/.env")


if __name__ == "__main__":
    unittest.main()
