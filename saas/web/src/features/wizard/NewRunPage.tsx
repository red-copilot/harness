import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, postJson } from "../../api/client";
import { useCapacity, usePresets, useTargets } from "../../api/queries";
import type { CreateRunRequest, CreateRunResult } from "../../api/types";
import { navigate } from "../../app/router";
import { Badge, ErrorBox, Panel, Skeleton } from "../../components/ui";

const OVERRIDE_LABELS: Record<string, string> = {
  max_total_intents: "最大 Intent 数",
  max_attempts_per_intent: "每 Intent 最大尝试",
  max_concurrent_attempts: "并发 Executor 槽",
  max_tool_calls_per_attempt: "单次尝试工具调用上限",
  max_wall_time_per_attempt_seconds: "单次尝试墙钟（秒）",
  wall_time_seconds: "Run 总墙钟（秒）",
};

export function NewRunPage({ query }: { query: Record<string, string> }) {
  const presets = usePresets();
  const targets = useTargets();
  const capacity = useCapacity();
  const client = useQueryClient();
  const [presetId, setPresetId] = useState(query.preset ?? "");
  const [targetId, setTargetId] = useState(query.target ?? "");
  const [taskId, setTaskId] = useState("");
  const [objective, setObjective] = useState("");
  const [acceptPattern, setAcceptPattern] = useState("");
  const [overrides, setOverrides] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);

  const preset = useMemo(
    () => (presets.data ?? []).find((item) => item.id === presetId),
    [presets.data, presetId],
  );
  const target = useMemo(
    () => (targets.data ?? []).find((item) => item.id === targetId),
    [targets.data, targetId],
  );
  const effectivePreset = preset ?? presets.data?.[0];
  const effectiveTarget = target ?? targets.data?.[0];

  const mutation = useMutation({
    mutationFn: (body: CreateRunRequest) =>
      postJson<CreateRunResult>("/api/runs", body),
    onSuccess: async (result) => {
      await client.invalidateQueries({ queryKey: ["runs"] });
      await client.invalidateQueries({ queryKey: ["summary"] });
      navigate(`/runs/${result.run_id}/overview`);
    },
    onError: (err) => {
      setError(
        err instanceof ApiError
          ? `${err.code}: ${err.message}`
          : String(err),
      );
    },
  });

  if (presets.isLoading || targets.isLoading) {
    return <Skeleton lines={6} />;
  }

  const submit = () => {
    const chosenPreset = effectivePreset;
    const chosenTarget = effectiveTarget;
    if (!chosenPreset || !chosenTarget) {
      setError("缺少可用的预设或目标");
      return;
    }
    if (objective.trim().length < 1) {
      setError("请填写 objective");
      return;
    }
    const policy: Record<string, number | undefined> = {};
    for (const [key, value] of Object.entries(overrides)) {
      if (value.trim() === "") continue;
      const parsed = Number(value);
      if (!Number.isFinite(parsed) || parsed <= 0) {
        setError(`${OVERRIDE_LABELS[key] ?? key} 必须是正数`);
        return;
      }
      policy[key] = parsed;
    }
    setError(null);
    mutation.mutate({
      preset_id: chosenPreset.id,
      target_id: chosenTarget.id,
      task: {
        id: taskId.trim() || undefined,
        objective: objective.trim(),
        accept_pattern: acceptPattern.trim() || undefined,
      },
      policy: Object.keys(policy).length > 0 ? policy : undefined,
      idempotency_key:
        typeof crypto !== "undefined" && "randomUUID" in crypto
          ? crypto.randomUUID()
          : `${Date.now()}-${Math.random()}`,
    });
  };

  const capacityFull =
    capacity.data !== undefined &&
    capacity.data.active >= capacity.data.max_runs &&
    capacity.data.queued >= capacity.data.max_queued;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>新建行动</h1>
          <p>请求只选择服务端预设与目标，不携带执行配置</p>
        </div>
      </div>

      {error && <ErrorBox error={error} />}

      <div className="grid-2">
        <Panel title="1 · 选择目标与预设">
          <div className="form-grid">
            <label className="field wide">
              目标
              <select
                className="select"
                value={targetId || effectiveTarget?.id || ""}
                onChange={(event) => setTargetId(event.target.value)}
              >
                {(targets.data ?? []).map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.name} ({item.id}) · {item.addresses.join(", ")}
                  </option>
                ))}
              </select>
            </label>
            {effectiveTarget?.notes && (
              <div className="callout wide">
                {effectiveTarget.notes}
                <div className="faint" style={{ marginTop: 4 }}>
                  地址是操作员授权声明，不是网络 ACL。
                </div>
              </div>
            )}
            <label className="field wide">
              预设（服务端作者化）
              <select
                className="select"
                value={presetId || effectivePreset?.id || ""}
                onChange={(event) => setPresetId(event.target.value)}
              >
                {(presets.data ?? []).map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.name} ({item.id})
                  </option>
                ))}
              </select>
            </label>
            {effectivePreset && (
              <div className="wide stack" style={{ gap: 6 }}>
                <div className="muted">{effectivePreset.description}</div>
                <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                  <Badge tone="accent" label={effectivePreset.kind} />
                  {effectivePreset.secret_names.map((name) => (
                    <Badge key={name} tone="plain" label={`secret:${name}`} />
                  ))}
                </div>
              </div>
            )}
          </div>
        </Panel>

        <Panel title="2 · 定义任务">
          <div className="form-grid">
            <label className="field">
              任务 ID（可选）
              <input
                className="input"
                value={taskId}
                onChange={(event) => setTaskId(event.target.value)}
                placeholder="例如 web-rate-limit"
              />
            </label>
            <label className="field">
              Flag / 验收正则（可选）
              <input
                className="input"
                value={acceptPattern}
                onChange={(event) => setAcceptPattern(event.target.value)}
                placeholder="例如 flag\{[ -~]{1,200}\}"
              />
            </label>
            <label className="field wide">
              Objective <span className="req">*</span>
              <textarea
                className="textarea"
                rows={4}
                value={objective}
                onChange={(event) => setObjective(event.target.value)}
                placeholder="说明要验证/达成的具体目标与可验证证据"
              />
            </label>
          </div>
        </Panel>
      </div>

      <Panel
        title="3 · 策略覆盖（安全子集）"
        hint={
          effectivePreset
            ? `预设允许：${effectivePreset.overrides.join(", ") || "无"}`
            : undefined
        }
      >
        {effectivePreset && effectivePreset.overrides.length > 0 ? (
          <div className="form-grid">
            {effectivePreset.overrides.map((key) => (
              <label key={key} className="field">
                {OVERRIDE_LABELS[key] ?? key}
                <input
                  className="input mono"
                  type="number"
                  min={1}
                  placeholder={String(effectivePreset.policy[key] ?? "")}
                  value={overrides[key] ?? ""}
                  onChange={(event) =>
                    setOverrides((current) => ({
                      ...current,
                      [key]: event.target.value,
                    }))
                  }
                />
              </label>
            ))}
          </div>
        ) : (
          <div className="muted">该预设没有可覆盖的安全策略项。</div>
        )}
      </Panel>

      <Panel title="4 · 复核并启动">
        <div className="stack">
          <dl className="kv">
            <dt>目标</dt>
            <dd className="mono">
              {effectiveTarget ? `${effectiveTarget.name} · ${effectiveTarget.addresses.join(", ")}` : "—"}
            </dd>
            <dt>预设</dt>
            <dd className="mono">
              {effectivePreset ? `${effectivePreset.id} (${effectivePreset.kind})` : "—"}
            </dd>
            <dt>objective</dt>
            <dd className="wrap">{objective || "（未填写）"}</dd>
            <dt>容量</dt>
            <dd className="mono">
              活跃 {capacity.data?.active ?? 0}/{capacity.data?.max_runs ?? "—"} · 排队{" "}
              {capacity.data?.queued ?? 0}/{capacity.data?.max_queued ?? "—"}
            </dd>
          </dl>
          {capacityFull && (
            <div className="callout warn">
              并发与队列均已占满，启动会被拒绝（503 capacity_exhausted）。
            </div>
          )}
          <div className="muted">
            scripted-smoke 不需要 Docker 或模型密钥：真实内核运行脚本 planner/executor，并通过
            本地重放 verifier 判定。pi-local 需要本机 Docker 与预设声明的模型密钥环境变量。
          </div>
          <div style={{ display: "flex", gap: 8 }}>
            <button
              className="btn primary"
              type="button"
              onClick={submit}
              disabled={mutation.isPending || !effectivePreset || !effectiveTarget}
            >
              {mutation.isPending ? "启动中…" : "启动行动"}
            </button>
            <a className="btn ghost" href="#/runs">
              取消
            </a>
          </div>
        </div>
      </Panel>
    </div>
  );
}
