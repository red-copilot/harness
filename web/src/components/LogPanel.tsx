import { useEffect, useState } from "react";
import type { LogRecord } from "../types";
import { getLogs } from "../api";

interface LogPanelProps {
  runID: string;
}

// LogPanel shows the raw session transcript. It is intentionally untruncated:
// the store keeps logs append-only and bounded per record, so the browser can
// scroll rather than guess.
export function LogPanel({ runID }: LogPanelProps) {
  const [logs, setLogs] = useState<LogRecord[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLogs([]);
    getLogs(runID, 0, controller.signal)
      .then((data) => {
        setLogs(data);
        setError(null);
      })
      .catch((err: unknown) => {
        if ((err as Error).name !== "AbortError") {
          setError((err as Error).message);
        }
      });
    return () => controller.abort();
  }, [runID]);

  if (error) return <div className="error-banner">{error}</div>;
  if (logs.length === 0) {
    return <div className="empty">No logs recorded.</div>;
  }

  return (
    <pre className="panel log">
      {logs
        .map((record) => `${record.time} [${record.session_id}] ${record.text}`)
        .join("\n")}
    </pre>
  );
}
