import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useV6Auth } from "../../app/v6-auth-context";
import { navigate, projectHash } from "../../app/router";
import { ErrorBox, Panel } from "../../components/ui";
import { V6TokenPanel } from "./V6TokenPanel";

export function ProjectCreatePage({ query }: { query: Record<string, string> }) {
  const { configured, client } = useV6Auth();
  const queryClient = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const create = useMutation({
    mutationFn: (form: FormData) =>
      client.createProject({
        origin: String(form.get("origin") ?? ""),
        goal: String(form.get("goal") ?? ""),
        target: {
          id: String(form.get("target_id") ?? ""),
          description: String(form.get("target_description") ?? ""),
        },
        pack: {
          id: String(form.get("pack_id") ?? ""),
          version: String(form.get("pack_version") ?? ""),
        },
      }),
    onSuccess: async (result) => {
      setError(null);
      await queryClient.invalidateQueries({ queryKey: ["v6-projects"] });
      navigate(projectHash(result.project_id, "overview"));
    },
    onError: (cause) => setError(cause instanceof Error ? cause.message : String(cause)),
  });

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
            create.mutate(new FormData(event.currentTarget));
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
            <label>
              域 Pack
              <input className="input" name="pack_id" defaultValue={query.pack ?? "pentest"} required />
            </label>
            <label>
              Pack 版本
              <input className="input" name="pack_version" defaultValue={query.version ?? "1"} required />
            </label>
          </div>
          <div className="notice">
            项目创建后会固定 pack id/version。target 是授权声明与引用边界，不是网络 ACL；调用方仍负责容器和网络隔离。
          </div>
          {error && <ErrorBox error={error} />}
          <div className="row">
            <button className="btn primary" type="submit" disabled={create.isPending}>
              {create.isPending ? "创建中…" : "创建项目"}
            </button>
            <a className="btn ghost" href="#/projects">取消</a>
          </div>
        </form>
      </Panel>
    </div>
  );
}
