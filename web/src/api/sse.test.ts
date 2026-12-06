import { describe, expect, it } from "vitest";
import type { LogRecord, RunEvent } from "./types";
import { emptyStream, reduceStream } from "./sse";

function record(seq: number): RunEvent {
  return {
    seq,
    schema_version: 1,
    run_id: "run",
    source: "v5",
    type: "claim.created",
    time: "2026-01-01T00:00:00Z",
  };
}

function log(seq: number): LogRecord {
  return { seq, run_id: "run", stream: "stdout", time: "2026-01-01T00:00:00Z", text: "hi" };
}

describe("reduceStream", () => {
  it("tracks connection, state and done", () => {
    let state = reduceStream(emptyStream(), { kind: "open" });
    expect(state.connected).toBe(true);
    state = reduceStream(state, { kind: "state", data: { run_id: "run", phase: "running" } });
    expect(state.phase).toBe("running");
    state = reduceStream(state, { kind: "done", data: { phase: "terminal", outcome: "succeeded" } });
    expect(state.done).toBe(true);
    expect(state.connected).toBe(false);
    expect(state.outcome).toBe("succeeded");
  });

  it("appends records and logs and ignores duplicate sequence numbers", () => {
    let state = reduceStream(emptyStream(), { kind: "record", data: record(1) });
    state = reduceStream(state, { kind: "record", data: record(1) });
    state = reduceStream(state, { kind: "record", data: record(2) });
    state = reduceStream(state, { kind: "log", data: log(7) });
    state = reduceStream(state, { kind: "log", data: log(7) });
    expect(state.records.map((entry) => entry.seq)).toEqual([1, 2]);
    expect(state.logs.map((entry) => entry.seq)).toEqual([7]);
  });

  it("resets buffered history without dropping the current state", () => {
    let state = reduceStream(emptyStream(), { kind: "state", data: { run_id: "run", phase: "running" } });
    state = reduceStream(state, { kind: "record", data: record(1) });
    state = reduceStream(state, { kind: "reset" });
    expect(state.records).toHaveLength(0);
    expect(state.phase).toBe("running");
  });
});
