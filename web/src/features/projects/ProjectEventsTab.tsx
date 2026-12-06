import { useDeferredValue, useState } from "react";
import type { V6Event } from "../../api/v6-types";
import { describePayload, formatDateTime, shortId } from "../../components/format";
import { EmptyState, Panel } from "../../components/ui";

export function ProjectEventsTab({
  events,
  headHash,
  revision,
}: {
  events: V6Event[];
  headHash: string;
  revision: number;
}) {
  const [search, setSearch] = useState("");
  const needle = useDeferredValue(search.trim().toLowerCase());
  const visible = events.filter((event) => {
    if (!needle) return true;
    return [event.type, event.actor, event.command_id, describePayload(event.payload)]
      .some((value) => value.toLowerCase().includes(needle));
  });

  return (
    <Panel
      title={`事件（${visible.length}/${events.length}）`}
      flush
      actions={
        <>
          <span className="mono-id">revision {revision} · head {shortId(headHash, 18)}</span>
          <input
            className="input"
            placeholder="过滤事件"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            aria-label="过滤事件"
          />
        </>
      }
    >
      {visible.length === 0 ? (
        <EmptyState title="没有匹配的事件" hint="事件是按项目哈希链追加的审计真相。" />
      ) : (
        <div className="timeline project-events">
          {visible.map((event) => (
            <div className="tline" key={event.seq}>
              <span className="time">{formatDateTime(event.at)}</span>
              <span className="type" title={event.type}>{event.seq} · {event.type}</span>
              <span className="payload">
                <span>{describePayload(event.payload)}</span>
                <span className="mono-id" style={{ display: "block", marginTop: 3 }}>
                  {event.actor} · {shortId(event.hash, 22)}
                </span>
              </span>
            </div>
          ))}
        </div>
      )}
    </Panel>
  );
}
