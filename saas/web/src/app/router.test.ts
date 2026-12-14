import { describe, expect, it } from "vitest";
import { buildHash, parseHash, parseRoute, runHash } from "./router";

describe("hash router", () => {
  it("parses run detail tabs and query strings", () => {
    const route = parseRoute("#/runs/run-abc/graph?node=n-1");
    expect(route.name).toBe("run");
    expect(route.runId).toBe("run-abc");
    expect(route.tab).toBe("graph");
    expect(route.query.node).toBe("n-1");
  });

  it("defaults unknown run tabs to overview", () => {
    const route = parseRoute("#/runs/run-abc/nope");
    expect(route.tab).toBe("overview");
  });

  it("round-trips query encoding", () => {
    const query = { q: "hello world", phase: "running" };
    const hash = buildHash("/runs", query);
    expect(parseHash(hash).query).toEqual(query);
  });

  it("builds run hashes and handles malformed encodings", () => {
    expect(runHash("r1", "timeline", { x: "1" })).toBe("#/runs/r1/timeline?x=1");
    expect(parseHash("#/runs?q=%E0%A4%A").query).toEqual({});
  });
});
