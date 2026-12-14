import { useMemo, useState } from "react";
import type { GraphNode, RunGraph } from "../../api/types";
import { describePayload, shortId } from "../../components/format";
import { Badge } from "../../components/ui";
import { KIND_ORDER, layoutGraph, NODE_H, NODE_W } from "./layout";

const KIND_COLORS: Record<string, string> = {
  goal: "var(--amber)",
  hint: "var(--blue)",
  intent: "var(--accent)",
  finding: "var(--good)",
  fact: "var(--muted)",
};

const KIND_LABELS: Record<string, string> = {
  goal: "goal",
  hint: "hint",
  intent: "intent",
  finding: "finding",
  fact: "fact",
};

function nodeShape(node: GraphNode, selected: boolean) {
  const color = KIND_COLORS[node.kind] ?? "var(--muted)";
  const common = {
    fill: "var(--panel-2)",
    stroke: selected ? "var(--accent)" : color,
    strokeWidth: selected ? 2.5 : 1.2,
  } as const;
  switch (node.kind) {
    case "goal":
      return (
        <polygon
          {...common}
          points={`16,0 ${NODE_W - 16},0 ${NODE_W},${NODE_H / 2} ${NODE_W - 16},${NODE_H} 16,${NODE_H} 0,${NODE_H / 2}`}
        />
      );
    case "hint":
      return (
        <polygon
          {...common}
          points={`${NODE_W / 2},0 ${NODE_W},${NODE_H / 2} ${NODE_W / 2},${NODE_H} 0,${NODE_H / 2}`}
        />
      );
    case "finding":
      return <circle {...common} cx={NODE_W / 2} cy={NODE_H / 2} r={NODE_H / 2} />;
    case "fact":
      return <rect {...common} x={0} y={0} width={NODE_W} height={NODE_H} rx={2} />;
    default:
      return (
        <rect {...common} x={0} y={0} width={NODE_W} height={NODE_H} rx={12} />
      );
  }
}

function GraphNodeBox({
  node,
  x,
  y,
  selected,
  onSelect,
}: {
  node: GraphNode;
  x: number;
  y: number;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <g
      className={`graph-node${selected ? " selected" : ""}`}
      transform={`translate(${x} ${y})`}
      onClick={(event) => {
        event.stopPropagation();
        onSelect();
      }}
      role="button"
      tabIndex={0}
      aria-label={`${node.kind} ${node.id} ${node.state}`}
      onKeyDown={(event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          onSelect();
        }
      }}
    >
      {nodeShape(node, selected)}
      <text x={12} y={22}>
        {shortId(node.id, 24)}
      </text>
      <text x={12} y={40} className="kind-label">
        {KIND_LABELS[node.kind] ?? node.kind} · {node.state}
      </text>
    </g>
  );
}

function selectedNodeDetail(graph: RunGraph, selectedId: string | null) {
  if (!selectedId) return null;
  const node = graph.nodes.find((item) => item.id === selectedId);
  if (!node) return null;
  const incoming = graph.edges.filter((edge) => edge.to === selectedId);
  const outgoing = graph.edges.filter((edge) => edge.from === selectedId);
  return (
    <div className="graph-inspector">
      <h3>节点检查器</h3>
      <dl className="kv">
        <dt>id</dt>
        <dd className="mono">{node.id}</dd>
        <dt>kind</dt>
        <dd>{node.kind}</dd>
        <dt>state</dt>
        <dd>
          <Badge value={node.state} label={node.state} />
        </dd>
        <dt>创建时间</dt>
        <dd className="mono">{node.created_at}</dd>
        {node.source_intent_id && (
          <>
            <dt>来源 Intent</dt>
            <dd className="mono">{node.source_intent_id}</dd>
          </>
        )}
      </dl>
      {describePayload(node.payload) && (
        <>
          <h3 style={{ marginTop: 12 }}>描述 / payload</h3>
          <div className="muted wrap">{describePayload(node.payload)}</div>
        </>
      )}
      {incoming.length > 0 && (
        <>
          <h3 style={{ marginTop: 12 }}>入边 ({incoming.length})</h3>
          {incoming.map((edge, index) => (
            <div key={`in-${index}`} className="mono faint wrap">
              {shortId(edge.from, 26)} —{edge.rel}→ 此节点
            </div>
          ))}
        </>
      )}
      {outgoing.length > 0 && (
        <>
          <h3 style={{ marginTop: 12 }}>出边 ({outgoing.length})</h3>
          {outgoing.map((edge, index) => (
            <div key={`out-${index}`} className="mono faint wrap">
              此节点 —{edge.rel}→ {shortId(edge.to, 26)}
            </div>
          ))}
        </>
      )}
    </div>
  );
}

export function GraphView({
  graph,
  selectedId,
  onSelect,
}: {
  graph: RunGraph;
  selectedId?: string;
  onSelect: (id: string | null) => void;
}) {
  const layout = useMemo(
    () => layoutGraph(graph.nodes, graph.edges),
    [graph.nodes, graph.edges],
  );
  const [kindFilter, setKindFilter] = useState<string>("all");
  const [query, setQuery] = useState("");

  const visibleIds = useMemo(() => {
    const needle = query.trim().toLowerCase();
    const ids = new Set<string>();
    for (const node of graph.nodes) {
      if (kindFilter !== "all" && node.kind !== kindFilter) continue;
      if (needle) {
        const haystack = `${node.id} ${node.kind} ${node.state} ${describePayload(
          node.payload,
        )}`.toLowerCase();
        if (!haystack.includes(needle)) continue;
      }
      ids.add(node.id);
    }
    return ids;
  }, [graph.nodes, kindFilter, query]);

  const shownNodes = layout.nodes.filter((entry) =>
    visibleIds.has(entry.node.id),
  );
  const shownEdges = layout.edges.filter(
    (entry) =>
      visibleIds.has(entry.edge.from) && visibleIds.has(entry.edge.to),
  );

  return (
    <div className="stack">
      <div className="filters">
        <select
          className="select"
          value={kindFilter}
          onChange={(event) => setKindFilter(event.target.value)}
          aria-label="按节点类型过滤"
        >
          <option value="all">全部类型</option>
          {KIND_ORDER.map((kind) => (
            <option key={kind} value={kind}>
              {KIND_LABELS[kind] ?? kind}
            </option>
          ))}
        </select>
        <input
          className="input"
          placeholder="搜索节点 id / 描述"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          aria-label="搜索节点"
        />
        <span className="faint">
          {shownNodes.length}/{graph.nodes.length} 节点 · {shownEdges.length} 边
        </span>
        {graph.truncated && (
          <span className="badge warn plain">响应已截断（max_nodes）</span>
        )}
        {selectedId && (
          <button className="btn sm ghost" type="button" onClick={() => onSelect(null)}>
            清除选中
          </button>
        )}
      </div>
      {graph.nodes.length === 0 ? (
        <div className="empty">Run 尚无图节点。</div>
      ) : (
        <div className="graph-shell">
          <div className="graph-canvas">
            {shownNodes.length === 0 ? (
              <div className="empty">没有符合过滤条件的节点。</div>
            ) : (
              <svg
                width={Math.max(layout.width, 640)}
                height={Math.max(layout.height, 320)}
                role="img"
                aria-label={`探索图：${graph.nodes.length} 个节点`}
                onClick={() => onSelect(null)}
              >
                {shownEdges.map((entry, index) => {
                  const highlighted =
                    selectedId === entry.edge.from || selectedId === entry.edge.to;
                  return (
                    <g key={`edge-${index}`}>
                      <path
                        d={entry.path}
                        fill="none"
                        stroke={highlighted ? "var(--accent)" : "var(--line-strong)"}
                        strokeWidth={highlighted ? 1.6 : 1}
                      />
                      {highlighted && (
                        <text
                          x={(entry.from.x + NODE_W + entry.to.x) / 2}
                          y={(entry.from.y + entry.to.y) / 2 + NODE_H / 2 - 8}
                          fill="var(--muted)"
                          fontSize={9}
                          fontFamily="var(--font-mono)"
                          textAnchor="middle"
                        >
                          {entry.edge.rel}
                        </text>
                      )}
                    </g>
                  );
                })}
                {shownNodes.map((entry) => (
                  <GraphNodeBox
                    key={entry.node.id}
                    node={entry.node}
                    x={entry.x}
                    y={entry.y}
                    selected={selectedId === entry.node.id}
                    onSelect={() => onSelect(entry.node.id)}
                  />
                ))}
              </svg>
            )}
          </div>
          {selectedNodeDetail(graph, selectedId ?? null) ?? (
            <div className="graph-inspector">
              <h3>节点检查器</h3>
              <p className="muted" style={{ margin: 0 }}>
                点击图中节点查看状态、描述与入/出边关系。proof 方向：
                finding —proves→ goal。
              </p>
              <h3 style={{ marginTop: 14 }}>目标</h3>
              <div className="mono">
                {graph.goals_proven}/{graph.goals_total} met
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
