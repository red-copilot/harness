import { describe, expect, it } from "vitest";
import type { GraphEdge, GraphNode } from "../../api/types";
import { layoutGraph } from "./layout";

const at = "2026-01-01T00:00:00Z";

function node(id: string, kind: string): GraphNode {
  return { id, run_id: "run", kind, state: "open", created_at: at, updated_at: at };
}

function edge(from: string, rel: string, to: string): GraphEdge {
  return { run_id: "run", from, rel, to, created_at: at };
}

describe("layoutGraph", () => {
  it("ranks goals first, then their descendants", () => {
    const nodes = [node("goal", "goal"), node("intent-1", "intent"), node("finding-1", "finding")];
    const edges = [edge("goal", "spawns", "intent-1"), edge("intent-1", "yields", "finding-1")];
    const layout = layoutGraph(nodes, edges);
    expect(layout.byId.goal.rank).toBe(0);
    expect(layout.byId["intent-1"].rank).toBe(1);
    expect(layout.byId["finding-1"].rank).toBe(2);
    expect(layout.width).toBeGreaterThan(0);
    expect(layout.height).toBeGreaterThan(0);
  });

  it("does not promote a goal through an incoming proves edge", () => {
    const nodes = [node("goal", "goal"), node("fact-1", "fact")];
    const edges = [edge("fact-1", "proves", "goal")];
    const layout = layoutGraph(nodes, edges);
    expect(layout.byId.goal.rank).toBe(0);
    expect(layout.byId["fact-1"].rank).toBe(1);
  });

  it("is deterministic and cycle-safe", () => {
    const nodes = [node("a", "intent"), node("b", "finding")];
    const edges = [edge("a", "yields", "b"), edge("b", "derived_from", "a")];
    const first = layoutGraph(nodes, edges);
    const second = layoutGraph(nodes, edges);
    expect(first.nodes.map((entry) => entry.node.id)).toEqual(second.nodes.map((entry) => entry.node.id));
    expect(first.nodes).toHaveLength(2);
  });

  it("orders siblings by kind then id", () => {
    const nodes = [node("fact-b", "fact"), node("fact-a", "fact"), node("goal", "goal")];
    const layout = layoutGraph(nodes, []);
    const ids = layout.nodes.map((entry) => entry.node.id);
    expect(ids.indexOf("goal")).toBeLessThan(ids.indexOf("fact-a"));
    expect(ids.indexOf("fact-a")).toBeLessThan(ids.indexOf("fact-b"));
  });
});
