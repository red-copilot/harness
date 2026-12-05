import type { GraphEdge, GraphNode } from "./types";

// graphLayout turns the exploration graph into render-ready rows. It is pure so
// it can be unit tested without a DOM. Nodes are grouped by kind and edges are
// indexed to each endpoint, mirroring the ordering the Go prompt renderer uses.

export interface NodeRow {
  node: GraphNode;
  outgoing: GraphEdge[];
  incoming: GraphEdge[];
}

export const KIND_ORDER = ["goal", "hint", "intent", "finding", "fact"];

export function describePayload(payload: unknown): string {
  if (payload === undefined || payload === null) return "";
  if (typeof payload === "string") return payload;
  if (typeof payload === "object" && "description" in payload) {
    const value = (payload as { description?: unknown }).description;
    return typeof value === "string" ? value : "";
  }
  return "";
}

export function buildRows(
  nodes: GraphNode[] | null,
  edges: GraphEdge[] | null,
): NodeRow[] {
  const list = nodes ?? [];
  const links = edges ?? [];
  const rows = new Map<string, NodeRow>();
  for (const node of list) rows.set(node.id, { node, outgoing: [], incoming: [] });
  for (const edge of links) {
    rows.get(edge.from)?.outgoing.push(edge);
    rows.get(edge.to)?.incoming.push(edge);
  }
  return [...rows.values()].sort((a, b) => {
    const rank =
      KIND_ORDER.indexOf(a.node.kind) - KIND_ORDER.indexOf(b.node.kind);
    if (rank !== 0) return rank;
    return a.node.id.localeCompare(b.node.id);
  });
}

export function kindCounts(nodes: GraphNode[] | null): Record<string, number> {
  const counts: Record<string, number> = {};
  for (const node of nodes ?? []) {
    counts[node.kind] = (counts[node.kind] ?? 0) + 1;
  }
  return counts;
}
