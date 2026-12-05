import { describe, expect, it } from "vitest";
import { buildRows, describePayload, kindCounts } from "./graph";
import type { GraphEdge, GraphNode } from "./types";

function node(id: string, kind: string, payload?: unknown): GraphNode {
  return {
    id,
    run_id: "run",
    kind,
    state: "open",
    payload,
    created_at: "",
    updated_at: "",
  };
}

describe("buildRows", () => {
  it("orders goals before facts", () => {
    const rows = buildRows([node("f1", "fact"), node("g1", "goal")], []);
    expect(rows.map((row) => row.node.id)).toEqual(["g1", "f1"]);
  });

  it("indexes incoming and outgoing edges", () => {
    const edges: GraphEdge[] = [
      { run_id: "run", from: "g1", rel: "spawns", to: "i1", created_at: "" },
      { run_id: "run", from: "i1", rel: "yields", to: "f1", created_at: "" },
    ];
    const rows = buildRows(
      [node("g1", "goal"), node("i1", "intent"), node("f1", "finding")],
      edges,
    );
    const intent = rows.find((row) => row.node.id === "i1");
    expect(intent?.incoming).toHaveLength(1);
    expect(intent?.outgoing).toHaveLength(1);
  });

  it("ignores edges whose endpoints are absent", () => {
    const rows = buildRows(
      [node("g1", "goal")],
      [{ run_id: "run", from: "g1", rel: "spawns", to: "gone", created_at: "" }],
    );
    expect(rows).toHaveLength(1);
  });

  it("handles a null graph", () => {
    expect(buildRows(null, null)).toEqual([]);
  });
});

describe("describePayload", () => {
  it("reads the description field", () => {
    expect(describePayload({ description: "take the flag" })).toBe(
      "take the flag",
    );
  });

  it("returns empty for unusable payloads", () => {
    expect(describePayload(null)).toBe("");
    expect(describePayload({ other: 1 })).toBe("");
  });
});

describe("kindCounts", () => {
  it("counts every kind", () => {
    const counts = kindCounts([
      node("g1", "goal"),
      node("f1", "fact"),
      node("f2", "fact"),
    ]);
    expect(counts).toEqual({ goal: 1, fact: 2 });
  });
});
