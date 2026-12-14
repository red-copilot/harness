import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, deleteJson, patchJson, postJson } from "../../api/client";
import { useTargets } from "../../api/queries";
import type { Target } from "../../api/types";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";
import { formatDateTime } from "../../components/format";

export function TargetsPage() {
  const targets = useTargets();
  const client = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [addresses, setAddresses] = useState("");
  const [notes, setNotes] = useState("");
  const [editing, setEditing] = useState<Target | null>(null);

  const refresh = async () => {
    await client.invalidateQueries({ queryKey: ["targets"] });
  };

  const create = useMutation({
    mutationFn: () =>
      postJson<Target>("/api/targets", {
        name: name.trim(),
        addresses: addresses
          .split(/[\s,]+/)
          .map((item) => item.trim())
          .filter(Boolean),
        notes: notes.trim(),
      }),
    onSuccess: async () => {
      setName("");
      setAddresses("");
      setNotes("");
      setError(null);
      await refresh();
    },
    onError: (err) =>
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : String(err)),
  });

  const update = useMutation({
    mutationFn: (target: Target) =>
      patchJson<Target>(
        `/api/targets/${target.id}`,
        {
          name: target.name,
          addresses: target.addresses,
          notes: target.notes ?? "",
        },
        { "If-Match": target.etag ?? "" },
      ),
    onSuccess: async () => {
      setEditing(null);
      setError(null);
      await refresh();
    },
    onError: (err) =>
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : String(err)),
  });

  const remove = useMutation({
    mutationFn: (id: string) => deleteJson(`/api/targets/${id}`),
    onSuccess: async () => {
      setError(null);
      await refresh();
    },
    onError: (err) =>
      setError(err instanceof ApiError ? `${err.code}: ${err.message}` : String(err)),
  });

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>目标管理</h1>
          <p>外部目标由操作员声明；被 Run 引用的目标不可删除</p>
        </div>
      </div>

      {error && <ErrorBox error={error} />}

      <Panel title="新增外部目标">
        <form
          className="form-grid"
          onSubmit={(event) => {
            event.preventDefault();
            create.mutate();
          }}
        >
          <label className="field">
            名称 <span className="req">*</span>
            <input
              className="input"
              value={name}
              onChange={(event) => setName(event.target.value)}
              required
            />
          </label>
          <label className="field">
            地址列表 <span className="req">*</span>
            <input
              className="input mono"
              placeholder="127.0.0.1:8080, 10.0.0.5:443"
              value={addresses}
              onChange={(event) => setAddresses(event.target.value)}
              required
            />
          </label>
          <label className="field wide">
            备注
            <input
              className="input"
              value={notes}
              onChange={(event) => setNotes(event.target.value)}
              placeholder="授权说明或备注"
            />
          </label>
          <div className="wide" style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12 }}>
            <span className="faint">
              地址是操作员授权声明，不是网络 ACL；调用方负责 egress 隔离。
            </span>
            <button
              className="btn primary"
              type="submit"
              disabled={create.isPending || !name.trim() || !addresses.trim()}
            >
              {create.isPending ? "创建中…" : "添加目标"}
            </button>
          </div>
        </form>
      </Panel>

      <Panel title="目标列表" flush>
        {targets.isLoading ? (
          <Skeleton lines={4} />
        ) : targets.error ? (
          <ErrorBox error={targets.error} onRetry={() => void targets.refetch()} />
        ) : (
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>ID / 名称</th>
                  <th>地址</th>
                  <th>备注</th>
                  <th>更新时间</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {(targets.data ?? []).map((target) => (
                  <tr key={target.id}>
                    <td>
                      <div className="mono">{target.id}</div>
                      <div className="muted">{target.name}</div>
                    </td>
                    <td className="mono">{target.addresses.join(", ")}</td>
                    <td className="wrap muted">{target.notes || "—"}</td>
                    <td className="mono faint">{formatDateTime(target.updated_at)}</td>
                    <td>
                      <div style={{ display: "flex", gap: 6 }}>
                        <button
                          className="btn sm"
                          type="button"
                          onClick={() => setEditing(target)}
                        >
                          编辑
                        </button>
                        <button
                          className="btn sm danger"
                          type="button"
                          onClick={() => {
                            if (window.confirm(`删除目标 ${target.id}？`)) remove.mutate(target.id);
                          }}
                        >
                          删除
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      {editing && (
        <Panel title={`编辑目标 ${editing.id}`}>
          <form
            className="form-grid"
            onSubmit={(event) => {
              event.preventDefault();
              update.mutate(editing);
            }}
          >
            <label className="field">
              名称
              <input
                className="input"
                value={editing.name}
                onChange={(event) =>
                  setEditing({ ...editing, name: event.target.value })
                }
                required
              />
            </label>
            <label className="field">
              地址（逗号分隔）
              <input
                className="input mono"
                value={editing.addresses.join(", ")}
                onChange={(event) =>
                  setEditing({
                    ...editing,
                    addresses: event.target.value
                      .split(",")
                      .map((item) => item.trim())
                      .filter(Boolean),
                  })
                }
                required
              />
            </label>
            <label className="field wide">
              备注
              <input
                className="input"
                value={editing.notes ?? ""}
                onChange={(event) =>
                  setEditing({ ...editing, notes: event.target.value })
                }
              />
            </label>
            <div className="wide" style={{ display: "flex", gap: 8 }}>
              <button className="btn primary" type="submit" disabled={update.isPending}>
                保存
              </button>
              <button className="btn ghost" type="button" onClick={() => setEditing(null)}>
                取消
              </button>
            </div>
          </form>
        </Panel>
      )}
    </div>
  );
}
