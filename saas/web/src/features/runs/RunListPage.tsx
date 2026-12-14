import type { RunFilters } from "../../api/queries";
import { useRuns, useTargets } from "../../api/queries";
import { navigate } from "../../app/router";
import { Badge, ErrorBox, EmptyState, Panel, Skeleton } from "../../components/ui";
import { formatDateTime, formatDuration, shortId } from "../../components/format";

export function RunListPage({ query }: { query: Record<string, string> }) {
  const filters: RunFilters = {
    phase: query.phase ?? "",
    outcome: query.outcome ?? "",
    target_id: query.target_id ?? "",
    q: query.q ?? "",
  };
  const runs = useRuns(filters);
  const targets = useTargets();

  const update = (key: keyof RunFilters, value: string) => {
    const next = { ...query, [key]: value };
    if (!value) delete next[key];
    navigate("/runs", next);
  };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>行动列表</h1>
          <p>每个 Run 对应一个目标与一份可验证 journal</p>
        </div>
        <div className="page-actions">
          <button className="btn" type="button" onClick={() => void runs.refetch()}>
            刷新
          </button>
          <a className="btn primary" href="#/new">
            新建行动
          </a>
        </div>
      </div>

      <div className="filters">
        <select
          className="select"
          value={filters.phase}
          onChange={(event) => update("phase", event.target.value)}
          aria-label="按阶段过滤"
        >
          <option value="">全部阶段</option>
          {["queued", "provisioning", "running", "verifying", "terminal"].map((phase) => (
            <option key={phase} value={phase}>
              {phase}
            </option>
          ))}
        </select>
        <select
          className="select"
          value={filters.outcome}
          onChange={(event) => update("outcome", event.target.value)}
          aria-label="按结果过滤"
        >
          <option value="">全部结果</option>
          {["succeeded", "failed", "cancelled", "timed_out", "interrupted", "stagnated"].map(
            (outcome) => (
              <option key={outcome} value={outcome}>
                {outcome}
              </option>
            ),
          )}
        </select>
        <select
          className="select"
          value={filters.target_id}
          onChange={(event) => update("target_id", event.target.value)}
          aria-label="按目标过滤"
        >
          <option value="">全部目标</option>
          {(targets.data ?? []).map((target) => (
            <option key={target.id} value={target.id}>
              {target.name}
            </option>
          ))}
        </select>
        <input
          className="input"
          placeholder="搜索 run / 任务 / 目标 / objective"
          defaultValue={filters.q}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              update("q", (event.target as HTMLInputElement).value.trim());
            }
          }}
          aria-label="搜索行动"
        />
        {(filters.phase || filters.outcome || filters.target_id || filters.q) && (
          <button className="btn sm ghost" type="button" onClick={() => navigate("/runs")}>
            清除过滤
          </button>
        )}
      </div>

      <Panel flush>
        {runs.isLoading ? (
          <Skeleton lines={6} />
        ) : runs.error ? (
          <ErrorBox error={runs.error} onRetry={() => void runs.refetch()} />
        ) : (runs.data ?? []).length === 0 ? (
          <EmptyState
            title="没有匹配的行动"
            action={
              <a className="btn primary" href="#/new">
                新建行动
              </a>
            }
          >
            调整过滤条件，或启动一次新的 Run。
          </EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>Run</th>
                  <th>任务 / 目标</th>
                  <th>预设</th>
                  <th>阶段</th>
                  <th>结果</th>
                  <th>进度</th>
                  <th>创建</th>
                  <th>耗时</th>
                </tr>
              </thead>
              <tbody>
                {(runs.data ?? []).map((run) => (
                  <tr
                    key={run.run_id}
                    className="clickable"
                    onClick={() => navigate(`/runs/${run.run_id}/overview`)}
                  >
                    <td className="mono">
                      <a
                        href={`#/runs/${run.run_id}/overview`}
                        onClick={(event) => event.stopPropagation()}
                      >
                        {shortId(run.run_id, 20)}
                      </a>
                    </td>
                    <td>
                      <div>{run.task_id || "—"}</div>
                      <div className="faint mono" style={{ fontSize: 11 }}>
                        {run.target_name || run.target_id || "—"}
                      </div>
                    </td>
                    <td className="mono faint">{run.preset_id || "—"}</td>
                    <td>
                      <Badge value={run.phase} label={run.phase} />
                    </td>
                    <td>
                      {run.outcome ? (
                        <Badge value={run.outcome} label={run.outcome} />
                      ) : run.live ? (
                        <span className="faint">live</span>
                      ) : (
                        <span className="faint">—</span>
                      )}
                    </td>
                    <td className="mono faint">
                      {run.intents ?? 0} intent · {run.attempts ?? 0} attempt ·{" "}
                      {run.artifacts ?? 0} art
                    </td>
                    <td className="mono faint">{formatDateTime(run.created_at)}</td>
                    <td className="mono faint">
                      {formatDuration(run.started_at || run.created_at, run.finished_at)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}
