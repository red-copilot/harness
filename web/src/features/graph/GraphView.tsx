import { useMemo, useState, type PointerEvent as ReactPointerEvent } from "react";
import type { GraphNode, RunGraph } from "../../api/types";
import { describePayload, shortId } from "../../components/format";
import { Badge, EmptyState, Panel } from "../../components/ui";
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
      return <rect {...common} x={0} y={0} width={NODE_W} height={NODE_H} rx={12} />;
  }
}

function GraphNodeBox({
  node,
  selected,
  onSelect,
}: {
  node: GraphNode;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <g
      className={`graph-node${selected ? " selected" : ""}`}
      transform="translate(0 0)"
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
        {shortId(node.id, 21)}
      </text>
      <text x={12} y={40} className="kind-label">
        {KIND_LABELS[node.kind] ?? node.kind} · {node.state}
      </text>
    </g>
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
  const [kinds, setKinds] = useState<string[]>(KIND_ORDER);
  const [search, setSearch] = useState("");
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [drag, setDrag] = useState<{ x: number; y: number } | null>(null);

  const layout = useMemo(() => {
    const needle = search.trim().toLowerCase();
    const visible = graph.nodes.filter((node) => {
      if (!kinds.includes(node.kind)) return false;
      if (!needle) return true;
      return (
        node.id.toLowerCase().includes(needle) ||
        describePayload(node.payload).toLowerCase().includes(needle) ||
        node.state.toLowerCase().includes(needle)
      );
    });
    const visibleIds = new Set(visible.map((node) => node.id));
    const edges = graph.edges.filter((edge) => visibleIds.has(edge.from) && visibleIds.has(edge.to));
    return layoutGraph(visible, edges);
  }, [graph, kinds, search]);

  const selected = selectedId ? layout.byId[selectedId]?.node : undefined;
  const incident = selectedId
    ? layout.edges.filter((edge) => edge.edge.from === selectedId || edge.edge.to === selectedId)
    : [];

  const toggleKind = (kind: string) => {
    setKinds((current) =>
      current.includes(kind) ? current.filter((value) => value !== kind) : [...current, kind],
    );
  };

  const onPointerDown = (event: ReactPointerEvent<SVGSVGElement>) => {
    setDrag({ x: event.clientX - pan.x, y: event.clientY - pan.y });
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const onPointerMove = (event: ReactPointerEvent<SVGSVGElement>) => {
    if (!drag) return;
    setPan({ x: event.clientX - drag.x, y: event.clientY - drag.y });
  };
  const onPointerUp = () => setDrag(null);

  return (
    <div className="stack">
      <div className="toolbar">
        <input
          className="input"
          style={{ minWidth: 200 }}
          placeholder="搜索节点、状态或描述"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          aria-label="搜索探索图"
        />
        {KIND_ORDER.map((kind) => (
          <button
            key={kind}
            className="chip-toggle"
            aria-pressed={kinds.includes(kind)}
            onClick={() => toggleKind(kind)}
          >
            {KIND_LABELS[kind]}
          </button>
        ))}
        <span className="grow" />
        <button className="btn ghost" aria-label="缩小" onClick={() => setZoom((value) => Math.max(0.4, value - 0.1))}>
          −
        </button>
        <span className="mono-id">{Math.round(zoom * 100)}%</span>
        <button className="btn ghost" aria-label="放大" onClick={() => setZoom((value) => Math.min(2.5, value + 0.1))}>
          +
        </button>
        <button
          className="btn"
          onClick={() => {
            setZoom(1);
            setPan({ x: 0, y: 0 });
          }}
        >
          适应
        </button>
      </div>

      <div className="split">
        <div className="graph-shell">
          {layout.nodes.length === 0 ? (
            <EmptyState title="尚无探索节点" hint="Run 产生规划或发现后，图谱会在这里展开。" />
          ) : (
            <svg
              className="graph-viewport"
              viewBox={`0 0 ${layout.width} ${layout.height}`}
              role="img"
              aria-label="探索图"
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={onPointerUp}
              onPointerLeave={onPointerUp}
              onClick={() => onSelect(null)}
            >
              <defs>
                <marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto">
                  <path d="M 0 0 L 10 5 L 0 10 z" fill="var(--line-strong)" />
                </marker>
              </defs>
              <g transform={`translate(${pan.x} ${pan.y}) scale(${zoom})`}>
                {layout.edges.map((routed, index) => {
                  const hot =
                    selectedId !== undefined &&
                    (routed.edge.from === selectedId || routed.edge.to === selectedId);
                  return (
                    <path
                      key={`${routed.edge.from}-${routed.edge.rel}-${routed.edge.to}-${index}`}
                      className={`graph-edge${hot ? " hot" : ""}`}
                      d={routed.path}
                      markerEnd="url(#arrow)"
                    />
                  );
                })}
                {layout.nodes.map((positioned) => (
                  <g key={positioned.node.id} transform={`translate(${positioned.x} ${positioned.y})`}>
                    <GraphNodeBox
                      node={positioned.node}
                      selected={positioned.node.id === selectedId}
                      onSelect={() => onSelect(positioned.node.id)}
                    />
                  </g>
                ))}
              </g>
            </svg>
          )}
          <div className="edge-legend">
            {KIND_ORDER.map((kind) => (
              <span key={kind} className="legend-chip">
                <span className="legend-dot" style={{ background: KIND_COLORS[kind] }} /> {KIND_LABELS[kind]}
              </span>
            ))}
            <span style={{ marginLeft: "auto" }}>
              {layout.nodes.length} 节点 / {layout.edges.length} 边
              {graph.truncated ? " · 已截断" : ""}
            </span>
          </div>
        </div>

        <div className="inspector">
          <Panel title="节点检查器">
            {selected ? (
              <div className="stack" style={{ gap: 12 }}>
                <div className="row">
                  <Badge value={selected.state} />
                  <Badge value={selected.kind} tone="accent" />
                </div>
                <dl className="kv">
                  <dt>ID</dt>
                  <dd>{selected.id}</dd>
                  <dt>来源 Intent</dt>
                  <dd>{selected.source_intent_id ?? "—"}</dd>
                  <dt>创建</dt>
                  <dd>{selected.created_at}</dd>
                  <dt>描述</dt>
                  <dd>{describePayload(selected.payload) || "—"}</dd>
                  <dt>原因</dt>
                  <dd>{selected.reason ?? "—"}</dd>
                </dl>
                <div>
                  <div className="stat-label" style={{ marginBottom: 6 }}>
                    关联边
                  </div>
                  {incident.length === 0 && <span style={{ color: "var(--faint)" }}>无</span>}
                  <div className="stack" style={{ gap: 4 }}>
                    {incident.map((routed, index) => (
                      <span key={index} className="mono-id">
                        {routed.edge.from} —{routed.edge.rel}→ {routed.edge.to}
                      </span>
                    ))}
                  </div>
                </div>
              </div>
            ) : (
              <p style={{ color: "var(--muted)" }}>点击图中节点查看详情。拖动可平移，使用 +/− 缩放。</p>
            )}
          </Panel>
        </div>
      </div>
    </div>
  );
}
