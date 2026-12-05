package engine

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/red-copilot/harness/core"
)

// graphRenderLimits bounds how much of the exploration graph one prompt may
// carry. The kernel owns these numbers: they protect the model context window,
// not the model's reasoning, so they are policy rather than an invariant.
const (
	defaultGraphNodes = 80
	defaultGraphEdges = 200
	maxGraphLineRunes = 320
)

// renderGraphContext renders the exploration graph as a compact, readable
// trail. Rendering is deterministic because it must be stable across retries
// and cheap enough to run every planning round; the content it shows is the
// model's own prior output, so the model reads its reasoning back rather than
// a kernel-authored summary.
//
// Ordering is by node kind, then newest first, so a truncated view keeps the
// most decision-relevant and most recent nodes.
func renderGraphContext(nodes []core.Node, edges []core.Edge) string {
	if len(nodes) == 0 && len(edges) == 0 {
		return ""
	}
	shownNodes, truncated := selectGraphNodes(nodes)
	ids := make(map[string]struct{}, len(shownNodes))
	for _, node := range shownNodes {
		ids[node.ID] = struct{}{}
	}

	incident := indexIncidentEdges(edges)

	var out strings.Builder
	out.WriteString("Exploration graph (your reasoning trail so far). Node lines are `id kind state [edges]`:\n")
	for _, node := range shownNodes {
		fmt.Fprintf(&out, "- %s %s %s", node.ID, node.Kind, node.State)
		if node.SourceIntentID != "" {
			fmt.Fprintf(&out, " from_intent=%s", node.SourceIntentID)
		}
		if node.Reason != "" {
			fmt.Fprintf(&out, " reason=%s", truncateUTF8(node.Reason, 160))
		}
		if label := nodeLabel(node); label != "" {
			fmt.Fprintf(&out, " | %s", truncateUTF8(label, maxGraphLineRunes))
		}
		if rels := nodeRelations(node.ID, incident, ids); rels != "" {
			fmt.Fprintf(&out, " [%s]", rels)
		}
		out.WriteByte('\n')
	}

	// Edges whose endpoints were both shown are already summarised on the node
	// lines; only print orphaned relations so the model is never shown an edge
	// whose target it cannot resolve.
	var orphans []core.Edge
	for _, edge := range edges {
		if _, ok := ids[edge.From]; !ok {
			orphans = append(orphans, edge)
		} else if _, ok := ids[edge.To]; !ok {
			orphans = append(orphans, edge)
		}
	}
	if len(orphans) > 0 {
		out.WriteString("Edges to nodes not listed above (target omitted from this view):\n")
		for i, edge := range orphans {
			if i >= defaultGraphEdges {
				break
			}
			fmt.Fprintf(&out, "- %s --%s--> %s\n", edge.From, edge.Rel, edge.To)
		}
	}
	if truncated > 0 {
		fmt.Fprintf(&out, "(%d more node(s) are recorded in the run journal but omitted here for context size.)\n", truncated)
	}
	return out.String()
}

// prioritizedGraphNodes orders nodes by decision relevance before any budget is
// applied: goals first, then hints, intents, findings and facts; within a kind
// the newest nodes come first, with ID as a deterministic tie-break.
func prioritizedGraphNodes(nodes []core.Node) []core.Node {
	out := append([]core.Node(nil), nodes...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return kindRank(out[i].Kind) < kindRank(out[j].Kind)
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// selectGraphNodes applies the node budget after prioritization, never before,
// so a late hint or finding cannot be dropped in favour of older facts.
func selectGraphNodes(nodes []core.Node) ([]core.Node, int) {
	prioritized := prioritizedGraphNodes(nodes)
	if len(prioritized) <= defaultGraphNodes {
		return prioritized, 0
	}
	return prioritized[:defaultGraphNodes], len(nodes) - defaultGraphNodes
}

// GraphContextCounts reports the node budget the renderer would use for a
// prompt so the kernel can journal the same truncation the model sees.
func GraphContextCounts(nodes []core.Node) (candidates, kept, dropped int) {
	shown, dropped := selectGraphNodes(nodes)
	return len(nodes), len(shown), dropped
}

// kindRank puts goals first, then hints, then the work trail, so a truncated
// view keeps the most decision-relevant nodes.
func kindRank(kind core.NodeKind) int {
	switch kind {
	case core.NodeGoal:
		return 0
	case core.NodeHint:
		return 1
	case core.NodeIntent:
		return 2
	case core.NodeFinding:
		return 3
	case core.NodeFact:
		return 4
	default:
		return 5
	}
}

// nodeLabel extracts the human-readable payload description. Payload is stored
// verbatim and never interpreted, so an unparseable payload simply contributes
// no label instead of failing the turn.
func nodeLabel(node core.Node) string {
	if len(node.Payload) == 0 {
		return ""
	}
	var payload struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(node.Payload, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Description)
}

// incidentEdge is one endpoint of an edge as seen from a node.
type incidentEdge struct {
	rel      core.EdgeRel
	other    string
	outgoing bool
}

// indexIncidentEdges groups edges by endpoint so relations render in one pass
// instead of scanning every edge for every shown node.
func indexIncidentEdges(edges []core.Edge) map[string][]incidentEdge {
	index := make(map[string][]incidentEdge, len(edges)*2)
	for _, edge := range edges {
		index[edge.From] = append(index[edge.From], incidentEdge{rel: edge.Rel, other: edge.To, outgoing: true})
		index[edge.To] = append(index[edge.To], incidentEdge{rel: edge.Rel, other: edge.From})
	}
	return index
}

// nodeRelations summarises the edges incident to one node using short arrow
// notation so the whole trail fits in a prompt.
func nodeRelations(id string, incident map[string][]incidentEdge, visible map[string]struct{}) string {
	var parts []string
	for _, edge := range incident[id] {
		if _, ok := visible[edge.other]; !ok {
			continue
		}
		if edge.outgoing {
			parts = append(parts, fmt.Sprintf("-%s->%s", edge.rel, edge.other))
		} else {
			parts = append(parts, fmt.Sprintf("<-%s-%s", edge.rel, edge.other))
		}
	}
	return strings.Join(parts, " ")
}
