import type { V6Fact, V6Hint, V6Intent, V6Project } from "../../api/v6-types";
import { formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, Panel, StatTile } from "../../components/ui";
import { ProjectActions } from "./ProjectActions";

export function ProjectOverviewTab({
  project,
  facts,
  intents,
  hints,
}: {
  project: V6Project;
  facts: V6Fact[];
  intents: V6Intent[];
  hints: V6Hint[];
}) {
  const open = intents.filter((intent) => intent.state === "open").length;
  const claimed = intents.filter((intent) => intent.state === "claimed").length;
  const origin = facts.find((fact) => fact.id === project.origin_fact_id);
  const goal = facts.find((fact) => fact.id === project.goal_fact_id);

  return (
    <div className="stack">
      <div className="stat-grid">
        <StatTile label="事实" value={facts.length} sub="不可变事实投影" accent="var(--blue)" />
        <StatTile label="开放意图" value={open} sub={`${claimed} 个已领取`} accent="var(--accent)" />
        <StatTile label="提示" value={hints.filter((hint) => hint.state === "active").length} sub="活跃操作员提示" accent="var(--amber)" />
        <StatTile label="重开次数" value={project.reopen_count} sub={`revision ${project.revision}`} />
      </div>

      <div className="split">
        <Panel title="项目投影">
          <dl className="kv project-kv">
            <dt>ID</dt><dd>{project.id}</dd>
            <dt>状态</dt><dd><Badge value={project.status} /></dd>
            <dt>起点</dt><dd>{origin?.description ?? project.origin_fact_id}</dd>
            <dt>目标条件</dt><dd>{goal?.description ?? project.goal_fact_id}</dd>
            <dt>目标</dt><dd>{project.target.id} · {project.target.description}</dd>
            {project.target.metadata !== undefined && (
              <><dt>Metadata</dt><dd><pre>{JSON.stringify(project.target.metadata, null, 2)}</pre></dd></>
            )}
            <dt>Pack</dt><dd>{project.pack.id}@{project.pack.version}</dd>
            <dt>Digest</dt><dd title={project.pack.digest}>{shortId(project.pack.digest, 30)}</dd>
            <dt>创建</dt><dd>{formatDateTime(project.created_at)}</dd>
            <dt>更新</dt><dd>{formatDateTime(project.updated_at)}</dd>
            <dt>完成意图</dt><dd>{project.completion_intent_id ?? "—"}</dd>
          </dl>
        </Panel>
        <Panel title="最近事实">
          {facts.length === 0 ? <EmptyState title="尚无事实" /> : (
            <div className="stack" style={{ gap: 10 }}>
              {facts.slice(-6).reverse().map((fact) => (
                <div key={fact.id} className="project-list-row">
                  <Badge value={fact.kind} />
                  <span className="mono-id">{shortId(fact.id, 18)}</span>
                  <span>{fact.description}</span>
                </div>
              ))}
            </div>
          )}
        </Panel>
      </div>

      <ProjectActions project={project} facts={facts} />
    </div>
  );
}
