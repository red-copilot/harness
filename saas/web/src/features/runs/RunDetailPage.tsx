import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, postJson } from "../../api/client";
import {
  useArtifacts,
  useBoard,
  useChain,
  useRun,
  useRunGraph,
} from "../../api/queries";
import { navigate, RUN_TABS, type RunTab } from "../../app/router";
import { PhaseRail } from "../../components/PhaseRail";
import { Badge, ErrorBox, Panel, Skeleton, Tabs } from "../../components/ui";
import { formatDateTime, formatDuration, shortId } from "../../components/format";
import { BoardView } from "../board/BoardView";
import { EvidenceView } from "../evidence/EvidenceView";
import { GraphView } from "../graph/GraphView";
import { ReportView } from "../reports/ReportView";
import { TimelineView } from "../timeline/TimelineView";
import { OverviewTab } from "./OverviewTab";

const TAB_LABELS: Record<RunTab, string> = {
  overview: "概览",
  graph: "图谱",
  board: "板面",
  evidence: "证据",
  timeline: "时间线",
  report: "报告",
};

export function RunDetailPage({
  runId,
  tab,
  query,
}: {
  runId: string;
  tab: RunTab;
  query: Record<string, string>;
}) {
  const client = useQueryClient();
  const runQuery = useRun(runId);
  const run = runQuery.data;
  const live = Boolean(run && run.live);
  const graph = useRunGraph(runId, live);
  const board = useBoard(runId, tab === "board");
  const artifacts = useArtifacts(runId, live);
  const chain = useChain(runId, live);
  const [hintOpen, setHintOpen] = useState(false);
  const [hint, setHint] = useState("");
  const [actionError, setActionError] = useState<string | null>(null);

  const action = useMutation({
    mutationFn: async (kind: "cancel" | "resume" | "hint") => {
      if (kind === "cancel") return postJson(`/api/runs/${runId}/cancel`, {});
      if (kind === "resume") return postJson(`/api/runs/${runId}/resume`, {});
      return postJson(`/api/runs/${runId}/hint`, { text: hint });
    },
    onSuccess: async () => {
      setHintOpen(false);
      setHint("");
      setActionError(null);
      await client.invalidateQueries({ queryKey: ["run", runId] });
      await client.invalidateQueries({ queryKey: ["runs"] });
    },
    onError: (error) => {
      setActionError(
        error instanceof ApiError
          ? `${error.code}: ${error.message}`
          : String(error),
      );
    },
  });

  const onSelectNode = (nodeId: string | null) => {
    const nextQuery = { ...query };
    if (nodeId) nextQuery.node = nodeId;
    else delete nextQuery.node;
    navigate(`/runs/${runId}/graph`, nextQuery);
  };

  return (
    <div className="stack">
      <div className="run-head">
        <div className="crumbs">
          <a href="#/runs">行动</a> / <span className="mono">{runId}</span>
        </div>
        <div className="run-title">
          <h1>{run?.task_id || runId}</h1>
          {run && <Badge value={run.phase} label={run.phase} />}
          {run?.outcome && <Badge value={run.outcome} label={run.outcome} />}
          <span style={{ flex: 1 }} />
          {live && (
            <>
              <button
                className="btn"
                type="button"
                onClick={() => setHintOpen((value) => !value)}
                disabled={action.isPending}
              >
                注入提示
              </button>
              <button
                className="btn danger"
                type="button"
                onClick={() => {
                  if (window.confirm(`取消 Run ${runId}？`)) action.mutate("cancel");
                }}
                disabled={action.isPending}
              >
                {action.isPending ? "处理中…" : "取消"}
              </button>
            </>
          )}
          {run && !live && run.created && (
            <button
              className="btn"
              type="button"
              onClick={() => action.mutate("resume")}
              disabled={action.isPending || run.outcome === "cancelled"}
              title="仅未终止/中断的 Run 可按持久化 manifest 恢复"
            >
              恢复
            </button>
          )}
          <button
            className="btn"
            type="button"
            onClick={() => void runQuery.refetch()}
            disabled={runQuery.isFetching}
          >
            刷新
          </button>
        </div>
        {run && (
          <>
            <div className="run-meta muted" style={{ display: "flex", gap: 16, flexWrap: "wrap" }}>
              <span>
                目标 <b className="mono">{run.target_name || run.target_id || "—"}</b>
              </span>
              <span>
                预设 <b className="mono">{run.preset_id || "—"}</b>
              </span>
              <span>
                创建 <b className="mono">{formatDateTime(run.created_at)}</b>
              </span>
              <span>
                耗时{" "}
                <b className="mono">
                  {formatDuration(run.started_at || run.created_at, run.finished_at)}
                </b>
              </span>
              <span>
                Claims <b className="mono">{run.claims ?? 0}</b>
              </span>
              <span>
                Intent <b className="mono">{run.intents ?? 0}</b>
              </span>
              <span>
                证据 <b className="mono">{run.artifacts ?? 0}</b>
              </span>
            </div>
            <PhaseRail phase={run.phase} outcome={run.outcome} />
          </>
        )}
      </div>

      {hintOpen && (
        <Panel title="注入操作员提示" hint="写入 run/<hint_file>，下一轮进入模型上下文">
          <form
            className="stack"
            onSubmit={(event) => {
              event.preventDefault();
              action.mutate("hint");
            }}
          >
            <textarea
              className="textarea"
              rows={4}
              value={hint}
              onChange={(event) => setHint(event.target.value)}
              placeholder="操作员提示内容（按不可信数据围栏回传给 planner）"
              required
            />
            <div style={{ display: "flex", gap: 8 }}>
              <button
                className="btn primary"
                type="submit"
                disabled={action.isPending || !hint.trim()}
              >
                发送
              </button>
              <button
                className="btn ghost"
                type="button"
                onClick={() => setHintOpen(false)}
              >
                取消
              </button>
            </div>
          </form>
        </Panel>
      )}
      {actionError && <ErrorBox error={actionError} />}
      {runQuery.error && (
        <ErrorBox error={runQuery.error} onRetry={() => void runQuery.refetch()} />
      )}
      {runQuery.isLoading && <Skeleton lines={6} />}

      {run && !run.created && (
        <div className="callout warn">
          Run <span className="mono">{shortId(runId, 24)}</span> 仍在队列中，journal
          尚未创建。
        </div>
      )}

      <Tabs
        tabs={RUN_TABS.map((id) => ({ id, label: TAB_LABELS[id] }))}
        active={tab}
        onChange={(id) => navigate(`/runs/${runId}/${id}`, query)}
      />

      {run && tab === "overview" && <OverviewTab run={run} runId={runId} />}

      {tab === "graph" && (
        <Panel title="探索图">
          {graph.isLoading ? (
            <Skeleton lines={6} />
          ) : graph.error ? (
            <ErrorBox error={graph.error} onRetry={() => void graph.refetch()} />
          ) : graph.data ? (
            <GraphView
              key={runId}
              graph={graph.data}
              selectedId={query.node}
              onSelect={onSelectNode}
            />
          ) : null}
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
          loading={artifacts.isLoading}
          error={artifacts.error}
          onRetry={() => void artifacts.refetch()}
          onVerify={() => void chain.refetch()}
          verifying={chain.isFetching}
        />
      )}

      {tab === "timeline" && <TimelineView runId={runId} live={live} />}

      {tab === "report" && <ReportView runId={runId} />}
    </div>
  );
}
