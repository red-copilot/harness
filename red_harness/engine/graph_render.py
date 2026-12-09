"""Compact, deterministic exploration-graph rendering for prompts.

Port of ``engine/graph_render.go``.
"""

from __future__ import annotations

import json
from typing import Any, Iterable

from ..core import Edge, Node, NodeKind
from .util import truncate_utf8

DEFAULT_GRAPH_NODES = 80
DEFAULT_GRAPH_EDGES = 200
MAX_GRAPH_LINE_RUNES = 320

_KIND_RANK = {
    NodeKind.GOAL: 0,
    NodeKind.HINT: 1,
    NodeKind.INTENT: 2,
    NodeKind.FINDING: 3,
    NodeKind.FACT: 4,
}


def render_graph_context(nodes: Iterable[Node], edges: Iterable[Edge]) -> str:
    nodes = list(nodes)
    edges = list(edges)
    if not nodes and not edges:
        return ""
    shown, truncated = select_graph_nodes(nodes)
    ids = {node.id for node in shown}
    incident = _index_incident_edges(edges)

    out: list[str] = [
        "Exploration graph (your reasoning trail so far). Node lines are `id kind state [edges]`:\n"
    ]
    for node in shown:
        line = f"- {node.id} {node.kind} {node.state}"
        if node.source_intent_id:
            line += f" from_intent={node.source_intent_id}"
        if node.reason:
            line += f" reason={truncate_utf8(node.reason, 160)}"
        label = node_label(node)
        if label:
            line += f" | {truncate_utf8(label, MAX_GRAPH_LINE_RUNES)}"
        relations = node_relations(node.id, incident, ids)
        if relations:
            line += f" [{relations}]"
        out.append(line + "\n")

    # Edges whose endpoints were both shown are summarised on the node lines.
    # Only print orphaned relations so the model never sees an unresolvable edge.
    orphans = [
        edge
        for edge in edges
        if edge.from_id not in ids or edge.to_id not in ids
    ]
    if orphans:
        out.append("Edges to nodes not listed above (target omitted from this view):\n")
        for edge in orphans[:DEFAULT_GRAPH_EDGES]:
            out.append(f"- {edge.from_id} --{edge.rel}--> {edge.to_id}\n")
    if truncated > 0:
        out.append(
            f"({truncated} more node(s) are recorded in the run journal but omitted here for context size.)\n"
        )
    return "".join(out)


def prioritized_graph_nodes(nodes: Iterable[Node]) -> list[Node]:
    """Goals first, then hints, intents, findings and facts; newest first within
    a kind, with id as a deterministic tie-break."""
    import datetime as _dt

    def key(node: Node) -> tuple[int, float, str]:
        created = node.created_at
        if isinstance(created, _dt.datetime):
            if created.tzinfo is None:
                stamp = -created.replace(tzinfo=_dt.timezone.utc).timestamp()
            else:
                stamp = -created.timestamp()
        else:
            stamp = 0.0
        return (_KIND_RANK.get(node.kind, 5), stamp, node.id)

    return sorted(nodes, key=key)


def select_graph_nodes(nodes: Iterable[Node]) -> tuple[list[Node], int]:
    nodes = list(nodes)
    prioritized = prioritized_graph_nodes(nodes)
    if len(prioritized) <= DEFAULT_GRAPH_NODES:
        return prioritized, 0
    return prioritized[:DEFAULT_GRAPH_NODES], len(nodes) - DEFAULT_GRAPH_NODES


def graph_context_counts(nodes: Iterable[Node]) -> tuple[int, int, int]:
    nodes = list(nodes)
    shown, dropped = select_graph_nodes(nodes)
    return len(nodes), len(shown), dropped


def node_label(node: Node) -> str:
    payload = node.payload
    if payload in (None, "", b""):
        return ""
    try:
        if isinstance(payload, (bytes, bytearray)):
            data: Any = json.loads(payload)
        elif isinstance(payload, str):
            data = json.loads(payload)
        else:
            data = payload
    except (json.JSONDecodeError, UnicodeDecodeError, TypeError):
        return ""
    if isinstance(data, dict):
        description = data.get("description", "")
        if isinstance(description, str):
            return description.strip()
    return ""


def _index_incident_edges(edges: Iterable[Edge]) -> dict[str, list[tuple[str, str, bool]]]:
    index: dict[str, list[tuple[str, str, bool]]] = {}
    for edge in edges:
        index.setdefault(edge.from_id, []).append((edge.rel, edge.to_id, True))
        index.setdefault(edge.to_id, []).append((edge.rel, edge.from_id, False))
    return index


def node_relations(
    node_id: str, incident: dict[str, list[tuple[str, str, bool]]], visible: set[str]
) -> str:
    parts: list[str] = []
    for rel, other, outgoing in incident.get(node_id, []):
        if other not in visible:
            continue
        parts.append(f"-{rel}->{other}" if outgoing else f"<-{rel}-{other}")
    return " ".join(parts)
