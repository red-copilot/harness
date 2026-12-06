import { useV6Auth } from "../../app/v6-auth-context";
import { projectHash } from "../../app/router";
import { useV6Projects } from "../../api/v6-queries";
import { formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { V6TokenPanel } from "./V6TokenPanel";

export function ProjectListPage() {
  const { configured } = useV6Auth();
  const query = useV6Projects();
  const projects = query.data?.projects ?? [];

  return (
    <div className="stack">
      <div className="commandbar">
        <div>
          <h1>项目</h1>
          <div className="muted-note">搜索实例、共享事实与可纠错完成记录</div>
        </div>
        <span className="grow" style={{ flex: 1 }} />
        <a className="btn primary" href="#/projects/new" aria-disabled={!configured}>新建项目</a>
        <button className="btn" onClick={() => void query.refetch()} disabled={!configured || query.isFetching}>
          刷新
        </button>
      </div>

      {!configured ? (
        <V6TokenPanel />
      ) : query.error ? (
        <ErrorBox error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <Panel title={`全部项目（${projects.length}）`} flush>
          {query.isLoading ? (
            <Skeleton lines={7} />
          ) : projects.length === 0 ? (
            <EmptyState
              title="尚无项目"
              hint="创建第一个搜索实例后，事实、意图、事件和校验结果会显示在这里。"
              action={<a className="btn primary" href="#/projects/new">创建项目</a>}
            />
          ) : (
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>项目</th>
                    <th>状态</th>
                    <th>目标</th>
                    <th>Pack</th>
                    <th>Revision</th>
                    <th>重开次数</th>
                    <th>更新</th>
                  </tr>
                </thead>
                <tbody>
                  {projects.map((project) => (
                    <tr key={project.id}>
                      <td>
                        <a className="mono-id" href={projectHash(project.id, "overview")} title={project.id}>
                          {shortId(project.id, 28)}
                        </a>
                      </td>
                      <td><Badge value={project.status} /></td>
                      <td>
                        <span className="mono-id">{project.target.id}</span>
                        <span style={{ color: "var(--faint)" }}> · </span>
                        <span>{project.target.description}</span>
                      </td>
                      <td className="mono-id">{project.pack.id}@{project.pack.version}</td>
                      <td className="mono-id">{project.revision}</td>
                      <td className="mono-id">{project.reopen_count}</td>
                      <td className="mono-id">{formatDateTime(project.updated_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}

      {configured && query.error && (
        <p className="muted-note">
          若错误为 401/403，请在 <a href="#/settings">设置</a> 中更新 v6 令牌。当前 client 只访问同源 <code>/v1</code>，不会把令牌发送给旧 Run API。
        </p>
      )}
    </div>
  );
}
