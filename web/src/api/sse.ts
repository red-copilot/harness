import type { LogRecord, RunEvent } from "./types";

// The stream buffer is deliberately bounded: a long Run can emit thousands of
// records and the timeline only needs the recent tail. The durable history is
// always available through the REST endpoints.
const MAX_BUFFER = 2000;

export interface StreamStateEvent {
  run_id: string;
  phase: string;
  outcome?: string;
  error?: string;
}

export interface StreamSnapshot {
  phase: string;
  outcome: string;
  error?: string;
  records: RunEvent[];
  logs: LogRecord[];
  connected: boolean;
  done: boolean;
}

export type StreamAction =
  | { kind: "open" }
  | { kind: "error" }
  | { kind: "state"; data: StreamStateEvent }
  | { kind: "record"; data: RunEvent }
  | { kind: "log"; data: LogRecord }
  | { kind: "done"; data: { phase: string; outcome?: string } }
  | { kind: "reset" };

export function emptyStream(): StreamSnapshot {
  return { phase: "", outcome: "", records: [], logs: [], connected: false, done: false };
}

function appendRecord(records: RunEvent[], next: RunEvent): RunEvent[] {
  const last = records[records.length - 1];
  if (last && last.seq === next.seq) {
    return records;
  }
  const appended = [...records, next];
  return appended.length > MAX_BUFFER ? appended.slice(appended.length - MAX_BUFFER) : appended;
}

function appendLog(logs: LogRecord[], next: LogRecord): LogRecord[] {
  const last = logs[logs.length - 1];
  if (last && last.seq === next.seq) {
    return logs;
  }
  const appended = [...logs, next];
  return appended.length > MAX_BUFFER ? appended.slice(appended.length - MAX_BUFFER) : appended;
}

export function reduceStream(state: StreamSnapshot, action: StreamAction): StreamSnapshot {
  switch (action.kind) {
    case "open":
      return { ...state, connected: true };
    case "error":
      return { ...state, connected: false };
    case "state":
      return {
        ...state,
        phase: action.data.phase,
        outcome: action.data.outcome ?? "",
        error: action.data.error,
      };
    case "record":
      return { ...state, records: appendRecord(state.records, action.data) };
    case "log":
      return { ...state, logs: appendLog(state.logs, action.data) };
    case "done":
      return {
        ...state,
        connected: false,
        done: true,
        phase: action.data.phase,
        outcome: action.data.outcome ?? "",
      };
    case "reset":
      return { ...state, records: [], logs: [] };
    default:
      return state;
  }
}
