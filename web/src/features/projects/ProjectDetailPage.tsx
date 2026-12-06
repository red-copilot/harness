import { useV6Auth } from "../../app/v6-auth-context";
import { navigate, PROJECT_TABS, projectHash, type ProjectTab } from "../../app/router";
import { V6ApiError } from "../../api/v6-client";
import { useV6Events, useV6Facts, useV6Graph, useV6Hints, useV6Intents, useV6Project } from "../../api/v6-queries";
import { Badge, ErrorBox, Panel, Skeleton, Tabs } from "../../components/ui";
import { ProjectEventsTab } from "./ProjectEventsTab";
import { ProjectFactsTab } from "./ProjectFactsTab";
import { ProjectGraphTab } from "./ProjectGraphTab";
import { ProjectIntentsTab } from "./ProjectIntentsTab";
import { ProjectOverviewTab } from "./ProjectOverviewTab";
import { ProjectVerifyExportTab } from "./ProjectVerifyExportTab";
import { V6TokenPanel } from "./V6TokenPanel";

const TAB_LABELS: Record<ProjectTab, string> = {
  overview: "概览",
  facts: "事实",
  intents: "意图",
  graph: "图谱",
  events: "事件",
  "verify-export": "校验 / 导出",
};

function needsToken(error: unknown): boolean {
  return error instanceof V6ApiError && (error.status === 401 || error.status === 403);
}

export function ProjectDetailPage({
  projectId,
  tab,
  query,
}: {
  projectId: string;
  tab: ProjectTab;
  query: Record<string, string>;
}) {
  const { configured } = useV6Auth();
  const projectQuery = useV6Project(projectId);
  const facts = useV6Facts(projectId);
  const intents = useV6Intents(projectId);
  const hints = useV6Hints(projectId, tab === "overview");
  const graph = useV6Graph(projectId, tab === "graph");
  const events = useV6Events(projectId, tab === "events");
  const project = projectQuery.data;

  const refresh = () => {
    void projectQuery.refetch();
    void facts.refetch();
    void intents.refetch();
    if (tab === "overview") void hints.refetch();
    if (tab === "graph") void graph.refetch();
    if (tab === "events") void events.refetch();
  };

  return (
    <div className="stack">
      <div className="run-head">
        <div className="crumbs"><a href="#/projects">项目</a> / {projectId}</div>
        <div className="run-title">
          {project ? <Badge value={project.status} /> : <span className="badge">loading</span>}
          <h1>{projectId}</h1>
          {project && <span className="mono-id">{project.pack.id}@{project.pack.version} · 修订 {project.revision}</span>}
          <span className="grow" style={{ flex: 1 }} />
          <button className="btn" onClick={refresh} disabled={!configured || projectQuery.isFetching}>
            刷新
          </button>
        </div>
        {project && (
          <div className="run-meta">
            <span>目标 <b className="mono-id">{project.target.id}</b></span>
            <span>起点 <b className="mono-id">{project.origin_fact_id}</b></span>
            <span>目标条件 <b className="mono-id">{project.goal_fact_id}</b></span>
            <span>重开 <b className="mono-id">{project.reopen_count}</b></span>
          </div>
        )}
      </div>

      {!configured && <V6TokenPanel />}
      {configured && projectQuery.error && (
        <>
          <ErrorBox error={projectQuery.error} onRetry={() => void projectQuery.refetch()} />
          {needsToken(projectQuery.error) && <V6TokenPanel compact />}
        </>
      )}
      {configured && projectQuery.isLoading && <Skeleton lines={7} />}

      {project && (
        <>
          <Tabs
            tabs={PROJECT_TABS.map((id) => ({ id, label: TAB_LABELS[id] }))}
            active={tab}
            onChange={(id) => navigate(projectHash(projectId, id as ProjectTab))}
          />

          {(facts.error || intents.error) && tab !== "graph" && tab !== "events" && (
            <ErrorBox
              error={facts.error ?? intents.error}
              onRetry={() => {
                void facts.refetch();
                void intents.refetch();
              }}
            />
          )}

          {tab === "overview" && (
            hints.error && tab === "overview"
              ? <ErrorBox error={hints.error} onRetry={() => void hints.refetch()} />
              : <ProjectOverviewTab
                  project={project}
                  facts={facts.data ?? []}
                  intents={intents.data ?? []}
                  hints={hints.data ?? []}
                />
          )}

          {tab === "facts" && (
            facts.isLoading ? <Skeleton lines={6} /> : facts.data
              ? <ProjectFactsTab facts={facts.data} />
              : <Panel title="事实"><Skeleton lines={4} /></Panel>
          )}

          {tab === "intents" && (
            intents.isLoading ? <Skeleton lines={6} /> : intents.data
              ? <ProjectIntentsTab intents={intents.data} />
              : <Panel title="意图"><Skeleton lines={4} /></Panel>
          )}

          {tab === "graph" && (
            graph.error ? <ErrorBox error={graph.error} onRetry={() => void graph.refetch()} />
              : graph.isLoading || !graph.data ? <Skeleton lines={7} />
                : (
                  <ProjectGraphTab
                    graph={graph.data}
                    selectedId={query.node}
                    onSelect={(id) => {
                      const next = { ...query };
                      if (id) next.node = id;
                      else delete next.node;
                      navigate(projectHash(projectId, "graph", next));
                    }}
                  />
                )
          )}

          {tab === "events" && (
            events.error ? <ErrorBox error={events.error} onRetry={() => void events.refetch()} />
              : events.isLoading || !events.data ? <Skeleton lines={7} />
                : <ProjectEventsTab
                    events={events.data.events}
                    headHash={events.data.events.at(-1)?.hash ?? ""}
                    revision={project.revision}
                  />
          )}

          {tab === "verify-export" && <ProjectVerifyExportTab project={project} />}
        </>
      )}
    </div>
  );
}
