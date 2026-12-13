"""Fact-intent DAG invariants.

Intentest keeps long-horizon state in a directed acyclic graph with two node
kinds and two edge directions:

``fact -> intent`` (front edge)
    Trigger. An Intent may only be proposed from facts that were already
    verified. This is the structural defence against control-flow hijacking:
    text read from the target can suggest an action, but it cannot authorise
    one until an attempt archived it as a verified fact.

``intent -> fact`` (back edge)
    Yield. A successful Intent writes a new fact; that fact can then trigger
    further Intents.

Paths alternate fact/intent, and no cycle exists. The graph is a projection of
the journal, so the kernel remains the only writer.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Iterable, Optional

from ..core import Edge, EdgeRel, Node, NodeKind, NodeState

# The origin claim is the bootstrap fact: it carries the operator's objective,
# is confirmed at Run creation and is the only trigger available before the
# first attempt has observed anything.
BOOTSTRAP_FACT = "origin"

_VERIFIED_KINDS = (NodeKind.FACT, NodeKind.FINDING)
_CYCLE_RELS = (EdgeRel.DERIVED_FROM, EdgeRel.YIELDS)


def verified_fact_ids(nodes: Iterable[Node]) -> set[str]:
    """Facts an Intent may cite as a trigger."""
    return {
        node.id
        for node in nodes
        if node.kind in _VERIFIED_KINDS and node.state == NodeState.CONFIRMED
    }


@dataclass
class FactIntentDAG:
    """A read-only view over the board's fact-intent graph."""

    nodes: Iterable[Node]
    edges: Iterable[Edge]

    def __post_init__(self) -> None:
        self.by_id: dict[str, Node] = {node.id: node for node in self.nodes}
        self.edge_list: list[Edge] = list(self.edges)

    # -- membership --------------------------------------------------------

    def verified_fact_ids(self) -> set[str]:
        """Facts an Intent may cite as a trigger."""
        return verified_fact_ids(self.by_id.values())

    def triggers(self) -> dict[str, set[str]]:
        """Intent id -> verified fact ids on its incoming front edges."""
        out: dict[str, set[str]] = {}
        for edge in self.edge_list:
            if edge.rel != EdgeRel.DERIVED_FROM:
                continue
            target = self.by_id.get(edge.to_id)
            if target is None or target.kind != NodeKind.INTENT:
                continue
            if edge.from_id in self.verified_fact_ids():
                out.setdefault(edge.to_id, set()).add(edge.from_id)
        return out

    def open_intents(self) -> list[str]:
        return [
            node.id
            for node in self.by_id.values()
            if node.kind == NodeKind.INTENT and node.state == NodeState.OPEN
        ]

    # -- admission ---------------------------------------------------------

    def trigger_error(self, source_ids: Iterable[str]) -> str:
        """Return why ``source_ids`` cannot trigger an Intent, or ``""``."""
        sources = list(source_ids)
        if not sources:
            return "intent requires at least one verified fact trigger"
        verified = self.verified_fact_ids()
        for source in sources:
            node = self.by_id.get(source)
            if node is None:
                return f"intent source {source!r} has no graph node"
            if node.kind not in _VERIFIED_KINDS:
                return (
                    f"intent source {source!r} is a {node.kind} node; only a "
                    "confirmed fact or finding can trigger an Intent"
                )
            if node.state != NodeState.CONFIRMED:
                return (
                    f"intent source {source!r} is {node.state}, not confirmed; "
                    "an Intent may not be triggered by unverified state"
                )
            if source not in verified:
                return f"intent source {source!r} is not a verified fact"
        return ""

    # -- structure ---------------------------------------------------------

    def structural_error(self) -> str:
        """Check alternation and acyclicity of the front/back edges."""
        for edge in self.edge_list:
            if edge.rel not in _CYCLE_RELS:
                continue
            source = self.by_id.get(edge.from_id)
            target = self.by_id.get(edge.to_id)
            if source is None or target is None:
                return f"edge {edge.from_id!r} -> {edge.to_id!r} references a missing node"
            if edge.rel == EdgeRel.DERIVED_FROM:
                if target.kind != NodeKind.INTENT:
                    return f"derived_from edge {edge.from_id!r} -> {edge.to_id!r} does not point at an Intent"
                if source.kind not in _VERIFIED_KINDS:
                    return f"derived_from edge {edge.from_id!r} -> {edge.to_id!r} is not triggered by a fact"
            else:  # yields
                if source.kind != NodeKind.INTENT:
                    return f"yields edge {edge.from_id!r} -> {edge.to_id!r} does not start at an Intent"
                if target.kind not in _VERIFIED_KINDS:
                    return f"yields edge {edge.from_id!r} -> {edge.to_id!r} does not produce a fact"
        cycle = self._cycle()
        if cycle:
            return "fact-intent graph contains a cycle: " + " -> ".join(cycle)
        return ""

    def _cycle(self) -> Optional[list[str]]:
        adjacency: dict[str, list[str]] = {}
        for edge in self.edge_list:
            if edge.rel in _CYCLE_RELS:
                adjacency.setdefault(edge.from_id, []).append(edge.to_id)
        state: dict[str, int] = {}
        stack: list[str] = []

        def visit(node_id: str) -> Optional[list[str]]:
            state[node_id] = 1
            stack.append(node_id)
            for nxt in adjacency.get(node_id, ()):
                mark = state.get(nxt, 0)
                if mark == 1:
                    start = stack.index(nxt)
                    return stack[start:] + [nxt]
                if mark == 0:
                    found = visit(nxt)
                    if found:
                        return found
            stack.pop()
            state[node_id] = 2
            return None

        for node_id in adjacency:
            if state.get(node_id, 0) == 0:
                found = visit(node_id)
                if found:
                    return found
        return None

    def completed_candidates(self) -> list[str]:
        """Unfinished Intents that the proven-goal migration may complete."""
        return [
            node.id
            for node in self.by_id.values()
            if node.kind == NodeKind.INTENT and node.state == NodeState.OPEN
        ]

    def state_of(self, intent_id: str) -> str:
        node = self.by_id.get(intent_id)
        return node.state if node is not None else ""
