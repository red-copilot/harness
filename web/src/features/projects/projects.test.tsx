import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createV6Client, type V6Client } from "../../api/v6-client";
import type { V6Fact, V6Project } from "../../api/v6-types";
import { V6AuthContext } from "../../app/v6-auth-context";
import { ProjectActions } from "./ProjectActions";
import { ProjectCreatePage } from "./ProjectCreatePage";
import { ProjectFactsTab } from "./ProjectFactsTab";
import { ProjectListPage } from "./ProjectListPage";

const project: V6Project = {
  id: "p-1",
  origin_fact_id: "f-origin",
  goal_fact_id: "f-goal",
  pack: { id: "pentest", version: "1", digest: "sha256:pack" },
  target: { id: "target-1", description: "authorized web app" },
  status: "active",
  revision: 7,
  reopen_count: 0,
  created_at: "2026-12-06T12:00:00Z",
  updated_at: "2026-12-06T12:10:00Z",
};

const fact: V6Fact = {
  id: "f-finding",
  project_id: "p-1",
  kind: "finding",
  description: "SQL injection reproduced with evidence",
  asserted_by: "worker-1",
  created_at: "2026-12-06T12:05:00Z",
};

function wrapper(client: V6Client, configured = true) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <V6AuthContext.Provider
          value={{
            token: configured ? "token" : "",
            configured,
            credentialVersion: configured ? 1 : 0,
            client,
            setToken: () => undefined,
            clearToken: () => undefined,
          }}
        >
          {children}
        </V6AuthContext.Provider>
      </QueryClientProvider>
    );
  };
}

describe("project console views", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("renders the project list from the v6 client", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ projects: [project] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    })));
    const client = createV6Client({ token: "read" });
    render(<ProjectListPage />, { wrapper: wrapper(client) });

    expect(await screen.findByRole("link", { name: "p-1" })).toHaveAttribute("href", "#/projects/p-1/overview");
    expect(screen.getByText("active")).toBeInTheDocument();
    expect(screen.getByText("target-1")).toBeInTheDocument();
    expect(screen.getByText("pentest@1")).toBeInTheDocument();
  });

  it("shows the safe token setup instead of querying without a token", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    render(<ProjectListPage />, { wrapper: wrapper(createV6Client(), false) });

    expect(screen.getByText("v6 API 令牌")).toBeInTheDocument();
    expect(screen.getByLabelText("Bearer 令牌")).toHaveAttribute("type", "password");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("renders facts with provenance-oriented columns", () => {
    render(<ProjectFactsTab facts={[fact]} />);
    expect(screen.getByText("SQL injection reproduced with evidence")).toBeInTheDocument();
    expect(screen.getByText("worker-1")).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "证据" })).toBeInTheDocument();
  });

  it("submits an explicit consumer completion with cited facts", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      project_id: "p-1",
      event_seq: 8,
      revision: 8,
      replayed: false,
    }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ token: "consumer", commandID: () => "cmd-complete" });
    render(<ProjectActions project={project} facts={[fact]} />, { wrapper: wrapper(client) });

    fireEvent.click(screen.getByRole("button", { name: "声明完成" }));
    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: "提交完成" }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/v1/projects/p-1/commands");
    expect(JSON.parse(String(init.body))).toMatchObject({
      type: "projects.complete",
      expected_revision: 7,
      body: {
        command_id: "cmd-complete",
        cited_facts: ["f-finding"],
      },
    });
  });

  it("offers reopen only after a completion", () => {
    render(<ProjectActions project={{ ...project, status: "completed" }} facts={[fact]} />, {
      wrapper: wrapper(createV6Client({ token: "consumer" })),
    });
    expect(screen.getByRole("button", { name: "重新打开并纠错" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "声明完成" })).not.toBeInTheDocument();
  });

  it("loads registered packs and creates with the selected version", async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({
        packs: [
          {
            id: "generic",
            version: "1",
            actions: [{ name: "explore", required_capabilities: ["search"] }],
          },
          {
            id: "pentest",
            version: "1",
            actions: [{ name: "explore", required_capabilities: ["pentest"] }],
          },
        ],
      }), { status: 200, headers: { "Content-Type": "application/json" } }))
      .mockResolvedValueOnce(new Response(JSON.stringify({
        project_id: "p-new",
        event_seq: 1,
        revision: 1,
        replayed: false,
      }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetchMock);
    const client = createV6Client({ token: "admin", commandID: () => "cmd-create" });
    render(<ProjectCreatePage query={{ pack: "pentest", version: "1" }} />, {
      wrapper: wrapper(client),
    });

    expect(screen.getByRole("heading", { name: "新建项目" })).toBeInTheDocument();
    expect(screen.getByLabelText("授权起点（origin）")).toBeInTheDocument();
    expect(screen.getByLabelText("目标条件（goal）")).toBeInTheDocument();
    expect(screen.getByLabelText("目标 ID")).toHaveValue("");
    const genericOption = await screen.findByRole("option", { name: /generic@1.*search/ });
    const packSelect = screen.getByLabelText("域 Pack");
    expect(packSelect).toHaveValue("pentest@1");
    expect(genericOption).toBeInTheDocument();
    expect(within(packSelect).getByRole("option", { name: /pentest@1.*pentest/ })).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("授权起点（origin）"), { target: { value: "authorized start" } });
    fireEvent.change(screen.getByLabelText("目标条件（goal）"), { target: { value: "find evidence" } });
    fireEvent.change(screen.getByLabelText("目标 ID"), { target: { value: "target-1" } });
    fireEvent.change(screen.getByLabelText("目标描述"), { target: { value: "authorized lab" } });
    fireEvent.change(packSelect, { target: { value: "generic@1" } });
    fireEvent.click(screen.getByRole("button", { name: "创建项目" }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(url).toBe("/v1/commands");
    expect(JSON.parse(String(init.body))).toMatchObject({
      type: "projects.create",
      body: { pack: { id: "generic", version: "1" } },
    });
  });

  it("falls back to explicit pack fields when the catalog is unavailable", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("catalog unavailable")));
    const client = createV6Client({ token: "admin" });
    render(<ProjectCreatePage query={{}} />, { wrapper: wrapper(client) });

    expect(await screen.findByRole("status")).toHaveTextContent("已回退为手动输入 pentest@1");
    expect(screen.getByLabelText("域 Pack ID")).toHaveValue("pentest");
    expect(screen.getByLabelText("Pack 版本")).toHaveValue("1");
  });
});
