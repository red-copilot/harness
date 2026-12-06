import { useRuns } from "../../api/queries";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";
import { RunTable } from "../runs/RunTable";

export function ReportsPage() {
  const query = useRuns({ limit: 100 });
  const runs = query.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <div className="stack">
      <div className="commandbar"><h1>报告中心</h1></div>
      <div className="notice">报告按需生成，不默认落盘。Markdown / JSON 报告包含 verdict、goal 证明边与 journal 链状态。</div>
      {query.error && <ErrorBox error={query.error} onRetry={() => void query.refetch()} />}
      <Panel title="最近行动" flush>
        {query.isLoading ? <Skeleton lines={6} /> : <RunTable runs={runs} empty="尚无行动报告。" />}
      </Panel>
    </div>
  );
}
