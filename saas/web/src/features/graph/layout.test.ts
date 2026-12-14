import { describe, expect, it } from "vitest";
import type { GraphEdge, GraphNode } from "../../api/types";
import { layoutGraph } from "./layout";

function node(id: string, kind: string, createdAt = "2026-01-01T00:00:00Z"): GraphNode {
  return { id, run_id: "run-1", kind, state: "open", created_at: createdAt };
}

function edge(from: string, to: string, rel = "yields"): GraphEdge {
  return { run_id: "run-1", from, rel, to, created_at: "2026-01-01T00:00:00Z" };
}

describe("layoutGraph", () => {
  it("places goals at rank 0 and reaches deterministic positions", () => {
    const layout = layoutGraph(
      [node("origin", "fact"), node("intent-1", "intent"), node("finding-1", "finding"), node("goal", "goal")],
      [edge("finding-1", "goal", "proves"), edge("intent-1", "finding-1"), edge("origin", "intent-1", "derived_from")],
    );
    expect(layout.byId["goal"].rank).toBe(0);
    expect(layout.byId["finding-1"].rank).toBe(1);
    expect(layout.byId["intent-1"].rank).toBe(2);
    expect(layout.byId["origin"].rank).toBe(3);
    expect(layout.edges).toHaveLength(3);
    expect(layout.width).toBeGreaterThan(0);
  });

  it("tolerates cycles without hanging", () => {
    const layout = layoutGraph(
      [node("a", "intent"), node("b", "finding")],
      [edge("a", "b"), edge("b", "a")],
    );
    expect(layout.nodes).toHaveLength(2);
    expect(layout.edges).toHaveLength(2);
  });
});
