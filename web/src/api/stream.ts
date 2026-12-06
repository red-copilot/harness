import { useEffect, useState } from "react";
import { api } from "./client";
import { emptyStream, reduceStream, type StreamAction, type StreamSnapshot } from "./sse";

function parseEvent<T>(event: Event): T | null {
  const data = (event as MessageEvent).data;
  if (typeof data !== "string" || data === "") {
    return null;
  }
  try {
    return JSON.parse(data) as T;
  } catch {
    return null;
  }
}

/**
 * Subscribes to a Run's server-sent event stream. The backend replays history
 * from the beginning, so a fresh connection also serves as the initial load.
 */
export function useRunStream(runId: string | null): StreamSnapshot {
  const [snapshot, setSnapshot] = useState<StreamSnapshot>(emptyStream);

  useEffect(() => {
    setSnapshot(emptyStream());
    if (!runId) {
      return;
    }
    const source = new EventSource(api.streamURL(runId));
    const apply = (action: StreamAction) => setSnapshot((current) => reduceStream(current, action));

    const onOpen = () => apply({ kind: "open" });
    const onError = () => apply({ kind: "error" });
    const onState = (event: Event) => {
      const data = parseEvent<Extract<StreamAction, { kind: "state" }>["data"]>(event);
      if (data) apply({ kind: "state", data });
    };
    const onRecord = (event: Event) => {
      const data = parseEvent<Extract<StreamAction, { kind: "record" }>["data"]>(event);
      if (data) apply({ kind: "record", data });
    };
    const onLog = (event: Event) => {
      const data = parseEvent<Extract<StreamAction, { kind: "log" }>["data"]>(event);
      if (data) apply({ kind: "log", data });
    };
    const onDone = (event: Event) => {
      const data = parseEvent<{ phase: string; outcome?: string }>(event);
      if (data) apply({ kind: "done", data });
      source.close();
    };

    source.addEventListener("open", onOpen);
    source.addEventListener("error", onError);
    source.addEventListener("state", onState);
    source.addEventListener("record", onRecord);
    source.addEventListener("log", onLog);
    source.addEventListener("done", onDone);
    return () => {
      source.removeEventListener("open", onOpen);
      source.removeEventListener("error", onError);
      source.removeEventListener("state", onState);
      source.removeEventListener("record", onRecord);
      source.removeEventListener("log", onLog);
      source.removeEventListener("done", onDone);
      source.close();
    };
  }, [runId]);

  return snapshot;
}
