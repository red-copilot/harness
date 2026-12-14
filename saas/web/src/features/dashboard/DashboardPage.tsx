import { useQuery } from "@tanstack/react-query";
import { Link } from "../../components/Link";
import { api } from "../../api/client";
import { useCapacity, useSummary, useRuns } from "../../api/queries";
import type { AuditEntry } from "../../api/types";
import { Badge, ErrorBox, Panel, Skeleton, Stat } from "../../components/ui";
import { formatDateTime, shortId } from "../../components/format";

export function DashboardPage() {
  const summary = useSummary();
  const capacity = useCapacity();
  const runs = useRuns();
  const audit = useQuery({
    queryKey: ["audit", 12],
    queryFn: () => api<AuditEntry[]>("/api/audit?limit=12"),
  });

  const activeRuns = (runs.data ?? []).filter((run) => run.live).slice(0, 8);
  const recentRuns = (runs.data ?? []).slice(0, 8);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>控制台</h1>
          <p>可审计的执行内核 · 单写者 journal · 证据优先</p>
        </div>
        <div className="page-actions">
          <Link className="btn primary" to="/new">
            新建行动
          </Link>
        </div>
      </div>

      {summary.error && <ErrorBox error={summary.error} onRetry={() => void summary.refetch()} />}
      {summary.isLoading ? (
        <Skeleton lines={2} />
      ) : (
        <div className="grid-4">
          <Stat
            label="运行总数"
            value={summary.data?.runs ?? 0}
            sub={`活跃 ${summary.data?.active ?? 0} · 排队 ${capacity.data?.queued ?? 0}`}
          />
          <Stat
            label="成功率"
            value={`${Math.round((summary.data?.success_rate ?? 0) * 100)}%`}
            sub={`成功 ${summary.data?.succeeded ?? 0} / 终态 ${summary.data?.terminal ?? 0}`}
          />
          <Stat
            label="已归档证据"
            value={summary.data?.artifacts ?? 0}
            sub={`已证明 goal ${summary.data?.goals_met ?? 0}`}
          />
          <Stat
            label="容量"
            value={`${capacity.data?.active ?? 0}/${capacity.data?.max_runs ?? "—"}`}
            sub={`会话上限 ${capacity.data?.max_sessions ?? "—"} · 队列 ${capacity.data?.max_queued ?? "—"}`}
          />
        </div>
      )}

      <div className="grid-2">
        <Panel
          title="活跃行动"
          hint="每 4 秒刷新"
          flush
          actions={
            <Link className="btn sm" to="/runs">
              全部行动
            </Link>
          }
        >
          {runs.isLoading ? (
            <Skeleton lines={4} />
          ) : runs.error ? (
            <ErrorBox error={runs.error} onRetry={() => void runs.refetch()} />
          ) : activeRuns.length === 0 ? (
            <div className="empty">
              <strong>没有活跃行动</strong>
              <div>从「新建行动」启动一次本地脚本闭环验证。</div>
            </div>
          ) : (
            <div className="table-wrap">
              <table className="data">
                <thead>
                  <tr>
                    <th>Run</th>
                    <th>任务</th>
                    <th>阶段</th>
                    <th>结果</th>
                  </tr>
                </thead>
                <tbody>
                  {activeRuns.map((run) => (
                    <tr key={run.run_id}>
                      <td className="mono">
                        <Link to={`/runs/${run.run_id}/overview`}>
                          {shortId(run.run_id, 16)}
                        </Link>
                      </td>
                      <td>{run.task_id || "—"}</td>
                      <td>
                        <Badge value={run.phase} label={run.phase} />
                      </td>
                      <td className="muted">运行中</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>

        <Panel title="最近行动" flush>
          {recentRuns.length === 0 ? (
            <div className="empty">尚无 Run。</div>
          ) : (
            <div className="table-wrap">
              <table className="data">
                <thead>
                  <tr>
                    <th>Run</th>
                    <th>阶段 / 结果</th>
                    <th>创建</th>
                  </tr>
                </thead>
                <tbody>
                  {recentRuns.map((run) => (
                    <tr key={run.run_id}>
                      <td>
                        <Link className="mono" to={`/runs/${run.run_id}/overview`}>
                          {shortId(run.run_id, 18)}
                        </Link>
                      </td>
                      <td>
                        <Badge
                          value={run.outcome || run.phase}
                          label={run.outcome || run.phase}
                        />
                      </td>
                      <td className="mono faint">{formatDateTime(run.created_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      </div>

      <Panel title="最近操作员动作" flush>
        {audit.isLoading ? (
          <Skeleton lines={3} />
        ) : audit.error ? (
          <ErrorBox error={audit.error} />
        ) : (audit.data ?? []).length === 0 ? (
          <div className="empty">尚无操作员动作。</div>
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>动作</th>
                  <th>对象</th>
                  <th>结果</th>
                </tr>
              </thead>
              <tbody>
                {(audit.data ?? []).slice().reverse().map((entry) => (
                  <tr key={entry.seq}>
                    <td className="mono faint">{formatDateTime(entry.at)}</td>
                    <td className="mono">{entry.action}</td>
                    <td className="mono">{shortId(entry.target, 26)}</td>
                    <td>
                      <Badge
                        value={entry.outcome === "failed" ? "failed" : "succeeded"}
                        label={entry.outcome}
                      />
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
