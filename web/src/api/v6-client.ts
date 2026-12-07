import type {
  CreateProjectInput,
  ReopenFeedback,
  V6EventPage,
  V6Fact,
  V6Hint,
  V6Intent,
  V6PackList,
  V6Project,
  V6ProjectGraph,
  V6ProjectList,
  V6VerifyResult,
  V6WriteResult,
} from "./v6-types";

const BASE = import.meta.env.VITE_V6_API_BASE ?? "";
const API_PREFIX = "/v1";

export class V6ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly currentRevision?: number;

  constructor(status: number, message: string, code?: string, currentRevision?: number) {
    super(message);
    this.name = "V6ApiError";
    this.status = status;
    this.code = code;
    this.currentRevision = currentRevision;
  }
}

interface V6ClientOptions {
  baseUrl?: string;
  token?: string;
  commandID?: () => string;
}

interface ErrorEnvelope {
  error?: {
    code?: unknown;
    message?: unknown;
    current_revision?: unknown;
  };
}

function newCommandID(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `cmd-${crypto.randomUUID()}`;
  }
  return `cmd-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

async function parseError(response: Response): Promise<V6ApiError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    body = undefined;
  }
  const envelope = body && typeof body === "object" ? (body as ErrorEnvelope) : undefined;
  const error = envelope?.error;
  const message = typeof error?.message === "string" ? error.message : `请求失败（HTTP ${response.status}）`;
  const code = typeof error?.code === "string" ? error.code : undefined;
  const currentRevision =
    typeof error?.current_revision === "number" ? error.current_revision : undefined;
  return new V6ApiError(response.status, message, code, currentRevision);
}

function projectPath(projectId: string, suffix = ""): string {
  return `${API_PREFIX}/projects/${encodeURIComponent(projectId)}${suffix}`;
}

export function createV6Client(options: V6ClientOptions = {}) {
  const base = options.baseUrl ?? BASE;
  const token = options.token?.trim() ?? "";
  const commandID = options.commandID ?? newCommandID;

  async function request(path: string, init: RequestInit = {}, signal?: AbortSignal): Promise<Response> {
    const response = await fetch(`${base}${path}`, {
      ...init,
      signal,
      credentials: "same-origin",
      headers: {
        Accept: "application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...(init.body ? { "Content-Type": "application/json" } : {}),
        ...(init.headers ?? {}),
      },
    });
    if (!response.ok) throw await parseError(response);
    return response;
  }

  async function readJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
    const response = await request(path, {}, signal);
    return (await response.json()) as T;
  }

  async function command(
    type: string,
    body: Record<string, unknown>,
    projectId?: string,
    expectedRevision?: number,
  ): Promise<V6WriteResult> {
    const id = commandID();
    const expected = expectedRevision === undefined ? {} : { expected_revision: expectedRevision };
    const envelope = {
      type,
      command_id: id,
      ...(projectId ? { project_id: projectId } : {}),
      ...expected,
      body: {
        command_id: id,
        ...expected,
        ...body,
      },
    };
    const path = projectId
      ? projectPath(projectId, "/commands")
      : `${API_PREFIX}/commands`;
    const response = await request(path, {
      method: "POST",
      body: JSON.stringify(envelope),
    });
    return (await response.json()) as V6WriteResult;
  }

  return {
    listPacks(signal?: AbortSignal): Promise<V6PackList> {
      return readJSON<V6PackList>(`${API_PREFIX}/packs`, signal);
    },

    listProjects(signal?: AbortSignal): Promise<V6ProjectList> {
      return readJSON<V6ProjectList>(`${API_PREFIX}/projects?limit=100`, signal);
    },

    getProject(projectId: string, signal?: AbortSignal): Promise<V6Project> {
      return readJSON<V6Project>(projectPath(projectId), signal);
    },

    listFacts(projectId: string, signal?: AbortSignal): Promise<V6Fact[]> {
      return readJSON<V6Fact[]>(projectPath(projectId, "/facts"), signal);
    },

    listIntents(projectId: string, signal?: AbortSignal): Promise<V6Intent[]> {
      return readJSON<V6Intent[]>(projectPath(projectId, "/intents"), signal);
    },

    listHints(projectId: string, signal?: AbortSignal): Promise<V6Hint[]> {
      return readJSON<V6Hint[]>(projectPath(projectId, "/hints"), signal);
    },

    getGraph(projectId: string, signal?: AbortSignal): Promise<V6ProjectGraph> {
      return readJSON<V6ProjectGraph>(projectPath(projectId, "/graph"), signal);
    },

    listEvents(projectId: string, after = 0, limit = 200, signal?: AbortSignal): Promise<V6EventPage> {
      const query = new URLSearchParams({ after: String(after), limit: String(limit) });
      return readJSON<V6EventPage>(projectPath(projectId, `/events?${query}`), signal);
    },

    verify(projectId: string, signal?: AbortSignal): Promise<V6VerifyResult> {
      return readJSON<V6VerifyResult>(projectPath(projectId, "/verify"), signal);
    },

    async exportProject(
      projectId: string,
      format: "yaml" | "json" | "timeline",
      signal?: AbortSignal,
    ): Promise<{ content: string; contentType: string }> {
      const response = await request(
        projectPath(projectId, `/export?format=${encodeURIComponent(format)}`),
        {},
        signal,
      );
      return {
        content: await response.text(),
        contentType: response.headers.get("Content-Type") ?? "application/octet-stream",
      };
    },

    createProject(input: CreateProjectInput): Promise<V6WriteResult> {
      return command("projects.create", {
        origin: { description: input.origin },
        goal: { description: input.goal },
        target: input.target,
        pack: input.pack,
      });
    },

    completeProject(
      projectId: string,
      citedFacts: string[],
      reason: string,
      expectedRevision?: number,
    ): Promise<V6WriteResult> {
      return command(
        "projects.complete",
        { cited_facts: citedFacts, reason },
        projectId,
        expectedRevision,
      );
    },

    reopenProject(
      projectId: string,
      feedback: ReopenFeedback,
      reason: string,
      expectedRevision?: number,
    ): Promise<V6WriteResult> {
      return command("projects.reopen", { feedback, reason }, projectId, expectedRevision);
    },
  };
}

export type V6Client = ReturnType<typeof createV6Client>;
