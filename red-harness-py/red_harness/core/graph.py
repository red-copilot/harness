"""Exploration graph node/edge kinds and transition validation."""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from .errors import HarnessError
from .util import _blank, canonical_json

__all__ = [
    "NodeKind",
    "NodeState",
    "EdgeRel",
    "validate_node_kind",
    "validate_edge_rel",
    "validate_node_transition",
    "Node",
    "Edge",
]


# --- graph --------------------------------------------------------------------
class NodeKind:
    GOAL = "goal"
    INTENT = "intent"
    FACT = "fact"
    FINDING = "finding"
    HINT = "hint"

class NodeState:
    OPEN = "open"
    RUNNING = "running"
    DONE = "done"
    MET = "met"
    ABANDONED = "abandoned"
    CANDIDATE = "candidate"
    CONFIRMED = "confirmed"
    DISMISSED = "dismissed"
    ACTIVE = "active"
    CONSUMED = "consumed"

class EdgeRel:
    SPAWNS = "spawns"
    DERIVED_FROM = "derived_from"
    YIELDS = "yields"
    PROVES = "proves"

_NODE_STATES = {
    NodeKind.GOAL: (NodeState.OPEN, NodeState.MET, NodeState.ABANDONED),
    NodeKind.INTENT: (NodeState.OPEN, NodeState.RUNNING, NodeState.DONE, NodeState.ABANDONED),
    NodeKind.FACT: (NodeState.CANDIDATE, NodeState.CONFIRMED, NodeState.DISMISSED),
    NodeKind.FINDING: (NodeState.CANDIDATE, NodeState.CONFIRMED, NodeState.DISMISSED),
    NodeKind.HINT: (NodeState.ACTIVE, NodeState.CONSUMED),
}

def validate_node_kind(kind: str) -> None:
    if kind not in _NODE_STATES:
        raise HarnessError(f"unknown node kind {kind!r}")

def validate_edge_rel(rel: str) -> None:
    if rel not in (EdgeRel.SPAWNS, EdgeRel.DERIVED_FROM, EdgeRel.YIELDS, EdgeRel.PROVES):
        raise HarnessError(f"unknown edge relation {rel!r}")

def validate_node_transition(kind: str, from_state: str, to_state: str) -> None:
    """Empty ``from_state`` means the node is being created."""
    validate_node_kind(kind)
    allowed = _NODE_STATES[kind]
    if to_state not in allowed:
        raise HarnessError(f"node kind {kind!r} cannot be {to_state!r}")
    if not from_state:
        return
    if from_state not in allowed:
        raise HarnessError(f"node kind {kind!r} cannot be {from_state!r}")
    terminal = {
        NodeKind.GOAL: {NodeState.MET, NodeState.ABANDONED},
        NodeKind.INTENT: {NodeState.DONE, NodeState.ABANDONED},
        # A verified fact is immutable: it is the only state Intent triggers may
        # cite. Re-opening one would let a later turn rewrite the belief the
        # planner already reasoned from. Candidate facts remain dismissible.
        NodeKind.FACT: {NodeState.CONFIRMED, NodeState.DISMISSED},
        NodeKind.FINDING: {NodeState.CONFIRMED, NodeState.DISMISSED},
        NodeKind.HINT: {NodeState.CONSUMED},
    }
    if from_state in terminal[kind]:
        label = "goal" if kind == NodeKind.GOAL else "intent" if kind == NodeKind.INTENT else "hint" if kind == NodeKind.HINT else "node"
        if kind in (NodeKind.FACT, NodeKind.FINDING) and from_state == NodeState.CONFIRMED:
            verb = "is verified and immutable"
        else:
            verb = {
                NodeKind.GOAL: "is terminal",
                NodeKind.INTENT: "is terminal",
                NodeKind.HINT: "is consumed",
            }.get(kind, "is dismissed")
        raise HarnessError(f"{label} {from_state!r} {verb} and cannot become {to_state!r}")

@dataclass
class Node:
    id: str
    run_id: str
    kind: str
    state: str
    created_at: datetime
    updated_at: Optional[datetime] = None
    priority: int = 0
    payload: Any = None
    source_intent_id: str = ""
    reason: str = ""

    def validate(self) -> None:
        if _blank(self.id):
            raise HarnessError("node id is required")
        if _blank(self.run_id):
            raise HarnessError("node run_id is required")
        validate_node_kind(self.kind)
        if self.state not in _NODE_STATES[self.kind]:
            raise HarnessError(f"node {self.id!r} kind {self.kind!r} cannot be {self.state!r}")
        if self.payload not in (None, "", b""):
            raw = self.payload if isinstance(self.payload, (bytes, str)) else canonical_json(self.payload)
            if isinstance(raw, str):
                raw = raw.encode()
            try:
                json.loads(raw)
            except (json.JSONDecodeError, UnicodeError) as err:
                raise HarnessError(f"node {self.id!r} payload is not valid JSON") from err
        if self.created_at is None:
            raise HarnessError(f"node {self.id!r} has no created_at")

@dataclass
class Edge:
    run_id: str
    from_id: str = field(metadata={"json": "from"})
    rel: str
    to_id: str = field(metadata={"json": "to"})
    created_at: datetime

    def validate(self) -> None:
        if _blank(self.run_id):
            raise HarnessError("edge run_id is required")
        if _blank(self.from_id) or _blank(self.to_id):
            raise HarnessError("edge endpoints are required")
        if self.from_id == self.to_id:
            raise HarnessError(f"edge {self.from_id!r} cannot point at itself")
        validate_edge_rel(self.rel)
        if self.created_at is None:
            raise HarnessError("edge has no created_at")
