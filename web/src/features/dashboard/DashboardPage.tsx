import { useRuns } from "../../api/queries";
import { ErrorBox, Panel, Skeleton, StatTile } from "../../components/ui";
import { RunTable } from "../runs/RunTable";

export function DashboardPage() {
  const query = useRuns({ limit: 100 });
  const runs = query.data?.pages.flatMap((page) => page.items) ?? [];
  const loading = query.isLoading;
  const live = runs.filter((run) => run.phase !== "terminal");
  const succeeded = runs.filter((run) => run.outcome === "succeeded").length;
  const goalsMet = runs.reduce((total, run) => total + run.goals_met, 0);
  const goalsTotal = runs.reduce((total, run) => total + run.goals_total, 0);
  const nodes = runs.reduce((total, run) => total + run.nodes, 0);
  const rate = runs.length === 0 ? 0 : Math.round((succeeded / runs.length) * 100);

  return (
    <div className="stack">
      <div className="commandbar">
        <h1>控制台</h1>
        <div className="row">
          <a className="btn primary" href="#/new">新建行动</a>
          <button className="btn" onClick={() => void query.refetch()} disabled={query.isFetching}>
            刷新
          </button>
        </div>
      </div>

      {query.error && <ErrorBox error={query.error} onRetry={() => void query.refetch()} />}

      <div className="stat-grid">
        <StatTile label="活跃行动" value={live.length} sub={`共 ${runs.length} 个 Run`} accent="var(--accent)" />
        <StatTile label="成功率" value={`${rate}%`} sub={`${succeeded} 成功`} accent="var(--good)" />
        <StatTile label="已证明 Goal" value={`${goalsMet}/${goalsTotal}`} sub="探索图权威" accent="var(--amber)" />
        <StatTile label="图节点" value={nodes} sub="工作记忆规模" />
      </div>

      <Panel title={`活跃行动（${live.length}）`} flush>
        {loading ? (
          <Skeleton lines={5} />
        ) : (
          <RunTable runs={live} empty="当前没有进行中的行动。" />
        )}
      </Panel>

      <Panel title="最近行动" flush actions={<a className="btn ghost" href="#/runs">查看全部</a>}>
        {loading ? <Skeleton lines={6} /> : <RunTable runs={runs.slice(0, 12)} empty="尚未创建任何行动。" />}
      </Panel>
    </div>
  );
}
