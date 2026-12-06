import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useV6Auth } from "../../app/v6-auth-context";
import type { V6Project, V6VerifyResult } from "../../api/v6-types";
import { Badge, ErrorBox, Panel } from "../../components/ui";

type ExportFormat = "yaml" | "json" | "timeline";

const LABELS: Record<ExportFormat, string> = {
  json: "下载 JSON",
  yaml: "下载 YAML",
  timeline: "下载时间线",
};

export function ProjectVerifyExportTab({ project }: { project: V6Project }) {
  const { client } = useV6Auth();
  const [verified, setVerified] = useState<V6VerifyResult | null>(null);
  const [preview, setPreview] = useState<{ format: ExportFormat; content: string } | null>(null);
  const verify = useMutation({
    mutationFn: () => client.verify(project.id),
    onSuccess: setVerified,
  });
  const exportProject = useMutation({
    mutationFn: (format: ExportFormat) => client.exportProject(project.id, format),
    onSuccess: (result, format) => {
      setPreview({ format, content: result.content });
      const extension = format === "yaml" ? "yaml" : "json";
      const blob = new Blob([result.content], { type: result.contentType || "application/octet-stream" });
      const href = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = href;
      anchor.download = `${project.id}-${format}.${extension}`;
      anchor.click();
      URL.revokeObjectURL(href);
    },
  });

  return (
    <div className="stack">
      <div className="split">
        <Panel title="链与投影校验">
          <div className="stack">
            <p className="muted-note">
              校验会重放项目事件链并比对在线投影。失败时返回 <code>chain_invalid</code>，不得继续信任该投影。
            </p>
            <div className="row">
              <button className="btn primary" onClick={() => verify.mutate()} disabled={verify.isPending}>
                {verify.isPending ? "校验中…" : "执行 verify"}
              </button>
              {verified && <Badge value={verified.valid ? "valid" : "invalid"} label={verified.valid ? "链有效" : "链无效"} />}
            </div>
            {verified && (
              <dl className="kv">
                <dt>Head seq</dt><dd>{verified.head_seq}</dd>
                <dt>Head hash</dt><dd>{verified.head_hash}</dd>
                <dt>Revision</dt><dd>{verified.revision}</dd>
              </dl>
            )}
            {verify.error && <ErrorBox error={verify.error} onRetry={() => verify.mutate()} />}
          </div>
        </Panel>

        <Panel title="导出">
          <div className="stack">
            <p className="muted-note">
              导出通过带 bearer 令牌的 <code>/v1</code> 请求获取，不使用可猜测的下载 URL，也不把令牌放入链接。
            </p>
            <div className="row">
              {(Object.keys(LABELS) as ExportFormat[]).map((format) => (
                <button
                  className="btn"
                  key={format}
                  onClick={() => exportProject.mutate(format)}
                  disabled={exportProject.isPending}
                >
                  {exportProject.isPending && exportProject.variables === format ? "导出中…" : LABELS[format]}
                </button>
              ))}
            </div>
            {exportProject.error && <ErrorBox error={exportProject.error} />}
          </div>
        </Panel>
      </div>

      {preview && (
        <Panel title={`${preview.format} 导出预览`} flush>
          <pre className="report">{preview.content}</pre>
        </Panel>
      )}
    </div>
  );
}
