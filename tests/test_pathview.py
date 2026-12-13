"""Exploration-path projection tests.

The projection answers "how did this Run get here": it walks the graph from
each goal back along the proof edges, so the output must show the proven chain,
keep unrelated work separate, and never silently drop a node.
"""

from __future__ import annotations

import json
import unittest
from datetime import datetime, timedelta, timezone

from red_harness.core import (
    Claim,
    ClaimKind,
    Edge,
    EdgeRel,
    Node,
    NodeKind,
    NodeState,
    Verdict,
)
from red_harness.journal import Board
from red_harness.pathview import build_path, render_json, render_mermaid, render_tree

NOW = datetime(2026, 12, 12, tzinfo=timezone.utc)


def node(node_id: str, kind: str, state: str, description: str = "", reason: str = "", offset: int = 0) -> Node:
    payload = {"description": description} if description else {}
    if kind == NodeKind.FINDING:
        # The projection validates proof edges the way the board does, so a
        # finding node must name the claim that backs it.
        payload["claim_id"] = node_id
    return Node(
        id=node_id,
        run_id="run-1",
        kind=kind,
        state=state,
        created_at=NOW + timedelta(seconds=offset),
        payload=payload or None,
        reason=reason,
    )


def finding_claim(claim_id: str) -> Claim:
    return Claim(
        id=claim_id,
        run_id="run-1",
        task_id="task-1",
        kind=ClaimKind.FINDING,
        description="finding",
        observation_ids=["obs-1"],
        created_at=NOW,
    )


def edge(src: str, rel: str, dst: str, offset: int = 0) -> Edge:
    return Edge(run_id="run-1", from_id=src, rel=rel, to_id=dst, created_at=NOW + timedelta(seconds=offset))


class SolvedRunTests(unittest.TestCase):
    def board(self) -> Board:
        board = Board(run_id="run-1")
        board.nodes = [
            node("origin", NodeKind.FACT, NodeState.CONFIRMED, "objective", offset=0),
            node("goal", NodeKind.GOAL, NodeState.MET, "solve it", "flag observed", offset=1),
            node("run-1:intent:1", NodeKind.INTENT, NodeState.DONE, "probe the app", offset=2),
            node("run-1:intent:2", NodeKind.INTENT, NodeState.ABANDONED, "wrong direction", offset=3),
            node("run-1:claim:5", NodeKind.FINDING, NodeState.CONFIRMED, "flag found", offset=4),
            node("run-1:claim:6", NodeKind.FINDING, NodeState.CONFIRMED, "negative result", offset=5),
        ]
        board.edges = [
            edge("origin", EdgeRel.SPAWNS, "goal", 0),
            edge("origin", EdgeRel.DERIVED_FROM, "run-1:intent:1", 1),
            edge("origin", EdgeRel.DERIVED_FROM, "run-1:intent:2", 2),
            edge("run-1:intent:1", EdgeRel.YIELDS, "run-1:claim:5", 3),
            edge("run-1:intent:2", EdgeRel.YIELDS, "run-1:claim:6", 4),
            edge("run-1:claim:5", EdgeRel.PROVES, "goal", 5),
        ]
        board.claims = [
            finding_claim("run-1:claim:5"),
            finding_claim("run-1:claim:6"),
        ]
        return board

    def test_proof_chain_is_walked_from_the_proving_finding(self):
        view = build_path(self.board())
        self.assertTrue(view.solved)
        goal = view.goals[0]
        self.assertEqual(goal.state, NodeState.MET)
        proving = goal.children[0]
        self.assertEqual(proving.id, "run-1:claim:5")
        self.assertEqual(proving.rel, EdgeRel.PROVES)
        self.assertEqual(proving.children[0].id, "run-1:intent:1")
        self.assertEqual(proving.children[0].rel, EdgeRel.YIELDS)
        self.assertEqual(proving.children[0].children[0].id, "origin")

    def test_spawns_is_not_mistaken_for_a_proof(self):
        """``origin -spawns-> goal`` is structure, not evidence."""
        view = build_path(self.board())
        self.assertEqual([child.rel for child in view.goals[0].children], [EdgeRel.PROVES])

    def test_unrelated_work_is_a_side_branch(self):
        view = build_path(self.board())
        side = {item.id for item in view.side_branches}
        self.assertEqual(side, {"run-1:intent:2", "run-1:claim:6"})

    def test_counts_cover_every_node(self):
        view = build_path(self.board())
        self.assertEqual(view.counts["intent"], {"abandoned": 1, "done": 1})
        self.assertEqual(view.counts["finding"], {"confirmed": 2})
        self.assertEqual(view.counts["goal"], {"met": 1})

    def test_tree_shows_the_chain_and_the_branches(self):
        text = render_tree(build_path(self.board()))
        self.assertIn("solved", text)
        self.assertIn("proves", text)
        self.assertIn("yields", text)
        self.assertIn("derived_from", text)
        self.assertIn("Side branches", text)
        self.assertIn("wrong direction", text)

    def test_mermaid_is_one_chain_per_goal(self):
        text = render_mermaid(build_path(self.board()))
        self.assertTrue(text.startswith("graph RL"))
        for relation in ("proves", "yields", "derived_from"):
            self.assertIn(f"|{relation}|", text)
        self.assertIn("side-branches", text)

    def test_json_round_trips(self):
        payload = json.loads(render_json(build_path(self.board())))
        self.assertTrue(payload["solved"])
        self.assertEqual(payload["goals"][0]["state"], "met")
        self.assertEqual(payload["goals"][0]["children"][0]["rel"], "proves")
        self.assertEqual(len(payload["side_branches"]), 2)


class UnprovenRunTests(unittest.TestCase):
    def test_open_goal_reports_unproven(self):
        board = Board(run_id="run-1")
        board.nodes = [
            node("origin", NodeKind.FACT, NodeState.CONFIRMED, "objective"),
            node("goal", NodeKind.GOAL, NodeState.OPEN, "solve it", offset=1),
            node("run-1:intent:1", NodeKind.INTENT, NodeState.ABANDONED, "dead end", offset=2),
        ]
        board.edges = [edge("origin", EdgeRel.SPAWNS, "goal")]
        view = build_path(board, outcome="stagnated")
        self.assertFalse(view.solved)
        text = render_tree(view)
        self.assertIn("unproven (run outcome: stagnated)", text)

    def test_proven_graph_with_failed_outcome_shows_both(self):
        """A Run can prove its goal and still fail finalization."""
        board = Board(run_id="run-1")
        board.nodes = [
            node("goal", NodeKind.GOAL, NodeState.MET, "solve it"),
            node("run-1:claim:5", NodeKind.FINDING, NodeState.CONFIRMED, "flag", offset=1),
        ]
        board.edges = [edge("run-1:claim:5", EdgeRel.PROVES, "goal")]
        board.claims = [finding_claim("run-1:claim:5")]
        text = render_tree(build_path(board, outcome="failed"))
        self.assertIn("solved (run outcome: failed)", text)

    def test_no_goal_node_still_renders(self):
        board = Board(run_id="run-1")
        board.nodes = [node("origin", NodeKind.FACT, NodeState.CONFIRMED, "objective")]
        text = render_tree(build_path(board))
        self.assertIn("no goal node recorded", text)

    def test_cycle_guard_terminates(self):
        """A hand-built cyclic board must not hang the projection."""
        board = Board(run_id="run-1")
        board.nodes = [
            node("goal", NodeKind.GOAL, NodeState.OPEN, "solve it"),
            node("run-1:claim:1", NodeKind.FINDING, NodeState.CONFIRMED, "f"),
            node("run-1:intent:1", NodeKind.INTENT, NodeState.DONE, "i", offset=1),
        ]
        board.edges = [
            edge("run-1:claim:1", EdgeRel.PROVES, "goal"),
            edge("run-1:intent:1", EdgeRel.YIELDS, "run-1:claim:1"),
            edge("run-1:claim:1", EdgeRel.DERIVED_FROM, "run-1:intent:1"),
        ]
        view = build_path(board)
        proving = view.goals[0].children[0]
        self.assertEqual(proving.id, "run-1:claim:1")
        intent = proving.children[0]
        self.assertEqual(intent.id, "run-1:intent:1")
        # The cycle claim -> intent -> claim is cut at the repeat.
        self.assertEqual(intent.children, [])


    def test_verifier_success_without_a_met_goal_is_solved(self):
        """Success may come from the verifier; the header must say so."""
        board = Board(run_id="run-1")
        board.nodes = [
            node("origin", NodeKind.FACT, NodeState.CONFIRMED, "objective"),
            node("goal", NodeKind.GOAL, NodeState.OPEN, "solve it", offset=1),
        ]
        board.edges = [edge("origin", EdgeRel.SPAWNS, "goal")]
        view = build_path(
            board,
            Verdict(success=True, authority="verifier"),
            "succeeded",
        )
        self.assertTrue(view.solved)
        self.assertEqual(render_tree(view).splitlines()[0], "run-1  solved")
        self.assertTrue(json.loads(render_json(view))["solved"])

    def test_one_met_goal_does_not_solve_the_run(self):
        board = Board(run_id="run-1")
        board.nodes = [
            node("run-1:goal:1", NodeKind.GOAL, NodeState.MET, "first"),
            node("run-1:goal:2", NodeKind.GOAL, NodeState.OPEN, "second", offset=1),
            node("run-1:claim:3", NodeKind.FINDING, NodeState.CONFIRMED, "f", offset=2),
        ]
        board.edges = [edge("run-1:claim:3", EdgeRel.PROVES, "run-1:goal:1")]
        view = build_path(board, None, "failed")
        self.assertFalse(view.solved)
        self.assertIn("unproven (run outcome: failed)", render_tree(view))

    def test_mermaid_keys_use_the_full_node_id(self):
        """Opaque ids may share a suffix; the graph keys must not collapse."""
        board = Board(run_id="run-1")
        board.nodes = [
            node("goal", NodeKind.GOAL, NodeState.MET, "solve it"),
            node("run-1:intent:1", NodeKind.INTENT, NodeState.DONE, "i", offset=1),
            node("run-1:claim:1", NodeKind.FINDING, NodeState.CONFIRMED, "f", offset=2),
        ]
        board.edges = [
            edge("run-1:claim:1", EdgeRel.PROVES, "goal"),
            edge("run-1:intent:1", EdgeRel.YIELDS, "run-1:claim:1"),
        ]
        text = render_mermaid(build_path(board))
        self.assertIn("nrun_1_intent_1 -->|yields| nrun_1_claim_1", text)
        self.assertIn("nrun_1_claim_1 -->|proves| ngoal", text)


if __name__ == "__main__":
    unittest.main()
