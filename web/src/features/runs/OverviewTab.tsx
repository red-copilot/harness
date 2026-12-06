import type { RunGraph, RunSummary, VerdictRecord } from "../../api/types";
import { describePayload, formatDuration } from "../../components/format";
import { Badge, EmptyState, Panel, StatTile } from "../../components/ui";

export function OverviewTab({
  run,
  graph,
  verdict,
}: {
  run: RunSummary;
  graph?: RunGraph;
  verdict?: VerdictRecord | null;
}) {
  const goals = (graph?.nodes ?? []).filter((node) => node.kind === "goal");
  const proofs = graph?.edges.filter((edge) => edge.rel === "proves") ?? [];

  return (
    <div className="stack">
      <div className="stat-grid">
        <StatTile
          label="Goal"
          value={`${run.goals_met}/${run.goals_total}`}
          sub={graph?.goals_met ? "图权威已成立" : "尚未全部证明"}
          accent="var(--amber)"
        />
        <StatTile label="节点" value={run.nodes} sub="探索图" />
        <StatTile label="Intents" value={run.intents} sub={`${run.attempts} attempts`} />
        <StatTile label="Claims" value={run.claims} sub="含 finding / negative" />
        <StatTile label="耗时" value={formatDuration(run.started_at, run.finished_at)} sub={run.phase} />
      </div>

      <Panel title="Verdict">
        {verdict ? (
          <div className="stack" style={{ gap: 8 }}>
            <div className="row">
              <Badge value={verdict.success ? "succeeded" : "failed"} label={verdict.success ? "成功" : "失败"} />
              <Badge value={verdict.authority} tone="accent" />
              {typeof verdict.score === "number" && <span className="mono-id">score={verdict.score}</span>}
            </div>
            {verdict.message && <p>{verdict.message}</p>}
          </div>
        ) : (
          <span style={{ color: "var(--muted)" }}>该 Run 尚未产生 verdict。</span>
        )}
      </Panel>

      <Panel title="Goal 与证明" flush>
        {goals.length === 0 ? (
          <EmptyState title="尚无 goal 节点" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Goal</th>
                  <th>状态</th>
                  <th>说明</th>
                  <th>证明</th>
                </tr>
              </thead>
              <tbody>
                {goals.map((goal) => {
                  const goalProofs = proofs.filter((edge) => edge.to === goal.id);
                  return (
                    <tr key={goal.id}>
                      <td className="mono-id">{goal.id}</td>
                      <td>
                        <Badge value={goal.state} />
                      </td>
                      <td className="wrap">{goal.reason ?? (describePayload(goal.payload) || "—")}</td>
                      <td className="wrap">
                        {goalProofs.length === 0
                          ? "—"
                          : goalProofs.map((edge) => `${edge.from}`).join(", ")}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}
