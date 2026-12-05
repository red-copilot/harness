import { useEffect, useState } from "react";
import type { RunGraph } from "../types";
import { getGraph } from "../api";
import { buildRows, describePayload } from "../graph";

interface GraphPanelProps {
  runID: string;
  refreshToken: number;
}

// GraphPanel renders the exploration graph as an ordered trail: goals first,
// then hints, then the work. It shows relations inline so an operator can read
// lineage without opening the journal.
export function GraphPanel({ runID, refreshToken }: GraphPanelProps) {
  const [graph, setGraph] = useState<RunGraph | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    getGraph(runID, controller.signal)
      .then((data) => {
        setGraph(data);
        setError(null);
      })
      .catch((err: unknown) => {
        if ((err as Error).name !== "AbortError") {
          setError((err as Error).message);
        }
      });
    return () => controller.abort();
  }, [runID, refreshToken]);

  if (error) return <div className="error-banner">{error}</div>;
  if (!graph) return <div className="empty">Loading graph…</div>;

  const rows = buildRows(graph.nodes, graph.edges);
  if (rows.length === 0) {
    return <div className="empty">This run has no exploration graph yet.</div>;
  }

  return (
    <div className="panel">
      {rows.map(({ node, outgoing, incoming }) => (
        <div className="node-row" key={node.id}>
          <div className={`node-kind ${node.kind}`} />
          <div className="node-body">
            <div className="node-head">
              <span className="node-id">{node.id}</span>
              <span className={`badge ${node.state}`}>{node.kind}</span>
              <span className={`badge ${node.state}`}>{node.state}</span>
            </div>
            {describePayload(node.payload) && (
              <div className="node-desc">{describePayload(node.payload)}</div>
            )}
            {(incoming.length > 0 || outgoing.length > 0) && (
              <div className="relations">
                {incoming.map((edge, index) => (
                  <span className="rel" key={`in-${index}`}>
                    {edge.from} --{edge.rel}--&gt; me
                  </span>
                ))}
                {outgoing.map((edge, index) => (
                  <span className="rel" key={`out-${index}`}>
                    me --{edge.rel}--&gt; {edge.to}
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>
      ))}
    </div>
  );
}
