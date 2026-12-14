import { useState } from "react";
import { useAudit, useCapacity, useHealth, useSession } from "../../api/queries";
import { getToken, setToken } from "../../api/client";
import { Badge, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { formatDateTime } from "../../components/format";

export function SettingsPage() {
  const health = useHealth();
  const session = useSession();
  const capacity = useCapacity();
  const audit = useAudit(100);
  const [token, setTokenInput] = useState(getToken());
  const [saved, setSaved] = useState(false);

  const save = () => {
    setToken(token.trim());
    setSaved(true);
    window.setTimeout(() => setSaved(false), 1500);
    void health.refetch();
  };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>设置与服务状态</h1>
          <p>控制面模式、写认证、默认库与操作员审计</p>
        </div>
      </div>

      {health.error && <ErrorBox error={health.error} />}

      <div className="grid-2">
        <Panel title="服务">
          {health.isLoading ? (
            <Skeleton lines={4} />
          ) : health.data ? (
            <dl className="kv">
              <dt>模式</dt>
              <dd>
                <Badge
                  tone={health.data.write_auth ? "accent" : "info"}
                  label={health.data.mode}
                />
              </dd>
              <dt>版本</dt>
              <dd className="mono">
                saas {health.data.version} · core {health.data.core_version ?? "—"}
              </dd>
              <dt>schema</dt>
              <dd className="mono">{health.data.schema}</dd>
              <dt>数据库</dt>
              <dd className="mono wrap">{health.data.db}</dd>
              <dt>写者租约</dt>
              <dd>
                {health.data.lease.held ? (
                  <Badge tone="ok" label="held" />
                ) : (
                  <Badge tone="warn" label="not held" />
                )}
              </dd>
              <dt>服务时间</dt>
              <dd className="mono">{formatDateTime(health.data.time)}</dd>
            </dl>
          ) : null}
        </Panel>

        <Panel title="写认证令牌" hint="仅保存在本浏览器 localStorage">
          {session.data?.write_auth ? (
            <div className="stack">
              <div className="callout">
                服务端已配置 <code>HARNESS_SAAS_TOKEN</code>。写操作需要
                <code>Authorization: Bearer &lt;token&gt;</code>；读操作不需要。
              </div>
              <label className="field">
                写令牌
                <input
                  className="input mono"
                  type="password"
                  value={token}
                  onChange={(event) => setTokenInput(event.target.value)}
                  placeholder="粘贴操作员写令牌"
                />
              </label>
              <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
                <button className="btn primary" type="button" onClick={save}>
                  保存令牌
                </button>
                <button
                  className="btn ghost"
                  type="button"
                  onClick={() => {
                    setTokenInput("");
                    setToken("");
                  }}
                >
                  清除
                </button>
                {saved && <span className="faint">已保存</span>}
              </div>
            </div>
          ) : (
            <div className="callout good">
              本地模式：未配置写令牌，写操作直接允许。该模式只应绑定 127.0.0.1 使用。
              <div className="faint" style={{ marginTop: 6 }}>
                设置 <code>HARNESS_SAAS_TOKEN=...</code> 后重启即可要求 Bearer 认证。
              </div>
            </div>
          )}
        </Panel>
      </div>

      <Panel title="容量与并发">
        {capacity.data ? (
          <div className="grid-4">
            <div className="stat">
              <div className="label">Session 上限</div>
              <div className="value">{capacity.data.max_sessions}</div>
            </div>
            <div className="stat">
              <div className="label">并发 Run 上限</div>
              <div className="value">{capacity.data.max_runs}</div>
            </div>
            <div className="stat">
              <div className="label">活跃</div>
              <div className="value">{capacity.data.active}</div>
            </div>
            <div className="stat">
              <div className="label">排队 / 队列上限</div>
              <div className="value">
                {capacity.data.queued}/{capacity.data.max_queued}
              </div>
            </div>
          </div>
        ) : (
          <Skeleton lines={2} />
        )}
      </Panel>

      <Panel title="操作员审计" hint="独立哈希链，记录每次写动作" flush>
        {audit.isLoading ? (
          <Skeleton lines={4} />
        ) : audit.error ? (
          <ErrorBox error={audit.error} onRetry={() => void audit.refetch()} />
        ) : (audit.data ?? []).length === 0 ? (
          <div className="empty">尚无审计记录。</div>
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>seq</th>
                  <th>时间</th>
                  <th>actor</th>
                  <th>action</th>
                  <th>target</th>
                  <th>结果</th>
                  <th>detail</th>
                </tr>
              </thead>
              <tbody>
                {(audit.data ?? [])
                  .slice()
                  .reverse()
                  .map((entry) => (
                    <tr key={entry.seq}>
                      <td className="mono faint">{entry.seq}</td>
                      <td className="mono faint">{formatDateTime(entry.at)}</td>
                      <td className="mono">{entry.actor}</td>
                      <td className="mono">{entry.action}</td>
                      <td className="mono">{entry.target}</td>
                      <td>
                        <Badge
                          value={entry.outcome === "failed" ? "failed" : "succeeded"}
                          label={entry.outcome}
                        />
                      </td>
                      <td className="muted wrap">{entry.detail || "—"}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}
