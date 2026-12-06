import { useDeferredValue, useEffect, useRef, useState } from "react";
import type { StreamSnapshot } from "../../api/sse";
import { formatTime, describePayload } from "../../components/format";
import { EmptyState, Panel } from "../../components/ui";

export function TimelineView({ stream }: { stream: StreamSnapshot }) {
  const [showEvents, setShowEvents] = useState(true);
  const [showLogs, setShowLogs] = useState(true);
  const [search, setSearch] = useState("");
  const [follow, setFollow] = useState(true);
  const deferredSearch = useDeferredValue(search.trim().toLowerCase());
  const box = useRef<HTMLDivElement>(null);

  const records = showEvents
    ? stream.records.filter((record) => {
        if (!deferredSearch) return true;
        return (
          record.type.toLowerCase().includes(deferredSearch) ||
          describePayload(record.data).toLowerCase().includes(deferredSearch)
        );
      })
    : [];
  const logs = showLogs
    ? stream.logs.filter((log) => !deferredSearch || log.text.toLowerCase().includes(deferredSearch))
    : [];

  useEffect(() => {
    if (follow && box.current) {
      box.current.scrollTop = box.current.scrollHeight;
    }
  }, [records.length, logs.length, follow]);

  return (
    <Panel
      title="时间线"
      flush
      actions={
        <>
          <span className={`connection${stream.connected ? " live" : ""}`}>
            <span className="dot" />
            {stream.done ? "已结束" : stream.connected ? "实时" : "已断开"}
          </span>
          <input
            className="input"
            placeholder="过滤事件或日志"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            aria-label="过滤时间线"
          />
          <button className="chip-toggle" aria-pressed={showEvents} onClick={() => setShowEvents((v) => !v)}>
            事件
          </button>
          <button className="chip-toggle" aria-pressed={showLogs} onClick={() => setShowLogs((v) => !v)}>
            日志
          </button>
          <label className="connection" style={{ gap: 6 }}>
            <input type="checkbox" checked={follow} onChange={(event) => setFollow(event.target.checked)} />
            跟随
          </label>
        </>
      }
    >
      <div className="timeline" ref={box}>
        {records.length === 0 && logs.length === 0 ? (
          <EmptyState
            title={stream.done ? "没有可显示的事件" : "等待事件…"}
            hint={stream.connected ? "Run 推进时会实时追加。" : "连接断开，服务恢复后会自动重连。"}
          />
        ) : (
          <>
            {records.map((record) => (
              <div className="tline" key={`e-${record.seq}`}>
                <span className="time">{formatTime(record.time)}</span>
                <span className="type" title={record.type}>
                  {record.type}
                </span>
                <span className="payload">{describePayload(record.data)}</span>
              </div>
            ))}
            {logs.map((log) => (
              <div className="tline log" key={`l-${log.seq}`}>
                <span className="time">{formatTime(log.time)}</span>
                <span className="type">{log.stream}</span>
                <span className="payload">
                  <span className="log-text">{log.text}</span>
                </span>
              </div>
            ))}
          </>
        )}
      </div>
    </Panel>
  );
}
