import { useMemo } from "react";
import type { RunGraph } from "../../api/types";
import type { V6ProjectGraph } from "../../api/v6-types";
import { GraphView } from "../graph/GraphView";

export function ProjectGraphTab({
  graph,
  selectedId,
  onSelect,
}: {
  graph: V6ProjectGraph;
  selectedId?: string;
  onSelect: (id: string | null) => void;
}) {
  const adapted = useMemo<RunGraph>(() => ({
    run_id: graph.project_id,
    revision: graph.revision,
    nodes: graph.nodes.map((node) => ({
      id: node.id,
      run_id: graph.project_id,
      kind: node.kind,
      state: node.state ?? node.intent_kind ?? node.fact_kind ?? "active",
      payload: node,
      created_at: "",
      updated_at: "",
    })),
    edges: graph.edges.map((edge) => ({
      run_id: graph.project_id,
      from: edge.from,
      rel: edge.kind,
      to: edge.to,
      created_at: "",
    })),
    goals_met: false,
  }), [graph]);

  return <GraphView graph={adapted} selectedId={selectedId} onSelect={onSelect} />;
}
