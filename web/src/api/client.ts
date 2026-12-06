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
  Session,
  Health,
  Target,
  Preset,
  AuditEntry,
  StartRunRequest,
  StartRunResult,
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

function readCookie(name: string): string {
  for (const part of document.cookie.split(";")) {
    const [key, ...rest] = part.trim().split("=");
    if (key === name) return decodeURIComponent(rest.join("="));
  }
  return "";
}

async function parseError(response: Response): Promise<ApiError> {
  let body: unknown = null;
  try {
    body = await response.json();
  } catch {
    body = null;
  }
  const { message, code } = errorMessage(body, response.status);
  return new ApiError(response.status, message, code);
}

async function requestResponse(path: string, init: RequestInit = {}, signal?: AbortSignal): Promise<Response> {
  const response = await fetch(`${BASE}${path}`, {
    ...init,
    signal,
    credentials: "same-origin",
    headers: {
      ...(init.body ? { "Content-Type": "application/json" } : {}),
      ...(init.headers ?? {}),
    },
  });
  if (!response.ok) throw await parseError(response);
  return response;
}

async function request<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await requestResponse(path, {}, signal);
  return (await response.json()) as T;
}

async function requestPage<T>(path: string, signal?: AbortSignal): Promise<Page<T>> {
  const response = await requestResponse(path, {}, signal);
  const items = (await response.json()) as T[];
  const next = response.headers.get("X-Next-Cursor");
  return { items, next: next || null, hasMore: response.headers.get("X-Has-More") === "true" };
}

async function requestText(path: string, signal?: AbortSignal): Promise<string> {
  const response = await requestResponse(path, {}, signal);
  return await response.text();
}

async function mutate<T>(path: string, method: "POST" | "PATCH" | "DELETE", body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const csrf = readCookie("harness_csrf");
  const response = await requestResponse(path, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: {
      ...(csrf ? { "X-CSRF-Token": csrf } : {}),
      ...headers,
    },
  });
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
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

  getSession(signal?: AbortSignal): Promise<Session> {
    return request<Session>("/api/session", signal);
  },

  login(token: string): Promise<Session> {
    return mutate<Session>("/api/session", "POST", { token });
  },

  logout(): Promise<void> {
    return mutate<void>("/api/session", "DELETE");
  },

  getHealth(signal?: AbortSignal): Promise<Health> {
    return request<Health>("/api/health", signal);
  },

  listTargets(signal?: AbortSignal): Promise<Target[]> {
    return request<Target[]>("/api/targets", signal);
  },

  createTarget(target: Omit<Target, "etag">): Promise<Target> {
    return mutate<Target>("/api/targets", "POST", target);
  },

  updateTarget(target: Target, etag: string): Promise<Target> {
    const body = { id: target.id, name: target.name, addresses: target.addresses, notes: target.notes };
    return mutate<Target>(`/api/targets/${encodeURIComponent(target.id)}`, "PATCH", body, { "If-Match": etag });
  },

  deleteTarget(id: string): Promise<void> {
    return mutate<void>(`/api/targets/${encodeURIComponent(id)}`, "DELETE");
  },

  listPresets(signal?: AbortSignal): Promise<Preset[]> {
    return request<Preset[]>("/api/presets", signal);
  },

  startRun(request: StartRunRequest): Promise<StartRunResult> {
    return mutate<StartRunResult>("/api/runs", "POST", request, request.idempotency_key ? { "Idempotency-Key": request.idempotency_key } : {});
  },

  cancelRun(runId: string, reason = "operator cancel"): Promise<unknown> {
    return mutate(`${runPath(runId)}/cancel`, "POST", { reason });
  },

  resumeRun(runId: string, presetId?: string): Promise<unknown> {
    return mutate(`${runPath(runId)}/resume`, "POST", { preset_id: presetId ?? "" });
  },

  injectHint(runId: string, text: string): Promise<unknown> {
    return mutate(`${runPath(runId)}/hint`, "POST", { text });
  },

  listAudit(params: { after?: number; limit?: number; actor?: string; action?: string } = {}, signal?: AbortSignal): Promise<Page<AuditEntry>> {
    const query = new URLSearchParams();
    if (params.after) query.set("after", String(params.after));
    if (params.limit) query.set("limit", String(params.limit));
    if (params.actor) query.set("actor", params.actor);
    if (params.action) query.set("action", params.action);
    return requestPage<AuditEntry>(`/api/audit${query.size ? `?${query}` : ""}`, signal);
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
