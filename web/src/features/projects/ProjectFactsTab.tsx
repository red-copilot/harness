import { useDeferredValue, useState } from "react";
import type { V6Fact } from "../../api/v6-types";
import { describePayload, formatDateTime, shortId } from "../../components/format";
import { Badge, EmptyState, Panel } from "../../components/ui";

export function ProjectFactsTab({ facts }: { facts: V6Fact[] }) {
  const [search, setSearch] = useState("");
  const needle = useDeferredValue(search.trim().toLowerCase());
  const visible = facts.filter((fact) => {
    if (!needle) return true;
    return [fact.id, fact.kind, fact.description, describePayload(fact.payload), ...(fact.evidence_refs ?? [])]
      .some((value) => value.toLowerCase().includes(needle));
  });

  return (
    <Panel
      title={`事实（${visible.length}/${facts.length}）`}
      flush
      actions={
        <input
          className="input"
          placeholder="过滤 Fact"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          aria-label="过滤事实"
        />
      }
    >
      {visible.length === 0 ? (
        <EmptyState title="没有匹配的事实" hint="事实是不可变投影；纠错通过追加新事实完成。" />
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>事实</th><th>Kind</th><th>描述</th><th>Payload</th><th>证据</th><th>主张者</th><th>创建</th></tr>
            </thead>
            <tbody>
              {visible.map((fact) => (
                <tr key={fact.id}>
                  <td className="mono-id" title={fact.id}>{shortId(fact.id, 22)}</td>
                  <td><Badge value={fact.kind} /></td>
                  <td className="wrap">{fact.description}</td>
                  <td className="mono-id wrap" title={describePayload(fact.payload)}>{describePayload(fact.payload) || "—"}</td>
                  <td className="mono-id">{(fact.evidence_refs ?? []).length}</td>
                  <td>{fact.asserted_by}</td>
                  <td className="mono-id">{formatDateTime(fact.created_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}
