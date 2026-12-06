import { describe, expect, it } from "vitest";
import { buildHash, parseHash } from "./router";

describe("parseHash", () => {
  it("treats the empty hash as the dashboard", () => {
    expect(parseHash("").name).toBe("dashboard");
    expect(parseHash("#/").name).toBe("dashboard");
  });

  it("parses the run list", () => {
    expect(parseHash("#/runs")).toEqual({ name: "runs", query: {} });
  });

  it("parses a run with tab and query", () => {
    expect(parseHash("#/runs/run-1/evidence?artifact=abc")).toEqual({
      name: "run",
      runId: "run-1",
      tab: "evidence",
      query: { artifact: "abc" },
    });
  });

  it("defaults an unknown tab to graph", () => {
    const route = parseHash("#/runs/run-1/nope");
    expect(route.name).toBe("run");
    if (route.name === "run") {
      expect(route.tab).toBe("graph");
    }
  });

  it("parses control routes", () => {
    expect(parseHash("#/targets").name).toBe("targets");
    expect(parseHash("#/new?target=t1").name).toBe("new");
    expect(parseHash("#/settings").name).toBe("settings");
  });

  it("reports unknown routes", () => {
    expect(parseHash("#/does-not-exist").name).toBe("notfound");
  });
});

describe("buildHash", () => {
  it("round-trips a run route", () => {
    const route = parseHash("#/runs/run-1/graph?node=n1");
    expect(buildHash(route)).toBe("#/runs/run-1/graph?node=n1");
  });

  it("omits an empty query", () => {
    expect(buildHash(parseHash("#/runs"))).toBe("#/runs");
  });
});
