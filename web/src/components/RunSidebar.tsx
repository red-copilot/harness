import { useEffect, useState } from "react";
import type { RunSummary } from "../types";
import { listRuns } from "../api";
import { Badge } from "./Badge";

interface RunSidebarProps {
  selected: string | null;
  onSelect: (runID: string) => void;
  refreshToken: number;
}

export function RunSidebar({ selected, onSelect, refreshToken }: RunSidebarProps) {
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    listRuns(50, controller.signal)
      .then((data) => {
        setRuns(data);
        setError(null);
      })
      .catch((err: unknown) => {
        if ((err as Error).name !== "AbortError") {
          setError((err as Error).message);
        }
      });
    return () => controller.abort();
  }, [refreshToken]);

  return (
    <aside className="sidebar">
      <header>
        <h1>Runs</h1>
        <span className="run-meta">{runs.length}</span>
      </header>
      {error && <div className="error-banner">{error}</div>}
      <ul className="run-list">
        {runs.map((run) => (
          <li key={run.run_id}>
            <button
              className={run.run_id === selected ? "active" : ""}
              onClick={() => onSelect(run.run_id)}
            >
              <div className="run-id">{run.run_id}</div>
              <div className="run-meta">
                <Badge value={run.outcome || run.phase} />
                {run.goals_total > 0 && (
                  <span>
                    goals {run.goals_met}/{run.goals_total}
                  </span>
                )}
                <span>{run.nodes} nodes</span>
              </div>
            </button>
          </li>
        ))}
        {runs.length === 0 && !error && (
          <li className="empty">No runs recorded yet.</li>
        )}
      </ul>
    </aside>
  );
}
