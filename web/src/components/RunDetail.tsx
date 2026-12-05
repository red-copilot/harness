import { useCallback, useEffect, useState } from "react";
import type { RunSummary, Verdict } from "../types";
import { getRun, getVerdict } from "../api";
import { Badge } from "./Badge";
import { GraphPanel } from "./GraphPanel";
import { EventPanel } from "./EventPanel";
import { LogPanel } from "./LogPanel";

type Tab = "graph" | "events" | "logs";

interface RunDetailProps {
  runID: string;
}

export function RunDetail({ runID }: RunDetailProps) {
  const [run, setRun] = useState<RunSummary | null>(null);
  const [verdict, setVerdict] = useState<Verdict | null>(null);
  const [tab, setTab] = useState<Tab>("graph");
  const [error, setError] = useState<string | null>(null);
  const [refreshToken, setRefreshToken] = useState(0);

  const refresh = useCallback(() => setRefreshToken((value) => value + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([
      getRun(runID, controller.signal),
      getVerdict(runID, controller.signal),
    ])
      .then(([detail, decision]) => {
        setRun(detail);
        setVerdict(decision);
        setError(null);
      })
      .catch((err: unknown) => {
        if ((err as Error).name !== "AbortError") {
          setError((err as Error).message);
        }
      });
    return () => controller.abort();
  }, [runID, refreshToken]);

  if (error) return <div className="error-banner">{error}</div>;
  if (!run) return <div className="empty">Loading run…</div>;

  return (
    <>
      <h2>{run.run_id}</h2>
      <div className="subtitle">
        <Badge value={run.phase} />
        {run.outcome && <Badge value={run.outcome} />}
        {run.task_id && <span> task {run.task_id}</span>}
        {run.target_id && <span> · target {run.target_id}</span>}
        {run.error && <div className="error-banner">{run.error}</div>}
      </div>

      {verdict && (
        <div className="subtitle">
          verdict: <Badge value={verdict.success ? "succeeded" : "failed"} />
          <span> authority {verdict.authority}</span>
          {verdict.message && <span> · {verdict.message}</span>}
        </div>
      )}

      <div className="stats">
        <Stat label="Goals" value={`${run.goals_met}/${run.goals_total}`} />
        <Stat label="Nodes" value={run.nodes} />
        <Stat label="Intents" value={run.intents} />
        <Stat label="Attempts" value={run.attempts} />
        <Stat label="Claims" value={run.claims} />
      </div>

      <div className="tabs">
        <button
          className={tab === "graph" ? "active" : ""}
          onClick={() => setTab("graph")}
        >
          Graph
        </button>
        <button
          className={tab === "events" ? "active" : ""}
          onClick={() => setTab("events")}
        >
          Events
        </button>
        <button
          className={tab === "logs" ? "active" : ""}
          onClick={() => setTab("logs")}
        >
          Logs
        </button>
        <button className="ghost" onClick={refresh}>
          Refresh
        </button>
      </div>

      {tab === "graph" && (
        <GraphPanel runID={runID} refreshToken={refreshToken} />
      )}
      {tab === "events" && <EventPanel runID={runID} />}
      {tab === "logs" && <LogPanel runID={runID} />}
    </>
  );
}

function Stat({ label, value }: { label: string; value: string | number }) {
  return (
    <div className="stat">
      <div className="label">{label}</div>
      <div className="value">{value}</div>
    </div>
  );
}
