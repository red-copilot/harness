import type {
  Artifact,
  Board,
  ChainStatus,
  LogRecord,
  RunEvent,
  RunGraph,
  RunStateView,
  RunSummary,
  VerdictRecord,
} from "./types";

const BASE = import.meta.env.VITE_API_BASE ?? "";

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;

  constructor(status: number, message: string, code?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export interface Page<T> {
  items: T[];
  next: string | null;
  hasMore: boolean;
}

function errorMessage(body: unknown, status: number): { message: string; code?: string } {
  if (body && typeof body === "object") {
    const record = body as { error?: unknown; code?: unknown };
    if (typeof record.error === "string") {
      return { message: record.error, code: typeof record.code === "string" ? record.code : undefined };
    }
  }
  return { message: `请求失败（HTTP ${status}）` };
}

async function request<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(`${BASE}${path}`, { signal });
  if (!response.ok) {
    let body: unknown = null;
    try {
      body = await response.json();
    } catch {
      body = null;
    }
    const { message, code } = errorMessage(body, response.status);
    throw new ApiError(response.status, message, code);
  }
  return (await response.json()) as T;
}

async function requestPage<T>(path: string, signal?: AbortSignal): Promise<Page<T>> {
  const response = await fetch(`${BASE}${path}`, { signal });
  if (!response.ok) {
    let body: unknown = null;
    try {
      body = await response.json();
    } catch {
      body = null;
    }
    const { message, code } = errorMessage(body, response.status);
    throw new ApiError(response.status, message, code);
  }
  const items = (await response.json()) as T[];
  const next = response.headers.get("X-Next-Cursor");
  return { items, next: next || null, hasMore: response.headers.get("X-Has-More") === "true" };
}

async function requestText(path: string, signal?: AbortSignal): Promise<string> {
  const response = await fetch(`${BASE}${path}`, { signal });
  if (!response.ok) {
    throw new ApiError(response.status, `请求失败（HTTP ${response.status}）`);
  }
  return await response.text();
}

export interface RunFilters {
  phase?: string;
  outcome?: string;
  targetId?: string;
  query?: string;
  limit?: number;
  cursor?: string | null;
}

function runQuery(filters: RunFilters): string {
  const params = new URLSearchParams();
  if (filters.limit) params.set("limit", String(filters.limit));
  if (filters.cursor) params.set("cursor", filters.cursor);
  if (filters.phase) params.set("phase", filters.phase);
  if (filters.outcome) params.set("outcome", filters.outcome);
  if (filters.targetId) params.set("target_id", filters.targetId);
  if (filters.query) params.set("q", filters.query);
  return params.toString();
}

const runPath = (runId: string) => `/api/runs/${encodeURIComponent(runId)}`;

export const api = {
  listRuns(filters: RunFilters = {}, signal?: AbortSignal): Promise<Page<RunSummary>> {
    const query = runQuery(filters);
    return requestPage<RunSummary>(`/api/runs${query ? `?${query}` : ""}`, signal);
  },

  getRun(runId: string, signal?: AbortSignal): Promise<RunSummary> {
    return request<RunSummary>(runPath(runId), signal);
  },

  getState(runId: string, signal?: AbortSignal): Promise<RunStateView> {
    return request<RunStateView>(`${runPath(runId)}/state`, signal);
  },

  getGraph(runId: string, signal?: AbortSignal): Promise<RunGraph> {
    return request<RunGraph>(`${runPath(runId)}/graph`, signal);
  },

  getBoard(runId: string, signal?: AbortSignal): Promise<Board> {
    return request<Board>(`${runPath(runId)}/board`, signal);
  },

  getVerdict(runId: string, signal?: AbortSignal): Promise<VerdictRecord | null> {
    return request<VerdictRecord | null>(`${runPath(runId)}/verdict`, signal);
  },

  getChain(runId: string, signal?: AbortSignal): Promise<ChainStatus> {
    return request<ChainStatus>(`${runPath(runId)}/chain`, signal);
  },

  listArtifacts(runId: string, signal?: AbortSignal): Promise<Artifact[]> {
    return request<Artifact[]>(`${runPath(runId)}/artifacts`, signal);
  },

  listEvents(runId: string, after = 0, limit = 500, signal?: AbortSignal): Promise<Page<RunEvent>> {
    return requestPage<RunEvent>(`${runPath(runId)}/events?after=${after}&limit=${limit}`, signal);
  },

  listLogs(runId: string, after = 0, limit = 500, signal?: AbortSignal): Promise<Page<LogRecord>> {
    return requestPage<LogRecord>(`${runPath(runId)}/logs?after=${after}&limit=${limit}`, signal);
  },

  getReport(runId: string, format: "md" | "json", signal?: AbortSignal): Promise<string> {
    return requestText(`${runPath(runId)}/report?format=${format}`, signal);
  },

  artifactContentURL(runId: string, artifactId: string, inline = false): string {
    const suffix = inline ? "?inline=1" : "";
    return `${BASE}${runPath(runId)}/artifacts/${encodeURIComponent(artifactId)}/content${suffix}`;
  },

  reportURL(runId: string, format: "md" | "json"): string {
    return `${BASE}${runPath(runId)}/report?format=${format}&download=1`;
  },

  streamURL(runId: string): string {
    return `${BASE}${runPath(runId)}/stream`;
  },
};
