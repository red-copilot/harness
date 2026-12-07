import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { CreateProjectInput, V6Pack } from "../../api/v6-types";
import { useV6Packs } from "../../api/v6-queries";
import { useV6Auth } from "../../app/v6-auth-context";
import { navigate, projectHash } from "../../app/router";
import { ErrorBox, Panel } from "../../components/ui";
import { V6TokenPanel } from "./V6TokenPanel";

function packKey(pack: V6Pack): string {
  return `${pack.id}@${pack.version}`;
}

function actionsText(pack: V6Pack): string {
  return pack.actions
    .map((action) =>
      action.required_capabilities.length > 0
        ? `${action.name} [${action.required_capabilities.join(", ")}]`
        : action.name,
    )
    .join(" · ");
}

function packOptionLabel(pack: V6Pack): string {
  const actions = actionsText(pack);
  return actions ? `${packKey(pack)} — ${actions}` : packKey(pack);
}

export function ProjectCreatePage({ query }: { query: Record<string, string> }) {
  const { configured, client } = useV6Auth();
  const queryClient = useQueryClient();
  const packsQuery = useV6Packs();
  const packs = packsQuery.data?.packs ?? [];
  const requestedPackKey = `${query.pack ?? "pentest"}@${query.version ?? "1"}`;
  const defaultPack =
    packs.find((pack) => packKey(pack) === requestedPackKey) ??
    packs.find((pack) => packKey(pack) === "pentest@1") ??
    packs[0];
  const [selectedPackKey, setSelectedPackKey] = useState("");
  const [error, setError] = useState<string | null>(null);
  const create = useMutation({
    mutationFn: (input: CreateProjectInput) => client.createProject(input),
    onSuccess: async (result) => {
      setError(null);
      await queryClient.invalidateQueries({ queryKey: ["v6-projects"] });
      navigate(projectHash(result.project_id, "overview"));
    },
    onError: (cause) => setError(cause instanceof Error ? cause.message : String(cause)),
  });
  const selectedPack = packs.find((pack) => packKey(pack) === selectedPackKey) ?? defaultPack;
  const catalogUnavailable = packsQuery.isError || (packsQuery.isSuccess && packs.length === 0);

  if (!configured) {
    return (
      <div className="stack">
        <div className="commandbar"><h1>新建项目</h1></div>
        <V6TokenPanel />
      </div>
    );
  }

  return (
    <div className="stack">
      <div className="commandbar">
        <div>
          <div className="crumbs"><a href="#/projects">项目</a> / 新建</div>
          <h1>新建项目</h1>
        </div>
      </div>

      <Panel title="搜索起点与目标">
        <form
          className="stack"
          onSubmit={(event) => {
            event.preventDefault();
            setError(null);
            const form = new FormData(event.currentTarget);
            let pack: CreateProjectInput["pack"];
            if (packs.length > 0) {
              const choice = String(form.get("pack_choice") ?? "");
              const chosen = packs.find((candidate) => packKey(candidate) === choice);
              if (!chosen) {
                setError("请选择一个已注册的域 Pack。");
                return;
              }
              pack = { id: chosen.id, version: chosen.version };
            } else {
              pack = {
                id: String(form.get("pack_id") ?? ""),
                version: String(form.get("pack_version") ?? ""),
              };
            }
            create.mutate({
              origin: String(form.get("origin") ?? ""),
              goal: String(form.get("goal") ?? ""),
              target: {
                id: String(form.get("target_id") ?? ""),
                description: String(form.get("target_description") ?? ""),
              },
              pack,
            });
          }}
        >
          <div className="form-grid">
            <label className="wide">
              授权起点（origin）
              <textarea
                className="input"
                name="origin"
                rows={3}
                placeholder="例如：已授权的 Web 应用入口、凭据范围和边界说明"
                required
              />
            </label>
            <label className="wide">
              目标条件（goal）
              <textarea
                className="input"
                name="goal"
                rows={3}
                placeholder="例如：证明目标系统中存在可复现的高危路径，并附证据"
                required
              />
            </label>
            <label>
              目标 ID
              <input className="input" name="target_id" placeholder="target-1" required />
            </label>
            <label>
              目标描述
              <input className="input" name="target_description" placeholder="授权目标的稳定声明" required />
            </label>
            {packs.length > 0 ? (
              <label className="wide">
                域 Pack
                <select
                  className="select"
                  name="pack_choice"
                  value={selectedPack ? packKey(selectedPack) : ""}
                  onChange={(event) => setSelectedPackKey(event.target.value)}
                  required
                >
                  {packs.map((pack) => (
                    <option key={packKey(pack)} value={packKey(pack)}>{packOptionLabel(pack)}</option>
                  ))}
                </select>
              </label>
            ) : packsQuery.isPending ? (
              <label className="wide">
                域 Pack
                <select className="select" disabled>
                  <option>正在加载 pack 目录…</option>
                </select>
              </label>
            ) : (
              <>
                <label>
                  域 Pack ID
                  <input className="input" name="pack_id" defaultValue={query.pack ?? "pentest"} required />
                </label>
                <label>
                  Pack 版本
                  <input className="input" name="pack_version" defaultValue={query.version ?? "1"} required />
                </label>
              </>
            )}
          </div>
          {selectedPack && (
            <div className="notice">
              已选 <strong>{packKey(selectedPack)}</strong>；actions：{actionsText(selectedPack) || "无"}。
            </div>
          )}
          {catalogUnavailable && (
            <div className="notice" role="status">
              Pack 目录加载失败或为空，已回退为手动输入 pentest@1。请确认 harnessd 已注册目标 pack。
              {packsQuery.error instanceof Error ? `（${packsQuery.error.message}）` : ""}
            </div>
          )}
          <div className="notice">
            项目创建后会固定 pack id/version。target 是授权声明与引用边界，不是网络 ACL；调用方仍负责容器和网络隔离。
          </div>
          {error && <ErrorBox error={error} />}
          <div className="row">
            <button className="btn primary" type="submit" disabled={create.isPending || packsQuery.isPending}>
              {create.isPending ? "创建中…" : "创建项目"}
            </button>
            <a className="btn ghost" href="#/projects">取消</a>
          </div>
        </form>
      </Panel>
    </div>
  );
}
