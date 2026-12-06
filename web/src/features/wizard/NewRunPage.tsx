import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import { usePresets, useTargets } from "../../api/queries";
import { navigate } from "../../app/router";
import { useSessionContext } from "../../app/session-context";
import { ErrorBox, Panel, Skeleton } from "../../components/ui";

function newIdempotencyKey(): string {
  return crypto.randomUUID();
}

export function NewRunPage({ query }: { query: Record<string, string> }) {
  const { can } = useSessionContext();
  const targets = useTargets();
  const presets = usePresets();
  const client = useQueryClient();
  const [targetId, setTargetId] = useState(query.target ?? "");
  const [presetId, setPresetId] = useState(query.preset ?? "");
  const [objective, setObjective] = useState("");
  const [maxIntents, setMaxIntents] = useState("");
  const [maxAttempts, setMaxAttempts] = useState("");
  const [slots, setSlots] = useState("");
  const [attemptWall, setAttemptWall] = useState("");
  const [runWall, setRunWall] = useState("");
  const idempotencyKey = useMemo(newIdempotencyKey, []);
  const start = useMutation({
    mutationFn: () =>
      api.startRun({
        preset_id: presetId,
        target_id: targetId,
        task: { objective },
        idempotency_key: idempotencyKey,
        policy: {
          ...(maxIntents ? { max_total_intents: Number(maxIntents) } : {}),
          ...(maxAttempts ? { max_attempts_per_intent: Number(maxAttempts) } : {}),
          ...(slots ? { max_concurrent_attempts: Number(slots) } : {}),
          ...(attemptWall ? { max_wall_time_per_attempt: attemptWall } : {}),
          ...(runWall ? { budget: { wall_time: runWall } } : {}),
        },
      }),
    onSuccess: async (result) => {
      await client.invalidateQueries({ queryKey: ["runs"] });
      navigate(`#/runs/${encodeURIComponent(result.run_id)}/graph`);
    },
  });
  const selectedPreset = presets.data?.find((preset) => preset.id === presetId);
  const selectedTarget = targets.data?.find((target) => target.id === targetId);
  const startError = start.error instanceof ApiError ? `${start.error.code ?? start.error.status}: ${start.error.message}` : start.error;

  return (
    <div className="stack">
      <div className="commandbar">
        <h1>新建行动</h1>
      </div>
      <div className="notice">
        向导只选择服务端预设与外部目标。镜像、命令、挂载、网络、capability、环境变量与 verifier 路径由服务端预设掌握。
      </div>
      {(targets.error || presets.error) && <ErrorBox error={targets.error ?? presets.error} onRetry={() => { void targets.refetch(); void presets.refetch(); }} />}
      <Panel title="基本参数">
        {targets.isLoading || presets.isLoading ? <Skeleton lines={6} /> : (
          <form
            className="form-grid"
            onSubmit={(event) => {
              event.preventDefault();
              start.mutate();
            }}
          >
            <label>
              目标
              <select className="select" value={targetId} onChange={(event) => setTargetId(event.target.value)} required>
                <option value="">选择目标</option>
                {targets.data?.map((target) => <option key={target.id} value={target.id}>{target.name} · {target.id}</option>)}
              </select>
            </label>
            <label>
              预设
              <select className="select" value={presetId} onChange={(event) => setPresetId(event.target.value)} required>
                <option value="">选择预设</option>
                {presets.data?.map((preset) => <option key={preset.id} value={preset.id}>{preset.name} · {preset.id}</option>)}
              </select>
            </label>
            <label className="wide">
              Objective
              <textarea className="input" value={objective} onChange={(event) => setObjective(event.target.value)} rows={4} required />
            </label>
            <label>总 Intent 上限<input className="input" inputMode="numeric" value={maxIntents} onChange={(event) => setMaxIntents(event.target.value)} placeholder="使用预设" /></label>
            <label>每 Intent 尝试数<input className="input" inputMode="numeric" value={maxAttempts} onChange={(event) => setMaxAttempts(event.target.value)} placeholder="使用预设" /></label>
            <label>并发槽<input className="input" inputMode="numeric" value={slots} onChange={(event) => setSlots(event.target.value)} placeholder="使用预设" /></label>
            <label>单次尝试墙钟<input className="input" value={attemptWall} onChange={(event) => setAttemptWall(event.target.value)} placeholder="例如 10m" /></label>
            <label>Run 总墙钟<input className="input" value={runWall} onChange={(event) => setRunWall(event.target.value)} placeholder="例如 1h" /></label>
            <div className="review wide">
              <strong>复核</strong>
              <span>目标：{selectedTarget ? `${selectedTarget.name} (${selectedTarget.addresses.join(", ")})` : "未选择"}</span>
              <span>预设：{selectedPreset ? selectedPreset.name : "未选择"}</span>
              <span>Secret 引用：{selectedPreset?.secret_names.length ? selectedPreset.secret_names.join(", ") : "无"}</span>
            </div>
            {startError && <ErrorBox error={startError} />}
            <div className="wide">
              <button className="btn primary" type="submit" disabled={!can("runs:write") || start.isPending}>
                {start.isPending ? "排队中…" : can("runs:write") ? "启动行动" : "需要 operator 角色"}
              </button>
            </div>
          </form>
        )}
      </Panel>
    </div>
  );
}
