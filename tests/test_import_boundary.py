"""Enforce the layered, modular-monolith dependency rules.

The package is one deployable unit with one-directional imports:

    core           pure domain; imports nothing else in the package
    domain         records/journal/events/redaction/result/env/intentest/v6
    engine         runtime-neutral turn protocol and ports
    kernel         single-writer Run lifecycle
    store          SQLite infrastructure behind the journal contract
    adapters       Docker/Pi/verifier I/O
    runtime        clock, IDs, secrets, confined workspace
    composition    config/cli/report/explain/backup/drill/__main__

Anything not listed as an allowed edge is a layering violation, and the module
graph must stay acyclic (function-local imports count as edges so a lazy import
cannot hide a cycle).
"""

from __future__ import annotations

import ast
import unittest
from pathlib import Path

PACKAGE_ROOT = Path(__file__).resolve().parent.parent / "red_harness"

DOMAIN_ROOTS = {
    "agent",
    "blackboard",
    "env",
    "events",
    "intentest",
    "journal",
    "records",
    "redaction",
    "result",
    "v6",
}
COMPOSITION_ROOTS = {"__main__", "backup", "cli", "config", "drill", "explain", "report", "review"}

ALLOWED = {
    "core": {"core"},
    "domain": {"core", "domain"},
    "engine": {"core", "engine"},
    "kernel": {"core", "domain", "engine", "kernel"},
    "store": {"core", "domain"},
    "adapters": {"core", "adapters"},
    "runtime": {"core", "domain", "engine"},
    "composition": {
        "core",
        "domain",
        "engine",
        "kernel",
        "store",
        "adapters",
        "runtime",
        "composition",
    },
}


def category(module: str) -> str:
    root = module.split(".", 1)[0]
    if root == "core":
        return "core"
    if root in DOMAIN_ROOTS:
        return "domain"
    if root == "engine":
        return "engine"
    if root == "kernel":
        return "kernel"
    if root == "store":
        return "store"
    if root == "adapters":
        return "adapters"
    if root == "runtime":
        return "runtime"
    if root in COMPOSITION_ROOTS:
        return "composition"
    raise AssertionError(f"{module!r} has no layer; add it to ALLOWED first")


def _iter_modules(package_root: Path):
    for path in sorted(package_root.rglob("*.py")):
        if "__pycache__" in path.parts:
            continue
        rel = path.relative_to(package_root).with_suffix("")
        parts = list(rel.parts)
        is_package = parts[-1] == "__init__"
        if is_package:
            parts = parts[:-1]
        module = ".".join(parts) if parts else ""
        yield module, path, is_package


def _resolve(module: str, is_package: bool, node: ast.ImportFrom, known: set[str]) -> set[str]:
    if node.level:
        package = module.split(".") if module else []
        if not is_package:
            package = package[:-1]
        base = package[: len(package) - (node.level - 1)]
        if node.module:
            return {".".join(base + [node.module])}
        targets = set()
        for alias in node.names:
            candidate = ".".join(base + [alias.name])
            targets.add(candidate if candidate in known else ".".join(base))
        return targets
    if node.module and (node.module == "red_harness" or node.module.startswith("red_harness.")):
        return {node.module[len("red_harness.") :]}
    return set()


def build_graph():
    modules = list(_iter_modules(PACKAGE_ROOT))
    known = {module for module, _, _ in modules}
    graph: dict[str, set[str]] = {}
    for module, path, is_package in modules:
        edges: set[str] = set()
        tree = ast.parse(path.read_text())
        for node in ast.walk(tree):
            if isinstance(node, ast.ImportFrom):
                for target in _resolve(module, is_package, node, known):
                    if target in known and target != module:
                        edges.add(target)
            elif isinstance(node, ast.Import):
                for alias in node.names:
                    if alias.name == "red_harness" or alias.name.startswith("red_harness."):
                        target = alias.name[len("red_harness.") :]
                        if target in known and target != module:
                            edges.add(target)
        graph[module] = edges
    return graph, known


def find_cycles(graph: dict[str, set[str]]) -> list[list[str]]:
    colour: dict[str, int] = {}
    stack: list[str] = []
    cycles: list[list[str]] = []

    def visit(node: str) -> None:
        colour[node] = 1
        stack.append(node)
        for neighbour in sorted(graph.get(node, ())):
            if colour.get(neighbour, 0) == 0:
                visit(neighbour)
            elif colour.get(neighbour) == 1:
                start = stack.index(neighbour)
                cycles.append(stack[start:] + [neighbour])
        stack.pop()
        colour[node] = 2

    for node in sorted(graph):
        if colour.get(node, 0) == 0:
            visit(node)
    return cycles


class ImportBoundaryTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.graph, cls.known = build_graph()

    def test_every_module_has_a_layer(self):
        for module in self.known:
            if module:
                category(module)

    def test_imports_follow_the_allowed_matrix(self):
        violations = []
        for source, targets in self.graph.items():
            for target in sorted(targets):
                source_layer = category(source)
                target_layer = category(target)
                if target_layer not in ALLOWED[source_layer]:
                    violations.append(
                        f"{source} ({source_layer}) -> {target} ({target_layer})"
                    )
        self.assertEqual(violations, [], "layering violations:\n" + "\n".join(violations))

    def test_module_graph_is_acyclic(self):
        cycles = find_cycles(self.graph)
        self.assertEqual(
            cycles, [], "import cycles:\n" + "\n".join(" -> ".join(c) for c in cycles)
        )

    def test_engine_imports_no_adapters_kernel_or_composition(self):
        forbidden = {"adapters", "kernel", "composition", "store"}
        violations = [
            f"{source} -> {target}"
            for source, targets in self.graph.items()
            if source.startswith("engine")
            for target in targets
            if category(target) in forbidden
        ]
        self.assertEqual(violations, [])

    def test_adapters_import_only_core(self):
        violations = [
            f"{source} -> {target}"
            for source, targets in self.graph.items()
            if source.startswith("adapters")
            for target in targets
            if category(target) not in {"core", "adapters"}
        ]
        self.assertEqual(violations, [])

    def test_core_imports_nothing_outside_core(self):
        violations = [f"{source} -> {target}" for source in self.graph for target in self.graph[source] if category(source) == "core" and category(target) != "core"]
        self.assertEqual(violations, [])

    def test_kernel_does_not_import_store_adapters_or_composition(self):
        violations = [
            f"{source} -> {target}"
            for source, targets in self.graph.items()
            if source.startswith("kernel")
            for target in targets
            if category(target) in {"store", "adapters", "composition", "runtime"}
        ]
        self.assertEqual(violations, [])


if __name__ == "__main__":
    unittest.main()
