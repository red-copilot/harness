import { useArtifacts, useBoard, useChain, useGraph, useRun, useVerdict } from "../../api/queries";
import { useRunStream } from "../../api/stream";
import { navigate, RUN_TABS, runHash } from "../../app/router";
import { Badge, ErrorBox, Panel, Skeleton, Tabs } from "../../components/ui";
import { PhaseRail } from "../../components/PhaseRail";
import { formatDateTime, formatDuration } from "../../components/format";
import { t, type RunTab } from "../../i18n";
import { BoardView } from "../board/BoardView";
import { EvidenceView } from "../evidence/EvidenceView";
import { GraphView } from "../graph/GraphView";
import { ReportView } from "../reports/ReportView";
import { TimelineView } from "../timeline/TimelineView";
import { OverviewTab } from "./OverviewTab";

export function RunDetailPage({
  runId,
  tab,
  query,
}: {
  runId: string;
  tab: RunTab;
  query: Record<string, string>;
}) {
  const runQuery = useRun(runId);
  const run = runQuery.data;
  const live = Boolean(run && run.phase !== "terminal");
  const graph = useGraph(runId, live);
  const verdict = useVerdict(runId);
  const board = useBoard(runId, live && tab === "board");
  const chain = useChain(runId);
  const artifacts = useArtifacts(runId, live);
  const stream = useRunStream(tab === "timeline" ? runId : null);

  const onSelectNode = (nodeId: string | null) => {
    const nextQuery = { ...query };
    if (nodeId) {
      nextQuery.node = nodeId;
    } else {
      delete nextQuery.node;
    }
    navigate(runHash(runId, "graph", nextQuery));
  };

  return (
    <div className="stack">
      <div className="run-head">
        <div className="crumbs">
          <a href="#/runs">行动</a> / <span className="mono-id">{runId}</span>
        </div>
        <div className="run-title">
          <h1>{run?.task_id || runId}</h1>
          {run && <Badge value={run.outcome || run.phase} />}
          {run?.outcome && <span className="mono-id">{run.phase}</span>}
          <span className="grow" style={{ flex: 1 }} />
          <button className="btn" onClick={() => void runQuery.refetch()} disabled={runQuery.isFetching}>
            {t.common.refresh}
          </button>
        </div>
        {run && (
          <>
            <div className="run-meta">
              <span>
                目标 <b className="mono-id">{run.target_id ?? "—"}</b>
              </span>
              <span>
                创建 <b className="mono-id">{formatDateTime(run.created_at)}</b>
              </span>
              <span>
                耗时 <b className="mono-id">{formatDuration(run.started_at, run.finished_at)}</b>
              </span>
              <span>
                Claims <b className="mono-id">{run.claims}</b>
              </span>
              <span>
                Intent <b className="mono-id">{run.intents}</b>
              </span>
            </div>
            <div style={{ marginTop: 10 }}>
              <PhaseRail phase={run.phase} />
            </div>
          </>
        )}
      </div>

      {runQuery.error && <ErrorBox error={runQuery.error} onRetry={() => void runQuery.refetch()} />}
      {runQuery.isLoading && <Skeleton lines={6} />}

      <Tabs
        tabs={RUN_TABS.map((id) => ({ id, label: t.tabs[id] }))}
        active={tab}
        onChange={(id) => navigate(runHash(runId, id as RunTab, query))}
      />

      {tab === "overview" && run && (
        <OverviewTab run={run} graph={graph.data} verdict={verdict.data} />
      )}

      {tab === "graph" && (
        <Panel title="探索图">
          {graph.isLoading ? (
            <Skeleton lines={6} />
          ) : graph.error ? (
            <ErrorBox error={graph.error} onRetry={() => void graph.refetch()} />
          ) : graph.data ? (
            <GraphView graph={graph.data} selectedId={query.node} onSelect={onSelectNode} />
          ) : (
            <Skeleton lines={4} />
          )}
        </Panel>
      )}

      {tab === "board" && (
        <>
          {board.isLoading ? (
            <Skeleton lines={6} />
          ) : board.error ? (
            <ErrorBox error={board.error} onRetry={() => void board.refetch()} />
          ) : board.data ? (
            <BoardView board={board.data} />
          ) : null}
        </>
      )}

      {tab === "evidence" && (
        <EvidenceView
          runId={runId}
          artifacts={artifacts.data ?? []}
          chain={chain.data}
          onVerify={() => void chain.refetch()}
          verifying={chain.isFetching}
        />
      )}

      {tab === "timeline" && <TimelineView stream={stream} />}

      {tab === "report" && <ReportView runId={runId} />}
    </div>
  );
}
