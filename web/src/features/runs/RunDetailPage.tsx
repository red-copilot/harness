import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import { useArtifacts, useBoard, useChain, useGraph, useRun, useVerdict } from "../../api/queries";
import { useRunStream } from "../../api/stream";
import { navigate, RUN_TABS, runHash } from "../../app/router";
import { useSessionContext } from "../../app/session-context";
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
  const queued = run?.phase === "queued";
  const journalRunId = queued ? null : runId;
  const { can } = useSessionContext();
  const client = useQueryClient();
  const [hintOpen, setHintOpen] = useState(false);
  const [hint, setHint] = useState("");
  const [actionError, setActionError] = useState<string | null>(null);
  const action = useMutation({
    mutationFn: async (kind: "cancel" | "resume" | "hint") => {
      if (kind === "cancel") return api.cancelRun(runId);
      if (kind === "resume") return api.resumeRun(runId);
      return api.injectHint(runId, hint);
    },
    onSuccess: async () => {
      setHintOpen(false);
      setHint("");
      setActionError(null);
      await client.invalidateQueries({ queryKey: ["run", runId] });
      await client.invalidateQueries({ queryKey: ["state", runId] });
    },
    onError: (error) => setActionError(error instanceof ApiError ? `${error.code ?? error.status}: ${error.message}` : String(error)),
  });
  const graph = useGraph(journalRunId, live);
  const verdict = useVerdict(journalRunId);
  const board = useBoard(journalRunId, live && tab === "board");
  const chain = useChain(journalRunId);
  const artifacts = useArtifacts(journalRunId, live);
  const stream = useRunStream(tab === "timeline" ? journalRunId : null);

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
          {run && live && (
            <button
              className="btn"
              title={can("hints:write") ? undefined : "需要 operator 角色"}
              onClick={() => setHintOpen((value) => !value)}
              disabled={action.isPending || !can("hints:write")}
            >
              注入提示
            </button>
          )}
          {run && live && (
            <button
              className="btn danger"
              title={can("runs:write") ? undefined : "需要 operator 角色"}
              onClick={() => confirm(`取消 Run ${runId}？`) && action.mutate("cancel")}
              disabled={action.isPending || !can("runs:write")}
            >
              {action.isPending ? "处理中…" : "取消"}
            </button>
          )}
          {run && !live && (
            <button
              className="btn"
              title={can("runs:write") ? undefined : "需要 operator 角色"}
              onClick={() => action.mutate("resume")}
              disabled={action.isPending || !can("runs:write")}
            >
              恢复
            </button>
          )}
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

      {queued && (
        <Panel title="排队中">
          <p className="muted-note">请求已持久化在 workbench run-index，等待全局 session 容量。journal 尚未创建，图谱、证据和链校验会在启动后出现。</p>
        </Panel>
      )}

      {hintOpen && (
        <Panel title="注入操作员提示">
          <form
            className="form-grid"
            onSubmit={(event) => {
              event.preventDefault();
              action.mutate("hint");
            }}
          >
            <label className="wide">
              提示内容
              <textarea className="input" rows={4} value={hint} onChange={(event) => setHint(event.target.value)} required />
            </label>
            <div className="row">
              <button className="btn primary" type="submit" disabled={action.isPending || !hint.trim()}>发送</button>
              <button className="btn ghost" type="button" onClick={() => setHintOpen(false)}>取消</button>
            </div>
          </form>
        </Panel>
      )}
      {actionError && <ErrorBox error={actionError} />}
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

      {!queued && tab === "graph" && (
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

      {!queued && tab === "board" && (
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

      {!queued && tab === "evidence" && (
        <EvidenceView
          runId={runId}
          artifacts={artifacts.data ?? []}
          chain={chain.data}
          onVerify={() => void chain.refetch()}
          verifying={chain.isFetching}
        />
      )}

      {!queued && tab === "timeline" && <TimelineView stream={stream} />}

      {!queued && tab === "report" && <ReportView runId={runId} />}
    </div>
  );
}
