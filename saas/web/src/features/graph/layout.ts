import type { GraphEdge, GraphNode } from "../../api/types";

export const KIND_ORDER = ["goal", "hint", "intent", "finding", "fact"];

export const NODE_W = 180;
export const NODE_H = 54;
export const GAP_X = 96;
export const GAP_Y = 28;
export const PAD = 40;

export interface PositionedNode {
  node: GraphNode;
  x: number;
  y: number;
  rank: number;
}

export interface RoutedEdge {
  edge: GraphEdge;
  from: PositionedNode;
  to: PositionedNode;
  path: string;
}

export interface GraphLayout {
  nodes: PositionedNode[];
  edges: RoutedEdge[];
  width: number;
  height: number;
  byId: Record<string, PositionedNode>;
}

function kindRank(kind: string): number {
  const index = KIND_ORDER.indexOf(kind);
  return index === -1 ? KIND_ORDER.length : index;
}

function edgePath(from: PositionedNode, to: PositionedNode): string {
  const x1 = from.x + NODE_W;
  const y1 = from.y + NODE_H / 2;
  const x2 = to.x;
  const y2 = to.y + NODE_H / 2;
  if (x2 <= x1) {
    const bow = Math.max(y1, y2) + NODE_H + 24;
    return `M ${x1} ${y1} C ${x1 + 64} ${bow}, ${x2 - 64} ${bow}, ${x2} ${y2}`;
  }
  const mid = (x1 + x2) / 2;
  return `M ${x1} ${y1} C ${mid} ${y1}, ${mid} ${y2}, ${x2} ${y2}`;
}

/**
 * Deterministic layered layout. Edges point toward the goal
 * (origin → intent → finding → goal), so goals sit at rank 0 and predecessors
 * are ranked by walking edges backwards from a ranked endpoint. Cycles are
 * tolerated by the bounded longest-path relaxation, so a malformed graph still
 * renders instead of hanging the UI. Unreachable nodes are placed after the
 * deepest rank.
 */
export function layoutGraph(nodes: GraphNode[], edges: GraphEdge[]): GraphLayout {
  const byNodeId = new Map(nodes.map((node) => [node.id, node]));
  const goals = new Set(
    nodes.filter((node) => node.kind === "goal").map((node) => node.id),
  );
  const connected = edges.filter(
    (edge) => byNodeId.has(edge.from) && byNodeId.has(edge.to),
  );

  const rank = new Map<string, number>();
  for (const id of goals) {
    rank.set(id, 0);
  }
  for (let pass = 0; pass < nodes.length; pass++) {
    let changed = false;
    for (const edge of connected) {
      if (goals.has(edge.from)) continue;
      const toRank = rank.get(edge.to);
      if (toRank === undefined) continue;
      const nextRank = toRank + 1;
      const current = rank.get(edge.from);
      if (current === undefined || nextRank > current) {
        rank.set(edge.from, nextRank);
        changed = true;
      }
    }
    if (!changed) break;
  }
  let maxRank = 0;
  for (const value of rank.values()) {
    maxRank = Math.max(maxRank, value);
  }
  for (const node of nodes) {
    if (!rank.has(node.id)) {
      rank.set(node.id, maxRank + 1);
    }
  }

  const rows = new Map<number, GraphNode[]>();
  for (const node of nodes) {
    const nodeRank = rank.get(node.id) ?? 0;
    const row = rows.get(nodeRank) ?? [];
    row.push(node);
    rows.set(nodeRank, row);
  }

  const positioned: PositionedNode[] = [];
  const byId: Record<string, PositionedNode> = {};
  let maxRow = 0;
  for (const [nodeRank, row] of [...rows.entries()].sort((a, b) => a[0] - b[0])) {
    row.sort((a, b) => {
      const kind = kindRank(a.kind) - kindRank(b.kind);
      if (kind !== 0) return kind;
      if (a.created_at !== b.created_at) return a.created_at < b.created_at ? -1 : 1;
      return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
    });
    maxRow = Math.max(maxRow, row.length);
    row.forEach((node, index) => {
      const entry: PositionedNode = {
        node,
        rank: nodeRank,
        x: PAD + nodeRank * (NODE_W + GAP_X),
        y: PAD + index * (NODE_H + GAP_Y),
      };
      positioned.push(entry);
      byId[node.id] = entry;
    });
  }

  const routed: RoutedEdge[] = [];
  for (const edge of edges) {
    const from = byId[edge.from];
    const to = byId[edge.to];
    if (!from || !to) continue;
    routed.push({ edge, from, to, path: edgePath(from, to) });
  }

  const ranks = maxRank + (rows.has(maxRank + 1) ? 1 : 0);
  return {
    nodes: positioned,
    edges: routed,
    width: PAD * 2 + (ranks + 1) * NODE_W + ranks * GAP_X,
    height: PAD * 2 + Math.max(maxRow, 1) * NODE_H + Math.max(maxRow - 1, 0) * GAP_Y,
    byId,
  };
}
