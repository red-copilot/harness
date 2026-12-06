import type { Board } from "../../api/types";
import { formatTime } from "../../components/format";
import { Badge, EmptyState, Panel } from "../../components/ui";

export function BoardView({ board }: { board: Board }) {
  const claims = board.claims ?? [];
  const intents = board.intents ?? [];
  const attempts = board.attempts ?? [];
  const observations = board.observations ?? [];

  return (
    <div className="stack">
      <div className="stat-grid">
        <div className="stat">
          <div className="stat-label">Claims</div>
          <div className="stat-value">{claims.length}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Intents</div>
          <div className="stat-value">{intents.length}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Attempts</div>
          <div className="stat-value">{attempts.length}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Observations</div>
          <div className="stat-value">{observations.length}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Revision</div>
          <div className="stat-value">{board.revision}</div>
        </div>
      </div>

      <Panel title="Claims" flush>
        {claims.length === 0 ? (
          <EmptyState title="尚无 claim" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>ID</th>
                  <th>Kind</th>
                  <th>描述</th>
                  <th>证据</th>
                  <th>创建</th>
                </tr>
              </thead>
              <tbody>
                {claims.map((claim) => (
                  <tr key={claim.id}>
                    <td className="mono-id">{claim.id}</td>
                    <td>
                      <Badge value={claim.kind} />
                    </td>
                    <td className="wrap">{claim.description}</td>
                    <td className="mono-id">
                      {(claim.observation_ids?.length ?? 0)} obs / {(claim.artifact_ids?.length ?? 0)} art
                    </td>
                    <td className="mono-id">{formatTime(claim.created_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      <Panel title="Intents" flush>
        {intents.length === 0 ? (
          <EmptyState title="尚无 intent" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>ID</th>
                  <th>状态</th>
                  <th>描述</th>
                  <th>Attempts</th>
                  <th>结果 Claim</th>
                  <th>错误</th>
                </tr>
              </thead>
              <tbody>
                {intents.map((intent) => (
                  <tr key={intent.id}>
                    <td className="mono-id">{intent.id}</td>
                    <td>
                      <Badge value={intent.state} />
                    </td>
                    <td className="wrap">{intent.description}</td>
                    <td className="mono-id">{intent.attempt_ids?.length ?? 0}</td>
                    <td className="mono-id">{intent.result_claim_id ?? "—"}</td>
                    <td className="wrap">{intent.error ?? "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      <Panel title="Attempts" flush>
        {attempts.length === 0 ? (
          <EmptyState title="尚无 attempt" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>ID</th>
                  <th>Intent</th>
                  <th>Session</th>
                  <th>阶段</th>
                  <th>开始</th>
                  <th>错误</th>
                </tr>
              </thead>
              <tbody>
                {attempts.map((attempt) => (
                  <tr key={attempt.id}>
                    <td className="mono-id">{attempt.id}</td>
                    <td className="mono-id">{attempt.intent_id}</td>
                    <td className="mono-id">{attempt.session_id}</td>
                    <td>
                      <Badge value={attempt.phase} />
                    </td>
                    <td className="mono-id">{formatTime(attempt.started_at)}</td>
                    <td className="wrap">{attempt.error ?? "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      <Panel title="Observations" flush>
        {observations.length === 0 ? (
          <EmptyState title="尚无 observation" />
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>ID</th>
                  <th>Kind</th>
                  <th>摘要</th>
                  <th>目标</th>
                  <th>证据</th>
                  <th>创建</th>
                </tr>
              </thead>
              <tbody>
                {observations.map((observation) => (
                  <tr key={observation.id}>
                    <td className="mono-id">{observation.id}</td>
                    <td>
                      <Badge value={observation.kind} />
                    </td>
                    <td className="wrap">{observation.summary}</td>
                    <td className="mono-id">{observation.target ?? "—"}</td>
                    <td className="mono-id">{observation.evidence?.length ?? 0}</td>
                    <td className="mono-id">{formatTime(observation.created_at)}</td>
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
