import { runHash } from "../../app/router";
import { Badge } from "../../components/ui";
import { formatDuration, formatTime } from "../../components/format";
import type { RunSummary } from "../../api/types";

export function RunTable({ runs, empty }: { runs: RunSummary[]; empty: string }) {
  if (runs.length === 0) {
    return <div className="empty">{empty}</div>;
  }
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Run</th>
            <th>任务 / 目标</th>
            <th>状态</th>
            <th>Goal</th>
            <th>节点</th>
            <th>Claims</th>
            <th>创建</th>
            <th>耗时</th>
          </tr>
        </thead>
        <tbody>
          {runs.map((run) => (
            <tr key={run.run_id}>
              <td>
                <a className="mono-id" href={runHash(run.run_id, "graph")}>
                  {run.run_id}
                </a>
              </td>
              <td>
                <span className="mono-id">{run.task_id ?? "—"}</span>
                <span style={{ color: "var(--faint)" }}> · </span>
                <span className="mono-id">{run.target_id ?? "—"}</span>
              </td>
              <td>
                <div className="row" style={{ gap: 6 }}>
                  <Badge value={run.outcome || run.phase} />
                  {!run.outcome && <span style={{ color: "var(--faint)", fontSize: 11 }}>{run.phase}</span>}
                </div>
              </td>
              <td className="mono-id">
                {run.goals_met}/{run.goals_total}
              </td>
              <td className="mono-id">{run.nodes}</td>
              <td className="mono-id">{run.claims}</td>
              <td className="mono-id">{formatTime(run.created_at)}</td>
              <td className="mono-id">{formatDuration(run.started_at, run.finished_at)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
