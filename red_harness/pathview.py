"""Exploration-path projection: how a Run got from its objective to a verdict.

The journal already records the whole exploration graph, but ``runs board``
dumps raw nodes and edges — readable to a program, not to the operator who has
to answer "why did this Run succeed (or not)". This module walks that graph in
the direction the proof actually flows and renders the result.

Direction matters. Every edge points toward the goal:

    fact   -spawns--------> goal
    fact   -derived_from--> intent     (the intent was triggered by the fact)
    intent -yields--------> finding    (the attempt archived that finding)
    finding -proves-------> goal       (the proof that closed the goal)

So a proof chain is read backwards from a ``proves`` edge. Nodes and edges on
that chain are the *proof path*; everything else the Run did is a side branch,
which is where the abandoned directions and the negative findings live.

This is a projection of already-redacted board values. It writes nothing and
owns no state: the store remains the only reader of the journal.
"""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from typing import Any, Iterable, Optional

from .core import EdgeRel, NodeKind, Outcome, dataclass_dict
from .engine.graph_render import node_label
from .explain import one_line

__all__ = [
    "PathNode",
    "PathView",
    "build_path",
    "render_json",
    "render_mermaid",
    "render_tree",
]


@dataclass
class PathNode:
    """One graph node with the relation that led to it from its consumer."""

    id: str
    kind: str
    state: str
    label: str = ""
    reason: str = ""
    rel: str = ""
    children: list["PathNode"] = field(default_factory=list)

    def to_dict(self) -> dict:
        return dataclass_dict(self)


@dataclass
class PathView:
    run_id: str
    #: The kernel's own answer (``Board.goals_met``), never a second opinion:
    #: a structural walk cannot validate the evidence behind a ``proves`` edge.
    graph_solved: bool = False
    goals: list[PathNode] = field(default_factory=list)
    side_branches: list[PathNode] = field(default_factory=list)
    counts: dict[str, dict[str, int]] = field(default_factory=dict)
    verdict: Optional[dict] = None
    outcome: str = ""

    @property
    def verified(self) -> bool:
        """A verifier verdict is the kernel's other success authority."""
        return bool(self.verdict is not None and self.verdict.get("success"))

    @property
    def solved(self) -> bool:
        """Success per the kernel: a complete graph proof or a verifier verdict."""
        return self.graph_solved or self.verified

    def to_dict(self) -> dict:
        out: dict[str, Any] = {
            "run_id": self.run_id,
            "solved": self.solved,
            "goals": [goal.to_dict() for goal in self.goals],
        }
        if self.outcome:
            out["outcome"] = self.outcome
        if self.side_branches:
            out["side_branches"] = [node.to_dict() for node in self.side_branches]
        if self.counts:
            out["counts"] = self.counts
        if self.verdict is not None:
            out["verdict"] = self.verdict
        return out


def _short(node_id: str) -> str:
    """Drop the run-id prefix the kernel puts on entity ids."""
    return node_id.rsplit(":", 1)[-1]


def _order(nodes: Iterable[Any]) -> list[Any]:
    """Stable order: creation time, then id, so two views of one Run match."""
    def key(node):
        created = getattr(node, "created_at", None)
        stamp = created.timestamp() if created is not None else 0.0
        return (stamp, node.id)

    return sorted(nodes, key=key)


def _counts(nodes: Iterable[Any]) -> dict[str, dict[str, int]]:
    out: dict[str, dict[str, int]] = {}
    for node in nodes:
        out.setdefault(node.kind, {})
        out[node.kind][node.state] = out[node.kind].get(node.state, 0) + 1
    return {kind: dict(sorted(states.items())) for kind, states in sorted(out.items())}


def _verdict_view(verdict: Any) -> Optional[dict]:
    if verdict is None:
        return None
    out = {
        "success": bool(getattr(verdict, "success", False)),
        "authority": getattr(verdict, "authority", "") or "",
    }
    if getattr(verdict, "score", 0):
        out["score"] = verdict.score
    if getattr(verdict, "message", ""):
        out["message"] = verdict.message
    return out


#: Which edge relation introduces each node kind's producers, reading the
#: proof backwards from the goal. ``spawns`` is structural, not work.
_CHILD_RELS = {
    NodeKind.GOAL: (EdgeRel.PROVES,),
    NodeKind.FACT: (EdgeRel.YIELDS,),
    NodeKind.FINDING: (EdgeRel.YIELDS,),
    NodeKind.INTENT: (EdgeRel.DERIVED_FROM,),
}


def _path_node(node: Any, rel: str = "") -> PathNode:
    return PathNode(
        id=node.id,
        kind=node.kind,
        state=node.state,
        label=node_label(node),
        reason=node.reason or "",
        rel=rel,
    )


def build_path(board: Any, verdict: Any = None, outcome: str = "") -> PathView:
    """Walk the board's graph from its goals back to the origin facts."""
    nodes = {node.id: node for node in board.nodes}
    incoming: dict[str, list[tuple[str, str]]] = {}
    for edge in board.edges:
        incoming.setdefault(edge.to_id, []).append((edge.rel, edge.from_id))

    def make(node_id: str, rel: str, seen: frozenset[str]) -> Optional[PathNode]:
        node = nodes.get(node_id)
        if node is None:
            return None
        item = _path_node(node, rel)
        # The path, not just the node, is the cycle guard: `seen` accumulates
        # every ancestor so a cycle at any depth terminates.
        path = seen | {node.id}
        rels = _CHILD_RELS.get(node.kind, ())
        pairs = sorted(
            (pair for pair in incoming.get(node.id, []) if pair[0] in rels),
            key=lambda pair: _short(pair[1]),
        )
        for edge_rel, producer in pairs:
            if producer in path:  # defensive: a corrupt journal can hold a cycle
                continue
            child = make(producer, edge_rel, path)
            if child is not None:
                item.children.append(child)
        return item

    ordered = _order(board.nodes)
    goal_nodes: list[PathNode] = []
    for goal in (node for node in ordered if node.kind == NodeKind.GOAL):
        item = make(goal.id, "", frozenset())
        if item is not None:
            goal_nodes.append(item)

    on_path = _ids_on_path(goal_nodes)
    side_branches = [
        _path_node(node)
        for node in ordered
        if node.id not in on_path and node.kind != NodeKind.GOAL
    ]

    return PathView(
        run_id=board.run_id,
        graph_solved=board.goals_met(),
        goals=goal_nodes,
        side_branches=side_branches,
        counts=_counts(board.nodes),
        verdict=_verdict_view(verdict),
        outcome=outcome,
    )


def _ids_on_path(nodes: Iterable[PathNode]) -> set[str]:
    out: set[str] = set()
    stack = list(nodes)
    while stack:
        node = stack.pop()
        out.add(node.id)
        stack.extend(node.children)
    return out


# --- renderers ----------------------------------------------------------------


def _status(view: PathView) -> str:
    """Say both things when they disagree.

    A proven graph with a non-success outcome is a real state: the Run found
    its flag but finalization failed after the fact. Printing only "solved"
    hides the failure, and only "failed" hides the evidence.
    """
    proof = "solved" if view.solved else "unproven"
    if view.outcome and view.outcome != Outcome.SUCCEEDED:
        return f"{proof} (run outcome: {view.outcome})"
    return proof


def render_tree(view: PathView, width: int = 96) -> str:
    """Indented text tree, one proof chain per goal."""
    out: list[str] = [f"{view.run_id}  {_status(view)}"]
    if view.verdict is not None:
        authority = view.verdict.get("authority") or "?"
        message = view.verdict.get("message") or ""
        out.append(f"verdict: success={view.verdict['success']} authority={authority}"
                   + (f" — {message}" if message else ""))
    out.append("")

    if not view.goals:
        out.append("(no goal node recorded)")
    for goal in view.goals:
        out.append(f"{goal.kind} {_short(goal.id)} [{goal.state}]")
        if goal.label:
            out.append(f"  {one_line(goal.label, width)}")
        if goal.reason:
            out.append(f"  reason: {one_line(goal.reason, width)}")
        _render_children(out, goal.children, "", width)

    if view.side_branches:
        out.append("")
        out.append("Side branches (recorded, not on the proof path):")
        for node in view.side_branches:
            line = f"- {node.kind} {_short(node.id)} [{node.state}]"
            if node.label:
                line += f"  {one_line(node.label, width)}"
            out.append(line)
            if node.reason:
                out.append(f"    reason: {one_line(node.reason, width)}")

    if view.counts:
        out.append("")
        out.append("Counts: " + "  ".join(
            f"{kind}={sum(states.values())} " + str(states)
            for kind, states in view.counts.items()
        ))
    return "\n".join(out) + "\n"


def _render_children(out: list[str], children: list[PathNode], prefix: str, width: int) -> None:
    for index, child in enumerate(children):
        last = index == len(children) - 1
        branch = "└─" if last else "├─"
        out.append(
            f"{prefix}{branch} {child.rel} ← {child.kind} {_short(child.id)} [{child.state}]"
        )
        inner = prefix + ("   " if last else "│  ")
        if child.label:
            out.append(f"{inner}{one_line(child.label, width)}")
        _render_children(out, child.children, inner, width)


def render_mermaid(view: PathView) -> str:
    """Mermaid flowchart of the same chain, for pasting into a markdown view."""
    lines = ["graph RL"]
    shapes = {
        NodeKind.GOAL: ("([", "])"),
        NodeKind.INTENT: ("[", "]"),
        NodeKind.FINDING: ("((", "))"),
        NodeKind.FACT: ("{{", "}}"),
        NodeKind.HINT: (">", "]"),
    }
    seen: set[str] = set()

    def label(kind: str, short_id: str, state: str, text: str) -> str:
        # Mermaid renders a real newline inside a quoted label; a literal
        # backslash-n stays on one line, so build the string with "\n".
        parts = [kind, short_id, state]
        if text:
            parts.append(_escape_mermaid(one_line(text, 60)))
        return "<br/>".join(parts)

    def emit(node: PathNode) -> None:
        key = "n" + _safe(node.id)
        if key not in seen:
            seen.add(key)
            left, right = shapes.get(node.kind, ("[", "]"))
            text = label(node.kind, _short(node.id), node.state, node.label)
            lines.append(f'    {key}{left}"{text}"{right}')
        for child in node.children:
            child_key = "n" + _safe(child.id)
            emit(child)
            lines.append(f'    {child_key} -->|{child.rel}| {key}')

    for goal in view.goals:
        emit(goal)
    if view.side_branches:
        lines.append("    subgraph side-branches")
        for node in view.side_branches:
            key = "s" + _safe(node.id)
            left, right = shapes.get(node.kind, ("[", "]"))
            text = label(node.kind, _short(node.id), node.state, "")
            lines.append(f'        {key}{left}"{text}"{right}')
        lines.append("    end")
    return "\n".join(lines) + "\n"


def _safe(node_id: str) -> str:
    """A mermaid-safe node key derived from the full id.

    Entity ids are opaque (the writer never parses them), so keying on the
    last ``:``-segment would collapse two ids that share a suffix. The short
    form stays in the label, where it is only display text.
    """
    return "".join(ch if ch.isalnum() else "_" for ch in node_id)


def _escape_mermaid(text: str) -> str:
    return text.replace('"', "'").replace("\n", " ")


def render_json(view: PathView) -> str:
    return json.dumps(view.to_dict(), indent=2, sort_keys=True, ensure_ascii=False) + "\n"
