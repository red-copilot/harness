import type { Board } from "../../api/types";
import { Badge, Panel } from "../../components/ui";
import { describePayload, formatDateTime, shortId } from "../../components/format";

export function BoardView({ board }: { board: Board }) {
  return (
    <div className="stack">
      <Panel title="Claims" hint={`${board.claims.length} 条 · revision ${board.revision}`} flush>
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th>id</th>
                <th>kind</th>
                <th>描述</th>
                <th>source intent</th>
                <th>observations</th>
                <th>artifacts</th>
              </tr>
            </thead>
            <tbody>
              {board.claims.length === 0 ? (
                <tr>
                  <td colSpan={6} className="faint">
                    尚无 claim。
                  </td>
                </tr>
              ) : (
                board.claims.map((claim) => (
                  <tr key={claim.id}>
                    <td className="mono">{shortId(claim.id, 24)}</td>
                    <td>
                      <Badge value={claim.kind} label={claim.kind} tone="plain" />
                    </td>
                    <td className="wrap">{claim.description}</td>
                    <td className="mono faint">{shortId(claim.source_intent_id || "", 20)}</td>
                    <td className="mono faint">{(claim.observation_ids ?? []).length}</td>
                    <td className="mono faint">{(claim.artifact_ids ?? []).length}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </Panel>

      <div className="grid-2">
        <Panel title="Intents" flush>
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>state</th>
                  <th>class</th>
                  <th>描述</th>
                  <th>target</th>
                </tr>
              </thead>
              <tbody>
                {board.intents.length === 0 ? (
                  <tr>
                    <td colSpan={4} className="faint">
                      尚无 intent。
                    </td>
                  </tr>
                ) : (
                  board.intents.map((intent) => (
                    <tr key={intent.id}>
                      <td>
                        <Badge value={intent.state} label={intent.state} />
                      </td>
                      <td className="mono faint">{intent.class || "—"}</td>
                      <td className="wrap">{intent.description}</td>
                      <td className="mono faint">{intent.target || "—"}</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </Panel>

        <Panel title="Attempts" flush>
          <div className="table-wrap">
            <table className="data">
              <thead>
                <tr>
                  <th>phase</th>
                  <th>session</th>
                  <th>开始</th>
                  <th>结束</th>
                </tr>
              </thead>
              <tbody>
                {board.attempts.length === 0 ? (
                  <tr>
                    <td colSpan={4} className="faint">
                      尚无 attempt。
                    </td>
                  </tr>
                ) : (
                  board.attempts.map((attempt) => (
                    <tr key={attempt.id}>
                      <td>
                        <Badge value={attempt.phase} label={attempt.phase} />
                      </td>
                      <td className="mono">{attempt.session_id}</td>
                      <td className="mono faint">{formatDateTime(attempt.started_at)}</td>
                      <td className="mono faint">{formatDateTime(attempt.finished_at)}</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </Panel>
      </div>

      <Panel title="Observations" hint={`${board.observations.length} 条`} flush>
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th>id</th>
                <th>kind</th>
                <th>summary</th>
                <th>target</th>
                <th>facts</th>
                <th>evidence</th>
              </tr>
            </thead>
            <tbody>
              {board.observations.length === 0 ? (
                <tr>
                  <td colSpan={6} className="faint">
                    尚无 observation。
                  </td>
                </tr>
              ) : (
                board.observations.map((observation) => (
                  <tr key={observation.id}>
                    <td className="mono">{shortId(observation.id, 22)}</td>
                    <td className="mono faint">{observation.kind}</td>
                    <td className="wrap">{observation.summary}</td>
                    <td className="mono faint">{observation.target || "—"}</td>
                    <td className="mono faint">{(observation.facts ?? []).length}</td>
                    <td className="mono faint">{(observation.evidence ?? []).length}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </Panel>

      <Panel title="Graph nodes / edges" flush>
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th>kind</th>
                <th>state</th>
                <th>id</th>
                <th>描述</th>
              </tr>
            </thead>
            <tbody>
              {board.nodes.map((node) => (
                <tr key={node.id}>
                  <td className="mono">{node.kind}</td>
                  <td>
                    <Badge value={node.state} label={node.state} />
                  </td>
                  <td className="mono">{shortId(node.id, 24)}</td>
                  <td className="wrap">{describePayload(node.payload)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="panel-body muted" style={{ borderTop: "1px solid var(--line)" }}>
          {board.edges.length === 0
            ? "尚无图边。"
            : board.edges.map((edge, index) => (
                <div key={index} className="mono" style={{ fontSize: 11 }}>
                  {shortId(edge.from, 20)} —{edge.rel}→ {shortId(edge.to, 20)}
                </div>
              ))}
        </div>
      </Panel>
    </div>
  );
}
