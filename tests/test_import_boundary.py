"""Enforce the layered, modular-monolith dependency rules.

The package is one deployable unit with one-directional imports:

    core           pure domain; imports nothing else in the package
    domain         records/journal/events/redaction/result/env/intentest
    v6             isolated domain; shares only core with the other layers
    engine         runtime-neutral turn protocol and ports
    kernel         single-writer Run lifecycle
    store          SQLite infrastructure behind the journal contract
    adapters       Docker/Pi/command-verifier I/O
    runtime        clock, IDs, secrets, confined workspace
    composition    config/cli/report/explain/backup/drill/pathview/review/__main__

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
}
COMPOSITION_ROOTS = {
    "__main__", "backup", "cli", "config", "drill", "explain", "pathview", "report", "review",
}

ALLOWED = {
    "core": {"core"},
    "v6": {"core", "v6"},
    "domain": {"core", "domain"},
    "engine": {"core", "engine"},
    "kernel": {"core", "domain", "engine", "kernel"},
    "store": {"core", "domain", "store"},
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
    if root in {"core", "v6"}:
        return root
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
    if not module or root in COMPOSITION_ROOTS:  # package __init__ is the public surface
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
    if node.module == "red_harness":
        return {alias.name if alias.name in known else "" for alias in node.names}
    if node.module and node.module.startswith("red_harness."):
        return {node.module[len("red_harness.") :]}
    return set()


def build_graph():
    modules = list(_iter_modules(PACKAGE_ROOT))
    known = {module for module, _, _ in modules}
    graph: dict[str, set[str]] = {}
    locations = {}
    for module, path, is_package in modules:
        edges: set[str] = set()
        tree = ast.parse(path.read_text(), filename=str(path))
        for node in ast.walk(tree):
            if isinstance(node, ast.ImportFrom):
                targets = _resolve(module, is_package, node, known)
            elif isinstance(node, ast.Import):
                targets = {
                    alias.name[len("red_harness.") :]
                    for alias in node.names
                    if alias.name == "red_harness" or alias.name.startswith("red_harness.")
                }
            else:
                continue
            for target in (targets & known) - {module}:
                edges.add(target)
                locations.setdefault(
                    (module, target), f"{path.relative_to(PACKAGE_ROOT.parent)}:{node.lineno}"
                )
        graph[module] = edges
    return graph, known, locations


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
        cls.graph, cls.known, cls.locations = build_graph()

    def test_v6_is_isolated_except_for_shared_core(self):
        self.assertEqual(ALLOWED[category("v6.event")], {"v6", "core"})
        for layer, targets in ALLOWED.items():
            if layer != "v6":
                self.assertNotIn("v6", targets, layer)

        # This form names the subpackage in the alias, not in node.module.
        node = ast.parse("from red_harness import v6 as future").body[0]
        self.assertEqual(_resolve("records", False, node, self.known), {"v6"})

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
                        f"{self.locations[source, target]}: "
                        f"{source or 'red_harness'} ({source_layer}) -> {target} ({target_layer})"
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
