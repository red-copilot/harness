"""Repository layout conventions: module and test filenames stay snake_case."""

from __future__ import annotations

import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
MODULE_NAME = re.compile(r"^[a-z][a-z0-9_]*\.py$")
TEST_NAME = re.compile(r"^test_[a-z0-9_]+\.py$")
SPECIAL_MODULES = {"__init__.py", "__main__.py"}


class RepoLayoutTests(unittest.TestCase):
    def test_package_modules_are_snake_case(self):
        violations = [
            str(path.relative_to(ROOT))
            for path in sorted((ROOT / "red_harness").rglob("*.py"))
            if "__pycache__" not in path.parts
            and path.name not in SPECIAL_MODULES
            and not MODULE_NAME.match(path.name)
        ]
        self.assertEqual(violations, [])

    def test_test_modules_are_named_test_snake_case(self):
        violations = [
            str(path.relative_to(ROOT))
            for path in sorted((ROOT / "tests").rglob("*.py"))
            if "__pycache__" not in path.parts and not TEST_NAME.match(path.name)
        ]
        self.assertEqual(violations, [])


if __name__ == "__main__":
    unittest.main()
