import { api } from "../../api/client";
import type { Artifact, ChainStatus } from "../../api/types";
import { formatBytes, formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, Panel } from "../../components/ui";

export function EvidenceView({
  runId,
  artifacts,
  chain,
  onVerify,
  verifying,
}: {
  runId: string;
  artifacts: Artifact[];
  chain?: ChainStatus;
  onVerify: () => void;
  verifying: boolean;
}) {
  return (
    <div className="stack">
      <Panel
        title="审计链"
        actions={
          <button className="btn" onClick={onVerify} disabled={verifying}>
            {verifying ? "校验中…" : "重新校验"}
          </button>
        }
      >
        {chain ? (
          <div className="row" style={{ gap: 16 }}>
            <Badge value={chain.ok ? "ok" : "error"} label={chain.ok ? "链校验通过" : "链校验失败"} />
            <span className="mono-id">head_seq={chain.head_seq}</span>
            <span className="mono-id">{shortId(chain.head_hash ?? "", 18)}</span>
            <span className="mono-id">{chain.records} 条记录</span>
            {chain.error && <span style={{ color: "var(--bad)" }}>{chain.error}</span>}
          </div>
        ) : (
          <span style={{ color: "var(--muted)" }}>尚未校验。</span>
        )}
      </Panel>

      <Panel title={`证据（${artifacts.length}）`} flush>
        {artifacts.length === 0 ? (
          <EmptyState title="尚无证据" hint="Finding 与 negative claim 必须绑定归档 evidence。" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>名称</th>
                  <th>媒体类型</th>
                  <th>大小</th>
                  <th>SHA-256</th>
                  <th>Redacted</th>
                  <th>创建</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {artifacts.map((artifact) => (
                  <tr key={`${artifact.id}-${artifact.attempt_id}-${artifact.name}`}>
                    <td className="wrap">{artifact.name}</td>
                    <td className="mono-id">{artifact.media_type || "—"}</td>
                    <td className="mono-id">{formatBytes(artifact.size)}</td>
                    <td className="mono-id" title={artifact.sha256}>
                      {shortId(artifact.sha256, 16)}
                    </td>
                    <td>{artifact.redacted ? <Badge value="true" label="已脱敏" /> : "—"}</td>
                    <td className="mono-id">{formatDateTime(artifact.created_at)}</td>
                    <td>
                      <div className="row" style={{ gap: 8 }}>
                        <a className="btn ghost" href={api.artifactContentURL(runId, artifact.id, true)} target="_blank" rel="noreferrer">
                          预览
                        </a>
                        <a className="btn ghost" href={api.artifactContentURL(runId, artifact.id)}>
                          下载
                        </a>
                      </div>
                    </td>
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
