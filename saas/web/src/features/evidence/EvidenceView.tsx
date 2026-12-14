import { useState } from "react";
import type { Artifact, ChainStatus } from "../../api/types";
import { Badge, EmptyState, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { formatBytes, formatDateTime, shortId } from "../../components/format";

export function EvidenceView({
  runId,
  artifacts,
  chain,
  loading,
  error,
  onRetry,
  onVerify,
  verifying,
}: {
  runId: string;
  artifacts: Artifact[];
  chain?: ChainStatus;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onVerify: () => void;
  verifying: boolean;
}) {
  const [inline, setInline] = useState<string | null>(null);

  return (
    <div className="stack">
      <Panel
        title="审计链校验"
        actions={
          <button
            className="btn sm"
            type="button"
            onClick={onVerify}
            disabled={verifying}
          >
            {verifying ? "校验中…" : "重新校验"}
          </button>
        }
      >
        {chain ? (
          <dl className="kv">
            <dt>状态</dt>
            <dd>
              {chain.ok ? (
                <Badge tone="ok" label="verified" />
              ) : (
                <Badge tone="bad" label="invalid" />
              )}
            </dd>
            <dt>head</dt>
            <dd className="mono wrap">
              seq {chain.head_seq} · {shortId(chain.head_hash, 36)}
            </dd>
            <dt>records</dt>
            <dd className="mono">{chain.records}</dd>
            <dt>manifest digest</dt>
            <dd className="mono wrap">{chain.manifest_digest}</dd>
            <dt>verified_at</dt>
            <dd className="mono">{formatDateTime(chain.verified_at)}</dd>
            {chain.error && (
              <>
                <dt>错误</dt>
                <dd style={{ color: "var(--crimson)" }} className="wrap">
                  {chain.error}
                </dd>
              </>
            )}
          </dl>
        ) : (
          <Skeleton lines={3} />
        )}
      </Panel>

      <Panel title="Artifacts" hint={`${artifacts.length} 个已归档证据`} flush>
        {loading ? (
          <Skeleton lines={4} />
        ) : error ? (
          <ErrorBox error={error} onRetry={onRetry} />
        ) : artifacts.length === 0 ? (
          <EmptyState title="尚无归档证据">
            证据由 Attempt 报告中的 workspace 相对路径归档；文本先脱敏再哈希，二进制命中已知
            secret 会被拒绝。
          </EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>名称</th>
                  <th>媒体类型</th>
                  <th>大小</th>
                  <th>SHA-256</th>
                  <th>时间</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {artifacts.map((artifact) => {
                  const url = `/api/runs/${runId}/artifacts/${artifact.id}/content`;
                  return (
                    <tr key={`${artifact.id}-${artifact.attempt_id}-${artifact.name}`}>
                      <td className="wrap">{artifact.name}</td>
                      <td className="mono faint">{artifact.media_type}</td>
                      <td className="mono">{formatBytes(artifact.size)}</td>
                      <td className="mono faint" title={artifact.sha256}>
                        {shortId(artifact.sha256, 20)}
                      </td>
                      <td className="mono faint">{formatDateTime(artifact.created_at)}</td>
                      <td>
                        <div style={{ display: "flex", gap: 6 }}>
                          <button
                            className="btn sm"
                            type="button"
                            onClick={() =>
                              setInline(inline === artifact.id ? null : artifact.id)
                            }
                          >
                            {inline === artifact.id ? "收起" : "预览"}
                          </button>
                          <a className="btn sm ghost" href={url} download={artifact.name}>
                            下载
                          </a>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      {inline && (
        <Panel title="证据内容" hint="inline">
          {artifacts
            .filter((artifact) => artifact.id === inline)
            .map((artifact) => {
              const url = `/api/runs/${runId}/artifacts/${artifact.id}/content?inline=1`;
              const previewable =
                artifact.media_type.startsWith("text/") ||
                artifact.media_type === "application/json";
              return (
                <div key={artifact.id} className="stack">
                  <div className="mono faint">
                    {artifact.name} · {artifact.media_type} · {formatBytes(artifact.size)}
                  </div>
                  {previewable ? (
                    <iframe
                      title={artifact.name}
                      src={url}
                      sandbox=""
                      style={{
                        width: "100%",
                        height: 320,
                        border: "1px solid var(--line)",
                        background: "var(--bg)",
                      }}
                    />
                  ) : (
                    <div className="callout">
                      非文本证据不内联渲染（保持 <code>application/octet-stream</code> 下载与
                      <code>Content-Security-Policy: sandbox</code>）。
                    </div>
                  )}
                  <div className="mono faint wrap">sha256: {artifact.sha256}</div>
                </div>
              );
            })}
        </Panel>
      )}
    </div>
  );
}
