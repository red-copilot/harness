import { useEffect, useState } from "react";
import type { RunEvent } from "../types";
import { getEvents } from "../api";

interface EventPanelProps {
  runID: string;
}

// EventPanel is the journal timeline. Events are append-only in the store, so
// the panel simply appends new pages as they arrive.
export function EventPanel({ runID }: EventPanelProps) {
  const [events, setEvents] = useState<RunEvent[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setEvents([]);
    getEvents(runID, 0, controller.signal)
      .then((data) => {
        setEvents(data);
        setError(null);
      })
      .catch((err: unknown) => {
        if ((err as Error).name !== "AbortError") {
          setError((err as Error).message);
        }
      });
    return () => controller.abort();
  }, [runID]);

  if (error) return <div className="error-banner">{error}</div>;
  if (events.length === 0) {
    return <div className="empty">No events recorded.</div>;
  }

  return (
    <div className="panel">
      {events.map((event) => (
        <div className="event-line" key={event.seq}>
          <span className="run-meta">{formatTime(event.time)}</span>
          <span>
            <span className="event-type">{event.type}</span>
            {event.source && <span className="run-meta"> · {event.source}</span>}
          </span>
        </div>
      ))}
    </div>
  );
}

function formatTime(value: string): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toISOString().slice(11, 19);
}
