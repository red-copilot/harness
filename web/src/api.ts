import type {
  LogRecord,
  RunEvent,
  RunGraph,
  RunSummary,
  Verdict,
} from "./types";

// The API is mounted at the same origin in production and proxied in dev, so a
// relative base works in both. VITE_API_BASE overrides it for split hosting.
const API_BASE = import.meta.env.VITE_API_BASE ?? "";

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(`${API_BASE}${path}`, { signal });
  if (!response.ok) {
    const body = await response.text();
    throw new Error(`${response.status} ${response.statusText}: ${body}`);
  }
  return (await response.json()) as T;
}

export function listRuns(limit = 50, signal?: AbortSignal) {
  return getJSON<RunSummary[]>(`/api/runs?limit=${limit}`, signal);
}

export function getRun(runID: string, signal?: AbortSignal) {
  return getJSON<RunSummary>(`/api/runs/${encodeURIComponent(runID)}`, signal);
}

export function getGraph(runID: string, signal?: AbortSignal) {
  return getJSON<RunGraph>(
    `/api/runs/${encodeURIComponent(runID)}/graph`,
    signal,
  );
}

export function getEvents(runID: string, after = 0, signal?: AbortSignal) {
  return getJSON<RunEvent[]>(
    `/api/runs/${encodeURIComponent(runID)}/events?after=${after}`,
    signal,
  );
}

export function getLogs(runID: string, after = 0, signal?: AbortSignal) {
  return getJSON<LogRecord[]>(
    `/api/runs/${encodeURIComponent(runID)}/logs?after=${after}`,
    signal,
  );
}

export async function getVerdict(
  runID: string,
  signal?: AbortSignal,
): Promise<Verdict | null> {
  return await getJSON<Verdict | null>(
    `/api/runs/${encodeURIComponent(runID)}/verdict`,
    signal,
  );
}
