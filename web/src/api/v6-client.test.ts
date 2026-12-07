import { afterEach, describe, expect, it, vi } from "vitest";
import { createV6Client, V6ApiError } from "./v6-client";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("v6 client", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("uses /v1 with a bearer token and leaves the legacy client prefix alone", async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ projects: [] }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ baseUrl: "http://console.test", token: " read-token " });

    await expect(client.listProjects()).resolves.toEqual({ projects: [] });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("http://console.test/v1/projects?limit=100");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer read-token");
    expect(url).not.toContain("/api/");
  });

  it("lists registered packs from the additive read endpoint", async () => {
    const catalog = {
      packs: [{
        id: "generic",
        version: "1",
        actions: [{ name: "explore", required_capabilities: ["search"] }],
      }],
    };
    const fetchMock = vi.fn().mockResolvedValue(json(catalog));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ baseUrl: "http://console.test", token: "read-token" });

    await expect(client.listPacks()).resolves.toEqual(catalog);

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("http://console.test/v1/packs");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer read-token");
  });

  it("builds idempotent complete commands with expected revision", async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({
      project_id: "p-1",
      event_seq: 8,
      revision: 9,
      replayed: false,
    }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ token: "consumer", commandID: () => "cmd-fixed" });

    await client.completeProject("p-1", ["fact-1"], "verified", 8);

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/v1/projects/p-1/commands");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({
      type: "projects.complete",
      command_id: "cmd-fixed",
      project_id: "p-1",
      expected_revision: 8,
      body: {
        command_id: "cmd-fixed",
        expected_revision: 8,
        cited_facts: ["fact-1"],
        reason: "verified",
      },
    });
  });

  it("creates projects without a project scope", async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({
      project_id: "p-new",
      event_seq: 1,
      revision: 1,
      replayed: false,
    }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ token: "admin", commandID: () => "cmd-create" });

    await client.createProject({
      origin: "start",
      goal: "finish",
      target: { id: "target", description: "authorized" },
      pack: { id: "pentest", version: "1" },
    });

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/v1/commands");
    expect(JSON.parse(String(init.body))).toMatchObject({
      type: "projects.create",
      command_id: "cmd-create",
      body: {
        command_id: "cmd-create",
        origin: { description: "start" },
        goal: { description: "finish" },
        target: { id: "target", description: "authorized" },
        pack: { id: "pentest", version: "1" },
      },
    });
  });

  it("surfaces structured protocol errors without leaking extra detail", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(json({
      error: {
        code: "stale_revision",
        message: "revision changed",
        retryable: false,
        current_revision: 12,
      },
    }, 409)));
    const client = createV6Client({ token: "consumer" });

    await expect(client.completeProject("p-1", ["f-1"], "done", 11)).rejects.toMatchObject({
      name: "V6ApiError",
      status: 409,
      code: "stale_revision",
      currentRevision: 12,
      message: "revision changed",
    } satisfies Partial<V6ApiError>);
  });
});
