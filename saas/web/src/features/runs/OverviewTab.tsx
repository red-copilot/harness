import {
  useBoard,
  useProvenance,
  useRunGraph,
  useVerdict,
} from "../../api/queries";
import type { RunDetail } from "../../api/types";
import { Badge, ErrorBox, Panel, Skeleton } from "../../components/ui";
import { shortId } from "../../components/format";

export function OverviewTab({
  run,
  runId,
}: {
  run: RunDetail;
  runId: string;
}) {
  const runGraph = useRunGraph(runId, Boolean(run.live));
  const board = useBoard(runId, true);
  const verdict = useVerdict(runId);
  const provenance = useProvenance(runId, Boolean(run.live));
  const state = run.state;

  return (
    <div className="stack">
      {provenance.error && (
        <ErrorBox error={provenance.error} onRetry={() => void provenance.refetch()} />
      )}
      <div className="grid-2">
        <Panel title="结论与权威">
          {verdict.isLoading ? (
            <Skeleton lines={3} />
          ) : verdict.data?.verdict ? (
            <div className="stack" style={{ gap: 10 }}>
              <div className="proof-row">
                <Badge
                  tone={verdict.data.verdict.success ? "ok" : "bad"}
                  label={verdict.data.verdict.success ? "success" : "rejected"}
                />
                <span className="mono">authority={verdict.data.verdict.authority}</span>
                <span className="mono faint">level={verdict.data.verdict.level}</span>
                <span className="mono faint">score={verdict.data.verdict.score}</span>
              </div>
              {verdict.data.verdict.message && (
                <div className="muted wrap">{verdict.data.verdict.message}</div>
              )}
              {verdict.data.verdict.progress && (
                <div className="mono faint">
                  progress {verdict.data.verdict.progress}
                </div>
              )}
              {verdict.data.verdict.complete !== undefined && (
                <div className="mono faint">
                  complete={String(verdict.data.verdict.complete)}
                </div>
              )}
            </div>
          ) : (
            <div className="muted">
              尚无终态 verdict。成功只来自探索图证明或配置的 Verifier，模型文本不是成功。
            </div>
          )}
        </Panel>

        <Panel title="执行状态">
          {state ? (
            <dl className="kv">
              <dt>phase / outcome</dt>
              <dd>
                <Badge value={run.phase} label={run.phase} />{" "}
                {run.outcome && <Badge value={run.outcome} label={run.outcome} />}
              </dd>
              <dt>journal head</dt>
              <dd className="mono">
                seq {state.head_seq} · rev {state.board_revision}
              </dd>
              <dt>chain 校验</dt>
              <dd>
                {run.chain_ok ? (
                  <Badge tone="ok" label="verified" />
                ) : (
                  <Badge tone="bad" label={run.chain_error || "invalid"} />
                )}
              </dd>
              <dt>usage</dt>
              <dd className="mono faint">
                {state.usage.model_calls} model · {state.usage.tool_calls} tool ·{" "}
                {state.usage.total_tokens} tokens
              </dd>
              {run.error && (
                <>
                  <dt>错误</dt>
                  <dd className="wrap" style={{ color: "var(--crimson)" }}>
                    {run.error}
                  </dd>
                </>
              )}
            </dl>
          ) : (
            <Skeleton lines={4} />
          )}
        </Panel>
      </div>

      <Panel title="Goal 与证明溯源" hint="proves 边从证据节点指向 goal">
        {provenance.isLoading ? (
          <Skeleton lines={3} />
        ) : provenance.data ? (
          <div className="stack" style={{ gap: 10 }}>
            {(provenance.data.goals ?? []).map((goal) => {
              const proofs = provenance.data!.proofs.filter(
                (proof) => proof.goal_id === goal.id,
              );
              return (
                <div key={goal.id} className="proof-row">
                  <Badge value={goal.state} label={goal.state} />
                  <span className="mono">{goal.id}</span>
                  <span className="arrow">
                    {proofs.length > 1 ? `${proofs.length} proves` : "proves"}
                  </span>
                  {proofs.length === 0 ? (
                    <span className="faint">
                      （尚无图内证明；外部 verifier 可用作权威）
                    </span>
                  ) : (
                    proofs.map((proof) => (
                      <span key={`${proof.goal_id}-${proof.evidence_id}`} className="mono">
                        {shortId(proof.evidence_id, 22)}
                        {proof.artifact_ids.length > 0 &&
                          ` → ${proof.artifact_ids.length} artifact`}
                      </span>
                    ))
                  )}
                </div>
              );
            })}
            {runGraph.data && (
              <div className="faint mono">
                graph: {runGraph.data.goals_proven}/{runGraph.data.goals_total} goal met ·{" "}
                {runGraph.data.nodes.length} nodes · {runGraph.data.edges.length} edges
              </div>
            )}
          </div>
        ) : (
          <div className="muted">暂无溯源信息。</div>
        )}
      </Panel>

      {board.isLoading ? (
        <Skeleton lines={4} />
      ) : board.data ? (
        <div className="grid-2">
          <Panel title="Claims" flush>
            <div className="table-wrap">
              <table className="data">
                <thead>
                  <tr>
                    <th>kind</th>
                    <th>描述</th>
                    <th>证据</th>
                  </tr>
                </thead>
                <tbody>
                  {board.data.claims.length === 0 ? (
                    <tr>
                      <td colSpan={3} className="faint">
                        尚无 claim
                      </td>
                    </tr>
                  ) : (
                    board.data.claims.map((claim) => (
                      <tr key={claim.id}>
                        <td>
                          <Badge value={claim.kind} label={claim.kind} tone="plain" />
                        </td>
                        <td className="wrap">{claim.description}</td>
                        <td className="mono faint">
                          {(claim.artifact_ids ?? []).length} art
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel title="Intents" flush>
            <div className="table-wrap">
              <table className="data">
                <thead>
                  <tr>
                    <th>state</th>
                    <th>描述</th>
                    <th>class</th>
                  </tr>
                </thead>
                <tbody>
                  {board.data.intents.length === 0 ? (
                    <tr>
                      <td colSpan={3} className="faint">
                        尚无 intent
                      </td>
                    </tr>
                  ) : (
                    board.data.intents.map((intent) => (
                      <tr key={intent.id}>
                        <td>
                          <Badge value={intent.state} label={intent.state} />
                        </td>
                        <td className="wrap">{intent.description}</td>
                        <td className="mono faint">{intent.class || "—"}</td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </Panel>
        </div>
      ) : null}
    </div>
  );
}
