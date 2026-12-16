"""Directed graph matching for advisory Intentest retrieval."""

from __future__ import annotations

from collections import Counter
from dataclasses import dataclass
from typing import Iterable


@dataclass(frozen=True, order=True)
class GraphEdge:
    """One directed, relation-labelled edge in a graph pattern or observation."""

    source: str
    relation: str
    target: str


def _nodes(edges: tuple[GraphEdge, ...]) -> set[str]:
    return {node for edge in edges for node in (edge.source, edge.target)}


def _incident_counts(edges: tuple[GraphEdge, ...], node: str) -> Counter[tuple[str, str]]:
    counts: Counter[tuple[str, str]] = Counter()
    for edge in edges:
        if edge.source == node:
            counts[("out", edge.relation)] += 1
        if edge.target == node:
            counts[("in", edge.relation)] += 1
    return counts


def subgraph_isomorphic(pattern: Iterable[GraphEdge], observed: Iterable[GraphEdge]) -> bool:
    """Return whether the directed labelled pattern embeds in the observed graph."""
    pattern_edges = tuple(sorted(set(pattern)))
    observed_edges = set(observed)
    if not pattern_edges:
        return True
    pattern_nodes = _nodes(pattern_edges)
    observed_nodes = _nodes(tuple(observed_edges))
    if len(pattern_nodes) > len(observed_nodes):
        return False

    domains: dict[str, list[str]] = {}
    for node in pattern_nodes:
        required = _incident_counts(pattern_edges, node)
        domains[node] = [
            target
            for target in sorted(observed_nodes)
            if all(
                _incident_counts(tuple(observed_edges), target)[label] >= count
                for label, count in required.items()
            )
        ]
        if not domains[node]:
            return False

    order = sorted(
        pattern_nodes, key=lambda node: (-len(_incident_counts(pattern_edges, node)), node)
    )
    mapping: dict[str, str] = {}
    used: set[str] = set()

    def visit(index: int) -> bool:
        if index == len(order):
            return True
        node = order[index]
        for target in domains[node]:
            if target in used:
                continue
            mapping[node] = target
            used.add(target)
            compatible = all(
                edge.source not in mapping
                or edge.target not in mapping
                or GraphEdge(mapping[edge.source], edge.relation, mapping[edge.target])
                in observed_edges
                for edge in pattern_edges
            )
            if compatible and visit(index + 1):
                return True
            used.remove(target)
            del mapping[node]
        return False

    return visit(0)


def graph_jaccard(pattern: Iterable[GraphEdge], observed: Iterable[GraphEdge]) -> float:
    """Return best edge-set Jaccard across injective directed-node mappings."""
    pattern_edges = tuple(sorted(set(pattern)))
    observed_edges = tuple(sorted(set(observed)))
    if not pattern_edges or not observed_edges:
        return 0.0

    pattern_nodes = _nodes(pattern_edges)
    observed_nodes = sorted(_nodes(observed_edges))
    if len(pattern_nodes) > len(observed_nodes):
        return 0.0
    order = sorted(
        pattern_nodes, key=lambda node: (-len(_incident_counts(pattern_edges, node)), node)
    )
    mapping: dict[str, str] = {}
    used: set[str] = set()
    best = 0.0

    def visit(index: int) -> None:
        nonlocal best
        if index == len(order):
            expected = {
                GraphEdge(mapping[edge.source], edge.relation, mapping[edge.target])
                for edge in pattern_edges
            }
            induced = {
                edge for edge in observed_edges if edge.source in used and edge.target in used
            }
            union = expected | induced
            if union:
                best = max(best, len(expected & induced) / len(union))
            return

        node = order[index]
        for target in observed_nodes:
            if target in used:
                continue
            mapping[node] = target
            used.add(target)
            visit(index + 1)
            used.remove(target)
            del mapping[node]

    visit(0)
    return best
