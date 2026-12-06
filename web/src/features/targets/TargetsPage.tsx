import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import { useTargets } from "../../api/queries";
import type { Target } from "../../api/types";
import { Badge, EmptyState, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { useSessionContext } from "../../app/session-context";

export function TargetsPage() {
  const { can } = useSessionContext();
  const query = useTargets();
  const client = useQueryClient();
  const [editing, setEditing] = useState<Target | null>(null);
  const [error, setError] = useState<string | null>(null);
  const save = useMutation({
    mutationFn: (target: Target) =>
      editing?.etag
        ? api.updateTarget(target, editing.etag)
        : api.createTarget({ id: target.id, name: target.name, addresses: target.addresses, notes: target.notes }),
    onSuccess: async () => {
      setEditing(null);
      setError(null);
      await client.invalidateQueries({ queryKey: ["targets"] });
    },
    onError: (err) => setError(err instanceof ApiError ? `${err.code ?? err.status}: ${err.message}` : String(err)),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTarget(id),
    onSuccess: async () => client.invalidateQueries({ queryKey: ["targets"] }),
    onError: (err) => setError(err instanceof ApiError ? `${err.code ?? err.status}: ${err.message}` : String(err)),
  });

  return (
    <div className="stack">
      <div className="commandbar">
        <h1>目标</h1>
        {can("targets:write") && (
          <button className="btn" onClick={() => setEditing({ id: "", name: "", addresses: [], notes: "" })}>
            新增外部目标
          </button>
        )}
      </div>
      <div className="notice">
        地址是操作员授权声明，不是网络 ACL。工作台不实施 egress 隔离，调用方必须保证容器网络边界。
      </div>
      {error && <ErrorBox error={error} />}
      {query.error && <ErrorBox error={query.error} onRetry={() => void query.refetch()} />}
      {editing && (
        <Panel title={editing.etag ? `编辑 ${editing.id}` : "新增外部目标"}>
          <form
            className="form-grid"
            onSubmit={(event) => {
              event.preventDefault();
              const form = new FormData(event.currentTarget);
              save.mutate({
                id: String(form.get("id") ?? ""),
                name: String(form.get("name") ?? ""),
                addresses: String(form.get("addresses") ?? "").split(/\s+/).filter(Boolean),
                notes: String(form.get("notes") ?? ""),
                etag: editing.etag,
              });
            }}
          >
            <label>ID<input className="input" name="id" defaultValue={editing.id} disabled={Boolean(editing.etag)} required /></label>
            <label>名称<input className="input" name="name" defaultValue={editing.name} required /></label>
            <label>地址（空白分隔）<input className="input" name="addresses" defaultValue={editing.addresses.join(" ")} required /></label>
            <label>备注<textarea className="input" name="notes" defaultValue={editing.notes} rows={3} /></label>
            <div className="row">
              <button className="btn primary" type="submit" disabled={save.isPending}>{save.isPending ? "保存中…" : "保存"}</button>
              <button className="btn ghost" type="button" onClick={() => setEditing(null)}>取消</button>
            </div>
          </form>
        </Panel>
      )}
      <Panel title={`外部目标（${query.data?.length ?? 0}）`} flush>
        {query.isLoading ? <Skeleton lines={5} /> : (query.data?.length ?? 0) === 0 ? (
          <EmptyState title="尚无外部目标" hint="先声明授权目标，再创建行动。" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead><tr><th>ID</th><th>名称</th><th>地址</th><th>备注</th><th>类型</th><th>操作</th></tr></thead>
              <tbody>
                {query.data?.map((target) => (
                  <tr key={target.id}>
                    <td className="mono-id">{target.id}</td>
                    <td>{target.name}</td>
                    <td className="mono-id wrap">{target.addresses.join(", ")}</td>
                    <td className="wrap">{target.notes || "—"}</td>
                    <td><Badge value="external" label="external" /></td>
                    <td>
                      {can("targets:write") && (
                        <div className="row" style={{ gap: 8 }}>
                          <button className="btn ghost" onClick={() => setEditing(target)}>编辑</button>
                          <button className="btn ghost danger" onClick={() => confirm(`删除 ${target.id}？`) && remove.mutate(target.id)}>删除</button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}
