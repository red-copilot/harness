import { useEffect, useRef, useState } from "react";
import type { RunEvent } from "./types";

export interface StreamState {
  events: RunEvent[];
  connected: boolean;
  lastSeq: number;
  resetCount: number;
  done: boolean;
}

const MAX_EVENTS = 2000;

export function useRunStream(runId: string | null): StreamState {
  const [events, setEvents] = useState<RunEvent[]>([]);
  const [connected, setConnected] = useState(false);
  const [lastSeq, setLastSeq] = useState(0);
  const [resetCount, setResetCount] = useState(0);
  const [done, setDone] = useState(false);
  const sourceRef = useRef<EventSource | null>(null);

  useEffect(() => {
    if (!runId) return;
    setEvents([]);
    setDone(false);
    setLastSeq(0);
    let cancelled = false;

    const connect = () => {
      if (cancelled) return;
      const source = new EventSource(`/api/runs/${runId}/stream?after=${lastSeq}`);
      sourceRef.current = source;
      source.onopen = () => {
        if (!cancelled) setConnected(true);
      };
      source.onerror = () => {
        if (!cancelled) setConnected(false);
      };
      source.addEventListener("record", (message) => {
        try {
          const record = JSON.parse((message as MessageEvent).data) as RunEvent;
          setEvents((current) => {
            if (current.some((item) => item.seq === record.seq)) return current;
            const next = [...current, record];
            return next.length > MAX_EVENTS ? next.slice(next.length - MAX_EVENTS) : next;
          });
          setLastSeq((value) => Math.max(value, record.seq));
        } catch {
          // Ignore a malformed frame; the next snapshot is authoritative.
        }
      });
      source.addEventListener("reset", () => {
        setResetCount((value) => value + 1);
        setEvents([]);
      });
      source.addEventListener("done", () => {
        setDone(true);
        setConnected(false);
        source.close();
      });
    };

    connect();
    return () => {
      cancelled = true;
      sourceRef.current?.close();
      sourceRef.current = null;
    };
    // lastSeq is intentionally excluded: reconnecting is driven by the server.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runId]);

  return { events, connected, lastSeq, resetCount, done };
}
