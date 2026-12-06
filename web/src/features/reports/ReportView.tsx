import { useState } from "react";
import { api } from "../../api/client";
import { useReport } from "../../api/queries";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";

export function ReportView({ runId }: { runId: string }) {
  const [format, setFormat] = useState<"md" | "json">("md");
  const query = useReport(runId, format);

  return (
    <div className="stack">
      <div className="toolbar">
        <button className="chip-toggle" aria-pressed={format === "md"} onClick={() => setFormat("md")}>
          Markdown
        </button>
        <button className="chip-toggle" aria-pressed={format === "json"} onClick={() => setFormat("json")}>
          JSON
        </button>
        <span className="grow" />
        <a className="btn" href={api.reportURL(runId, format)}>
          下载报告
        </a>
      </div>
      <Panel title="行动报告" flush>
        {query.isLoading ? (
          <Skeleton lines={10} />
        ) : query.error ? (
          <div style={{ padding: 16 }}>
            <ErrorBox error={query.error} onRetry={() => void query.refetch()} />
          </div>
        ) : (
          <pre className="report">{query.data}</pre>
        )}
      </Panel>
    </div>
  );
}
