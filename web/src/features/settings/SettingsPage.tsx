import { useAudit, useHealth } from "../../api/queries";
import { useSessionContext } from "../../app/session-context";
import { formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { V6TokenPanel } from "../projects/V6TokenPanel";

export function SettingsPage() {
  const { session, can, logout } = useSessionContext();
  const health = useHealth();
  const audit = useAudit({}, can("audit:read"));
  const entries = audit.data?.pages.flatMap((page) => page.items) ?? [];

  return (
    <div className="stack">
      <div className="commandbar"><h1>设置</h1></div>
      {health.error && <ErrorBox error={health.error} onRetry={() => void health.refetch()} />}
      <div className="split">
        <Panel title="服务">
          {health.isLoading ? <Skeleton lines={5} /> : health.data ? (
            <dl className="kv">
              <dt>模式</dt><dd><Badge value={health.data.mode} /></dd>
              <dt>版本</dt><dd className="mono-id">{health.data.version}</dd>
              <dt>Schema</dt><dd className="mono-id">v{health.data.schema}</dd>
              <dt>数据库</dt><dd className="mono-id wrap">{health.data.db}</dd>
              <dt>租约</dt><dd>{health.data.lease.held ? `pid ${health.data.lease.pid} @ ${health.data.lease.host}` : "未持有"}</dd>
              <dt>时间</dt><dd className="mono-id">{formatDateTime(health.data.time)}</dd>
            </dl>
          ) : <EmptyState title="服务信息不可用" />}
        </Panel>
        <Panel title="当前会话">
          {session ? (
            <dl className="kv">
              <dt>主体</dt><dd className="mono-id">{session.actor}</dd>
              <dt>角色</dt><dd><Badge value={session.role} /></dd>
              <dt>Scopes</dt><dd className="mono-id wrap">{session.scopes.join(", ")}</dd>
              <dt>过期</dt><dd className="mono-id">{session.expires_at ? formatDateTime(session.expires_at) : "进程会话"}</dd>
              <dt>操作</dt><dd><button className="btn ghost danger" onClick={() => void logout()}>退出会话</button></dd>
            </dl>
          ) : <EmptyState title="只读访客" hint="当前控制台没有交互式会话。" />}
        </Panel>
      </div>
      <V6TokenPanel />
      {can("audit:read") && (
        <Panel title="全局操作员审计" flush actions={<button className="btn" onClick={() => void audit.refetch()}>刷新</button>}>
          {audit.isLoading ? <Skeleton lines={6} /> : entries.length === 0 ? <EmptyState title="尚无审计记录" /> : (
            <div className="table-wrap">
              <table>
                <thead><tr><th>Seq</th><th>时间</th><th>Actor</th><th>Action</th><th>Target</th><th>Outcome</th><th>Hash</th></tr></thead>
                <tbody>
                  {entries.map((entry) => (
                    <tr key={entry.seq}>
                      <td className="mono-id">{entry.seq}</td>
                      <td className="mono-id">{formatDateTime(entry.at)}</td>
                      <td>{entry.actor} <span className="muted-note">{entry.role}</span></td>
                      <td className="mono-id">{entry.action}</td>
                      <td className="mono-id wrap">{shortId(entry.target, 20)}</td>
                      <td><Badge value={entry.outcome} /></td>
                      <td className="mono-id" title={entry.hash}>{shortId(entry.hash, 12)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
    </div>
  );
}
