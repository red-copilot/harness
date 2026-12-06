import { useDeferredValue, useState } from "react";
import { useRuns } from "../../api/queries";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";
import { t } from "../../i18n";
import { RunTable } from "./RunTable";

const PHASES = ["queued", "provisioning", "running", "verifying", "terminal"];
const OUTCOMES = ["succeeded", "failed", "cancelled", "timed_out", "interrupted", "stagnated"];

export function RunListPage() {
  const [phase, setPhase] = useState("");
  const [outcome, setOutcome] = useState("");
  const [search, setSearch] = useState("");
  const deferredSearch = useDeferredValue(search.trim());
  const query = useRuns({ phase, outcome, query: deferredSearch, limit: 50 });
  const runs = query.data?.pages.flatMap((page) => page.items) ?? [];

  return (
    <div className="stack">
      <div className="commandbar">
        <h1>{t.nav.runs}</h1>
        <div className="row">
          <a className="btn primary" href="#/new">新建行动</a>
          <button className="btn" onClick={() => void query.refetch()} disabled={query.isFetching}>
            {t.common.refresh}
          </button>
        </div>
      </div>

      <div className="toolbar">
        <input
          className="input"
          style={{ minWidth: 220 }}
          placeholder="搜索 Run / 任务 / 目标"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          aria-label="搜索行动"
        />
        <select className="select" value={phase} onChange={(event) => setPhase(event.target.value)} aria-label="阶段">
          <option value="">全部阶段</option>
          {PHASES.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </select>
        <select className="select" value={outcome} onChange={(event) => setOutcome(event.target.value)} aria-label="结果">
          <option value="">全部结果</option>
          {OUTCOMES.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </select>
        <span className="grow" />
        <span style={{ color: "var(--muted)", fontSize: 12 }}>{runs.length} 个结果</span>
      </div>

      {query.error && <ErrorBox error={query.error} onRetry={() => void query.refetch()} />}

      <Panel flush>
        {query.isLoading ? <Skeleton lines={8} /> : <RunTable runs={runs} empty="没有匹配的行动。" />}
      </Panel>

      <div className="row" style={{ justifyContent: "center" }}>
        {query.hasNextPage ? (
          <button className="btn" onClick={() => void query.fetchNextPage()} disabled={query.isFetchingNextPage}>
            {query.isFetchingNextPage ? t.common.loading : t.common.loadMore}
          </button>
        ) : (
          runs.length > 0 && <span style={{ color: "var(--faint)", fontSize: 12 }}>{t.common.noMore}</span>
        )}
      </div>
    </div>
  );
}
