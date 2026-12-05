package engine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
)

func graphNodes() []core.Node {
	return []core.Node{
		{ID: "goal", RunID: "run", Kind: core.NodeGoal, State: core.NodeOpen,
			Payload: []byte(`{"description":"take the flag"}`)},
		{ID: "origin", RunID: "run", Kind: core.NodeFact, State: core.NodeConfirmed,
			Payload: []byte(`{"description":"target scope"}`)},
		{ID: "intent-1", RunID: "run", Kind: core.NodeIntent, State: core.NodeRunning,
			Payload: []byte(`{"description":"probe login"}`)},
		{ID: "claim-1", RunID: "run", Kind: core.NodeFinding, State: core.NodeConfirmed,
			SourceIntentID: "intent-1", Payload: []byte(`{"description":"SQLi in login"}`)},
	}
}

func graphEdges() []core.Edge {
	return []core.Edge{
		{RunID: "run", From: "origin", Rel: core.EdgeDerivedFrom, To: "intent-1"},
		{RunID: "run", From: "intent-1", Rel: core.EdgeYields, To: "claim-1"},
		{RunID: "run", From: "claim-1", Rel: core.EdgeProves, To: "goal"},
	}
}

func TestRenderGraphContextShowsEveryNodeAndRelation(t *testing.T) {
	rendered := renderGraphContext(graphNodes(), graphEdges())
	for _, want := range []string{"goal", "intent-1", "claim-1", "origin", "take the flag", "SQLi in login"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered graph missing %q:\n%s", want, rendered)
		}
	}
	if !strings.Contains(rendered, "yields") || !strings.Contains(rendered, "proves") {
		t.Fatalf("rendered graph missing edge relations:\n%s", rendered)
	}
}

func TestRenderGraphContextPutsGoalsFirst(t *testing.T) {
	rendered := renderGraphContext(graphNodes(), graphEdges())
	goalAt := strings.Index(rendered, "- goal")
	intentAt := strings.Index(rendered, "- intent-1")
	if goalAt < 0 || intentAt < 0 || goalAt > intentAt {
		t.Fatalf("goals should render before intents:\n%s", rendered)
	}
}

func TestRenderGraphContextEmptyGraphRendersNothing(t *testing.T) {
	if got := renderGraphContext(nil, nil); got != "" {
		t.Fatalf("empty graph rendered %q, want empty", got)
	}
}

func TestRenderGraphContextHidesDanglingEdgeTargets(t *testing.T) {
	nodes := []core.Node{{ID: "goal", RunID: "run", Kind: core.NodeGoal, State: core.NodeOpen}}
	edges := []core.Edge{{RunID: "run", From: "goal", Rel: core.EdgeSpawns, To: "missing-intent"}}
	rendered := renderGraphContext(nodes, edges)
	if strings.Contains(rendered, "-spawns->missing-intent") {
		t.Fatalf("dangling edge target leaked into node line:\n%s", rendered)
	}
}

func TestGraphContextCountsPrioritizesBeforeTruncating(t *testing.T) {
	base := time.Unix(1, 0).UTC()
	nodes := make([]core.Node, 0, 87)
	for i := 0; i < 85; i++ {
		nodes = append(nodes, core.Node{
			ID: fmt.Sprintf("fact-%03d", i), RunID: "run", Kind: core.NodeFact,
			State: core.NodeConfirmed, CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	nodes = append(nodes,
		core.Node{ID: "hint-new", RunID: "run", Kind: core.NodeHint, State: core.NodeActive,
			CreatedAt: base.Add(1000 * time.Second)},
		core.Node{ID: "finding-new", RunID: "run", Kind: core.NodeFinding, State: core.NodeConfirmed,
			CreatedAt: base.Add(1001 * time.Second)},
	)
	candidates, kept, dropped := GraphContextCounts(nodes)
	if candidates != 87 || kept != 80 || dropped != 7 {
		t.Fatalf("counts = %d/%d/%d, want 87/80/7", candidates, kept, dropped)
	}
	rendered := renderGraphContext(nodes, nil)
	if !strings.Contains(rendered, "hint-new") || !strings.Contains(rendered, "finding-new") {
		t.Fatalf("late hint or finding dropped before prioritization:\n%s", rendered)
	}
	if strings.Contains(rendered, "fact-000") {
		t.Fatalf("oldest fact retained while newer nodes were dropped:\n%s", rendered)
	}
	if !strings.Contains(rendered, "fact-084") {
		t.Fatalf("newest fact was dropped:\n%s", rendered)
	}
}

func TestRenderGraphContextKeepsNewestWithinKind(t *testing.T) {
	base := time.Unix(1, 0).UTC()
	nodes := make([]core.Node, 0, 81)
	for i := 0; i < 81; i++ {
		nodes = append(nodes, core.Node{
			ID: fmt.Sprintf("fact-%03d", i), RunID: "run", Kind: core.NodeFact,
			State: core.NodeConfirmed, CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	rendered := renderGraphContext(nodes, nil)
	if strings.Contains(rendered, "fact-000") {
		t.Fatalf("oldest fact retained:\n%s", rendered)
	}
	if !strings.Contains(rendered, "fact-080") {
		t.Fatalf("newest fact dropped:\n%s", rendered)
	}
}

func TestReasonPromptCarriesGraph(t *testing.T) {
	req := ReasonRequest{
		Task:  core.Task{ID: "task-1", Objective: "bounded objective"},
		Nodes: graphNodes(), Edges: graphEdges(),
		CanCreateIntent: true, FreeSlots: 1,
	}
	prompt, err := DefaultReasonStrategy().Prompt(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Exploration graph") || !strings.Contains(prompt, "SQLi in login") {
		t.Fatalf("reason prompt does not carry the graph:\n%s", prompt)
	}
}

func TestExplorePromptCarriesGraph(t *testing.T) {
	req := ExploreRequest{
		Intent: core.Intent{ID: "intent-1", Description: "probe"},
		Task:   core.Task{ID: "task-1", Objective: "test"},
		Nodes:  graphNodes(), Edges: graphEdges(),
	}
	prompt, err := DefaultExploreStrategy().ExecutePrompt(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Exploration graph") || !strings.Contains(prompt, "SQLi in login") {
		t.Fatalf("explore prompt does not carry the graph:\n%s", prompt)
	}
}
