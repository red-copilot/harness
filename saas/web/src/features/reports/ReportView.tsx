import { useQuery } from "@tanstack/react-query";
import { apiText } from "../../api/client";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";

export function ReportView({ runId }: { runId: string }) {
  const markdown = useQuery({
    queryKey: ["report", runId, "md"],
    queryFn: () => apiText(`/api/runs/${runId}/report?format=md`),
  });
  const json = useQuery({
    queryKey: ["report", runId, "json"],
    queryFn: () => apiText(`/api/runs/${runId}/report?format=json`),
  });

  return (
    <div className="stack">
      <Panel
        title="Markdown 报告"
        actions={
          <a
            className="btn sm"
            href={`/api/runs/${runId}/report?format=md`}
            download={`report-${runId}.md`}
          >
            导出 .md
          </a>
        }
      >
        {markdown.isLoading ? (
          <Skeleton lines={8} />
        ) : markdown.error ? (
          <ErrorBox error={markdown.error} onRetry={() => void markdown.refetch()} />
        ) : (
          <pre className="report-preview">{markdown.data}</pre>
        )}
      </Panel>

      <Panel
        title="JSON 报告"
        actions={
          <a
            className="btn sm"
            href={`/api/runs/${runId}/report?format=json`}
            download={`report-${runId}.json`}
          >
            导出 .json
          </a>
        }
      >
        {json.isLoading ? (
          <Skeleton lines={6} />
        ) : json.error ? (
          <ErrorBox error={json.error} onRetry={() => void json.refetch()} />
        ) : (
          <pre className="report-preview">{pretty(json.data ?? "")}</pre>
        )}
      </Panel>
    </div>
  );
}

function pretty(value: string): string {
  try {
    return JSON.stringify(JSON.parse(value), null, 2);
  } catch {
    return value;
  }
}
