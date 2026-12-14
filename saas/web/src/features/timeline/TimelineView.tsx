import { useEffect, useState } from "react";
import { useEvents } from "../../api/queries";
import { useRunStream } from "../../api/stream";
import type { RunEvent } from "../../api/types";
import { Badge, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { formatJson } from "../../components/format";

export function TimelineView({
  runId,
  live,
}: {
  runId: string;
  live: boolean;
}) {
  const initial = useEvents(runId, true);
  const stream = useRunStream(runId);
  const [merged, setMerged] = useState<RunEvent[]>([]);

  useEffect(() => {
    if (!initial.data) return;
    setMerged(initial.data.items);
  }, [initial.data]);

  useEffect(() => {
    if (stream.events.length === 0) return;
    setMerged((current) => {
      const bySeq = new Map(current.map((item) => [item.seq, item]));
      for (const event of stream.events) {
        bySeq.set(event.seq, event);
      }
      return [...bySeq.values()].sort((a, b) => a.seq - b.seq);
    });
  }, [stream.events]);

  const [expanded, setExpanded] = useState<number | null>(null);

  return (
    <div className="stack">
      <Panel
        title="Journal 时间线"
        hint={`${merged.length} 条记录 · SSE ${
          stream.connected ? "已连接" : live && !stream.done ? "重连中" : "静态"
        }`}
        actions={
          <div style={{ display: "flex", gap: 6, alignItems: "center" }}>
            {live && !stream.done && (
              <Badge
                tone={stream.connected ? "ok" : "warn"}
                label={stream.connected ? "live" : "reconnecting"}
              />
            )}
            <button
              className="btn sm"
              type="button"
              onClick={() => {
                void initial.refetch();
              }}
            >
              刷新
            </button>
          </div>
        }
        flush
      >
        {initial.isLoading ? (
          <Skeleton lines={6} />
        ) : initial.error ? (
          <ErrorBox error={initial.error} onRetry={() => void initial.refetch()} />
        ) : merged.length === 0 ? (
          <div className="empty">尚无 journal 记录。</div>
        ) : (
          <div className="timeline">
            {merged.map((event) => (
              <div key={event.seq}>
                <div
                  className="timeline-row"
                  role="button"
                  tabIndex={0}
                  onClick={() =>
                    setExpanded(expanded === event.seq ? null : event.seq)
                  }
                  onKeyDown={(key) => {
                    if (key.key === "Enter" || key.key === " ") {
                      key.preventDefault();
                      setExpanded(expanded === event.seq ? null : event.seq);
                    }
                  }}
                >
                  <span className="seq">#{event.seq}</span>
                  <span className="type">{event.type}</span>
                  <span className="data">
                    {event.at}
                    {event.payload && (
                      <span className="faint">
                        {" "}
                        · {shortPayload(event.payload)}
                      </span>
                    )}
                  </span>
                </div>
                {expanded === event.seq && (
                  <pre className="log-box" style={{ margin: "4px 10px 8px" }}>
                    {formatJson(event)}
                  </pre>
                )}
              </div>
            ))}
          </div>
        )}
      </Panel>
    </div>
  );
}

function shortPayload(payload: Record<string, unknown>): string {
  const text = JSON.stringify(payload);
  return text.length > 140 ? `${text.slice(0, 140)}…` : text;
}
