import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useV6Auth } from "../../app/v6-auth-context";
import type { V6Fact, V6Project } from "../../api/v6-types";
import { ErrorBox, Panel } from "../../components/ui";

type ActionKind = "complete" | "reopen";

export function ProjectActions({ project, facts }: { project: V6Project; facts: V6Fact[] }) {
  const { client } = useV6Auth();
  const queryClient = useQueryClient();
  const [mode, setMode] = useState<ActionKind | null>(null);
  const [error, setError] = useState<string | null>(null);
  const action = useMutation({
    mutationFn: ({ kind, form }: { kind: ActionKind; form: FormData }) => {
      if (kind === "complete") {
        const cited = form.getAll("cited_facts").map(String);
        if (cited.length === 0) throw new Error("完成前至少引用一个已存在的 Fact。");
        return client.completeProject(
          project.id,
          cited,
          String(form.get("reason") ?? ""),
          project.revision,
        );
      }
      const evidence = String(form.get("evidence_refs") ?? "")
        .split(/[\n,]/)
        .map((value) => value.trim())
        .filter(Boolean);
      return client.reopenProject(
        project.id,
        {
          description: String(form.get("description") ?? ""),
          ...(evidence.length > 0 ? { evidence_refs: evidence } : {}),
        },
        String(form.get("reason") ?? ""),
        project.revision,
      );
    },
    onSuccess: async () => {
      setMode(null);
      setError(null);
      await queryClient.invalidateQueries({
        predicate: (query) => String(query.queryKey[0] ?? "").startsWith("v6-"),
      });
    },
    onError: (cause) => setError(cause instanceof Error ? cause.message : String(cause)),
  });

  if (project.status === "stopped") {
    return (
      <Panel title="消费者动作">
        <p className="muted-note">项目已停止。恢复操作属于 admin 控制面；当前页面仅提供完成与重开。</p>
      </Panel>
    );
  }

  return (
    <Panel title="消费者动作">
      <div className="stack">
        <p className="muted-note">
          完整完成判断必须引用已有事实并通过 pack goal rule；重开会追加纠错事实与补偿意图，不删除旧完成历史。这两个命令需要 consumer 或 admin 令牌。
        </p>
        <div className="row">
          {project.status === "active" && (
            <button
              className="btn primary"
              onClick={() => {
                setMode(mode === "complete" ? null : "complete");
                setError(null);
              }}
              disabled={facts.length === 0}
              title={facts.length === 0 ? "需要至少一个 Fact" : undefined}
            >
              {mode === "complete" ? "收起完成表单" : "声明完成"}
            </button>
          )}
          {project.status === "completed" && (
            <button
              className="btn"
              onClick={() => {
                setMode(mode === "reopen" ? null : "reopen");
                setError(null);
              }}
            >
              {mode === "reopen" ? "收起纠错表单" : "重新打开并纠错"}
            </button>
          )}
          <span className="muted-note">当前状态：{project.status} · 修订 {project.revision}</span>
        </div>

        {mode === "complete" && (
          <form
            className="stack"
            onSubmit={(event) => {
              event.preventDefault();
              setError(null);
              action.mutate({ kind: "complete", form: new FormData(event.currentTarget) });
            }}
          >
            <fieldset className="project-facts-picker">
              <legend>引用事实</legend>
              {facts.map((fact) => (
                <label key={fact.id} className="project-check-row">
                  <input type="checkbox" name="cited_facts" value={fact.id} />
                  <span className="badge">{fact.kind}</span>
                  <span className="mono-id">{fact.id}</span>
                  <span>{fact.description}</span>
                </label>
              ))}
            </fieldset>
            <label className="stack" style={{ gap: 6 }}>
              <span>完成理由</span>
              <textarea className="input" name="reason" rows={3} defaultValue="消费者确认目标条件已由引用事实满足。" required />
            </label>
            <div className="row">
              <button className="btn primary" type="submit" disabled={action.isPending}>
                {action.isPending ? "提交中…" : "提交完成"}
              </button>
              <button className="btn ghost" type="button" onClick={() => setMode(null)}>取消</button>
            </div>
          </form>
        )}

        {mode === "reopen" && (
          <form
            className="stack"
            onSubmit={(event) => {
              event.preventDefault();
              setError(null);
              action.mutate({ kind: "reopen", form: new FormData(event.currentTarget) });
            }}
          >
            <label className="stack" style={{ gap: 6 }}>
              <span>外部纠错反馈</span>
              <textarea
                className="input"
                name="description"
                rows={3}
                placeholder="说明原完成判断为什么不成立，以及需要重新搜索的方向。"
                required
              />
            </label>
            <label className="stack" style={{ gap: 6 }}>
              <span>证据引用（可选，逗号或换行分隔）</span>
              <input className="input" name="evidence_refs" placeholder="artifact:sha256:..." />
            </label>
            <label className="stack" style={{ gap: 6 }}>
              <span>Reopen 理由</span>
              <textarea className="input" name="reason" rows={2} defaultValue="收到外部纠错反馈，重新打开搜索。" required />
            </label>
            <div className="row">
              <button className="btn primary" type="submit" disabled={action.isPending}>
                {action.isPending ? "提交中…" : "提交重开"}
              </button>
              <button className="btn ghost" type="button" onClick={() => setMode(null)}>取消</button>
            </div>
          </form>
        )}

        {error && <ErrorBox error={error} />}
      </div>
    </Panel>
  );
}
