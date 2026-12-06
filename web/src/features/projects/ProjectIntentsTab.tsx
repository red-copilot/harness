import { useDeferredValue, useState } from "react";
import type { V6Intent } from "../../api/v6-types";
import { formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, Panel } from "../../components/ui";

export function ProjectIntentsTab({ intents }: { intents: V6Intent[] }) {
  const [search, setSearch] = useState("");
  const needle = useDeferredValue(search.trim().toLowerCase());
  const visible = intents.filter((intent) => {
    if (!needle) return true;
    return [intent.id, intent.kind, intent.action, intent.state, intent.claimed_by ?? ""]
      .some((value) => value.toLowerCase().includes(needle));
  });

  return (
    <Panel
      title={`意图（${visible.length}/${intents.length}）`}
      flush
      actions={
        <input
          className="input"
          placeholder="过滤 Intent"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          aria-label="过滤意图"
        />
      }
    >
      {visible.length === 0 ? (
        <EmptyState title="没有匹配的 Intent" hint="意图是从事实到后续动作的有向工作边。" />
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>意图</th><th>Kind / Action</th><th>状态</th><th>From</th><th>To</th><th>Fence</th><th>执行者</th><th>结论</th></tr>
            </thead>
            <tbody>
              {visible.map((intent) => (
                <tr key={intent.id}>
                  <td className="mono-id" title={intent.id}>{shortId(intent.id, 22)}</td>
                  <td><Badge value={intent.kind} /> <span className="mono-id">{intent.action}</span></td>
                  <td><Badge value={intent.state} /></td>
                  <td className="mono-id" title={intent.from.map((ref) => `${ref.kind}:${ref.id}`).join(", ")}>
                    {intent.from.length}
                  </td>
                  <td className="mono-id">{intent.to ? `${intent.to.kind}:${shortId(intent.to.id, 12)}` : "—"}</td>
                  <td className="mono-id">{intent.fence || "—"}</td>
                  <td>{intent.claimed_by ?? intent.creator}</td>
                  <td className="mono-id">
                    {intent.concluded_at ? formatDateTime(intent.concluded_at) : `${intent.conclusion_fact_ids?.length ?? 0} facts`}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}
