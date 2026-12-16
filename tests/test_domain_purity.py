"""Keep ambient inputs and file I/O out of pure domain packages.

Check direct stdlib uses, including import aliases and local imports. This is
an architecture check, not type inference for arbitrary objects or wrappers.
"""

from __future__ import annotations

import ast
import unittest
from pathlib import Path

PACKAGE_ROOT = Path(__file__).resolve().parent.parent / "red_harness"

# Match qualified names so e.g. clock.now(), datetime parsing, os.path.join()
# and secrets.compare_digest() remain available to deterministic code.
FORBIDDEN = {
    "datetime.datetime": {"now", "utcnow", "today"},
    "datetime.date": {"today"},
    "time": {
        "time",
        "time_ns",
        "monotonic",
        "monotonic_ns",
        "perf_counter",
        "perf_counter_ns",
        "process_time",
        "process_time_ns",
        "thread_time",
        "thread_time_ns",
        "sleep",
    },
    "uuid": {"uuid1", "uuid4", "uuid6", "uuid7"},
    "secrets": {"choice", "randbelow", "randbits", "token_bytes", "token_hex", "token_urlsafe"},
    "os": {
        "urandom",
        "getrandom",
        "getenv",
        "getenvb",
        "putenv",
        "unsetenv",
        "getcwd",
        "open",
        "read",
        "write",
        "stat",
        "listdir",
        "scandir",
        "walk",
        "mkdir",
        "makedirs",
        "remove",
        "unlink",
        "rename",
        "replace",
        "rmdir",
    },
    "os.path": {"exists", "isfile", "isdir", "getsize", "getmtime", "expanduser", "expandvars"},
    "builtins": {"open"},
    "io": {"open", "FileIO"},
    "pathlib.Path": {
        "open",
        "read_text",
        "read_bytes",
        "write_text",
        "write_bytes",
        "touch",
        "stat",
        "exists",
        "is_file",
        "is_dir",
        "iterdir",
        "glob",
        "rglob",
        "mkdir",
        "unlink",
        "rmdir",
        "rename",
        "replace",
        "resolve",
        "cwd",
        "home",
        "expanduser",
    },
}
ENVIRON = {"os.environ", "os.environb"}


class _PurityVisitor(ast.NodeVisitor):
    def __init__(self) -> None:
        self.bindings = {"open": "builtins.open"}
        self.violations: list[tuple[int, str]] = []

    def _name(self, node: ast.expr) -> str:
        if isinstance(node, ast.Name):
            return self.bindings.get(node.id, "")
        if isinstance(node, ast.Attribute):
            return f"{self._name(node.value)}.{node.attr}"
        if isinstance(node, ast.Call) and self._name(node.func) == "pathlib.Path":
            return "pathlib.Path"
        return ""

    def visit_Import(self, node: ast.Import) -> None:
        for alias in node.names:
            root = alias.name.split(".")[0]
            self.bindings[alias.asname or root] = alias.name if alias.asname else root

    def visit_ImportFrom(self, node: ast.ImportFrom) -> None:
        for alias in node.names:
            name = f"{node.module}.{alias.name}" if not node.level else ""
            self.bindings[alias.asname or alias.name] = name

    def visit_FunctionDef(
        self, node: ast.FunctionDef | ast.AsyncFunctionDef | ast.ClassDef | ast.Lambda
    ) -> None:
        if not isinstance(node, ast.Lambda):
            self.bindings.pop(node.name, None)
        outer = self.bindings
        self.bindings = outer.copy()
        self.generic_visit(node)
        self.bindings = outer

    visit_AsyncFunctionDef = visit_FunctionDef
    visit_ClassDef = visit_FunctionDef
    visit_Lambda = visit_FunctionDef

    def visit_arg(self, node: ast.arg) -> None:
        self.bindings.pop(node.arg, None)
        self.generic_visit(node)

    def visit_Assign(self, node: ast.Assign) -> None:
        self.generic_visit(node)
        for target in node.targets:
            if isinstance(target, ast.Name):
                self.bindings[target.id] = self._name(node.value)

    def visit_AnnAssign(self, node: ast.AnnAssign) -> None:
        self.generic_visit(node)
        if isinstance(node.target, ast.Name) and node.value is not None:
            self.bindings[node.target.id] = self._name(node.value)

    def visit_Name(self, node: ast.Name | ast.Attribute) -> None:
        name = self._name(node)
        if name in ENVIRON and isinstance(node.ctx, ast.Load):
            self.violations.append((node.lineno, name))
        self.generic_visit(node)

    visit_Attribute = visit_Name

    def visit_Call(self, node: ast.Call) -> None:
        name = self._name(node.func)
        owner, _, method = name.rpartition(".")
        implicit_clock = name in {"time.gmtime", "time.localtime", "time.ctime"} and not node.args
        if implicit_clock or owner == "random" or method in FORBIDDEN.get(owner, ()):
            self.violations.append((node.lineno, name))
        self.generic_visit(node)


def _violations(source: str, filename: str = "<sample>") -> list[str]:
    visitor = _PurityVisitor()
    visitor.visit(ast.parse(source, filename=filename))
    return [f"{filename}:{line}: {name}" for line, name in sorted(visitor.violations)]


class DomainPurityTests(unittest.TestCase):
    def test_domain_packages_have_no_direct_io(self):
        for package in ("core", "v6", "intentest"):
            with self.subTest(package=package):
                paths = sorted((PACKAGE_ROOT / package).rglob("*.py"))
                self.assertTrue(paths, f"no modules found in {package}")
                violations = [
                    message
                    for path in paths
                    for message in _violations(
                        path.read_text(), str(path.relative_to(PACKAGE_ROOT.parent))
                    )
                ]
                self.assertEqual(
                    violations, [], "domain purity violations:\n" + "\n".join(violations)
                )

    def test_direct_effects_report_the_use_site(self):
        samples = [
            ("import datetime as dt", "dt.datetime.now()", "datetime.datetime.now"),
            ("from datetime import date", "date.today()", "datetime.date.today"),
            ("from time import monotonic as tick", "tick()", "time.monotonic"),
            ("import time", "time.gmtime()", "time.gmtime"),
            ("import random as rng", "rng.choice(items)", "random.choice"),
            ("from secrets import token_hex", "token_hex()", "secrets.token_hex"),
            ("import uuid", "uuid.uuid4()", "uuid.uuid4"),
            ("import os", "os.urandom(4)", "os.urandom"),
            ("import os as system", "system.getenv('X')", "os.getenv"),
            ("import os", "os.environ['X'] = 'y'", "os.environ"),
            ("from os import environ as env", "env.get('X')", "os.environ"),
            ("", "open('file')", "builtins.open"),
            ("import io", "io.open('file')", "io.open"),
            ("from pathlib import Path as P", "P('file').read_text()", "pathlib.Path.read_text"),
            (
                "import pathlib",
                "pathlib.Path('file').write_bytes(data)",
                "pathlib.Path.write_bytes",
            ),
        ]
        for imports, use, name in samples:
            with self.subTest(use=use):
                source = f"def local():\n    {imports}\n    {use}\n"
                self.assertEqual(_violations(source, "sample.py"), [f"sample.py:3: {name}"])

    def test_bound_path(self):
        source = "from pathlib import Path\np = Path('file')\np.open()"
        self.assertEqual(_violations(source), ["<sample>:3: pathlib.Path.open"])

    def test_shadowing_stays_in_scope(self):
        source = """\
class Stream:
    def open(self): pass

def local():
    from io import StringIO as open
    open('memory')

open('file')
"""
        self.assertEqual(_violations(source), ["<sample>:8: builtins.open"])

    def test_deterministic_and_injected_operations_are_allowed(self):
        source = """
from datetime import datetime, timezone
from pathlib import Path
import os
import secrets
import time

time.gmtime(0)

def convert(value: datetime, clock, stream, open, time):
    value.astimezone(timezone.utc)
    datetime.fromisoformat('2026-01-01')
    Path(os.path.join('a', 'b')).name
    secrets.compare_digest('a', 'b')
    clock.now()
    time.time()
    stream.open()
    stream.read_text()
    open('injected')
    return 'os.environ and open() are just text'
"""
        self.assertEqual(_violations(source), [])


if __name__ == "__main__":
    unittest.main()
