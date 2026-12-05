package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func graphBoard(t *testing.T) *Board {
	t.Helper()
	return NewBoard("run-1")
}

func mustNode(t *testing.T, board *Board, kind NodeKind, state NodeState, id string, at time.Time) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"id": id, "kind": string(kind)})
	node := Node{ID: id, RunID: "run-1", Kind: kind, State: state, Payload: payload, CreatedAt: at, UpdatedAt: at}
	if err := board.addNode(node); err != nil {
		t.Fatalf("add node %q: %v", id, err)
	}
}

func TestGraphNodeCreationAdvancesRevision(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	mustNode(t, board, NodeFact, NodeConfirmed, "fact-1", now)
	if board.Revision != 2 {
		t.Fatalf("revision = %d, want 2", board.Revision)
	}
	if err := board.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestGraphDuplicateNodeFailsClosed(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	payload, _ := json.Marshal(map[string]any{"dup": true})
	err := board.addNode(Node{ID: "goal-1", RunID: "run-1", Kind: NodeGoal, State: NodeOpen, Payload: payload, CreatedAt: now})
	if err == nil || !strings.Contains(err.Error(), "duplicate node") {
		t.Fatalf("err = %v, want duplicate node", err)
	}
}

func TestGraphNodeKindStatePairingIsEnforced(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	cases := []struct {
		kind  NodeKind
		state NodeState
	}{
		{NodeGoal, NodeConfirmed},
		{NodeIntent, NodeMet},
		{NodeFact, NodeRunning},
		{NodeHint, NodeDone},
	}
	for _, c := range cases {
		board := graphBoard(t)
		payload, _ := json.Marshal(map[string]any{})
		err := board.addNode(Node{ID: "n", RunID: "run-1", Kind: c.kind, State: c.state, Payload: payload, CreatedAt: now})
		if err == nil {
			t.Fatalf("kind %q accepted state %q", c.kind, c.state)
		}
	}
}

func TestGraphNodeTransitionRejectsTerminalReentry(t *testing.T) {
	cases := []struct {
		kind     NodeKind
		from, to NodeState
	}{
		{NodeGoal, NodeMet, NodeOpen},
		{NodeIntent, NodeDone, NodeOpen},
		{NodeFinding, NodeDismissed, NodeConfirmed},
		{NodeHint, NodeConsumed, NodeActive},
	}
	for _, c := range cases {
		if err := ValidateNodeTransition(c.kind, c.from, c.to); err == nil {
			t.Fatalf("kind %q allowed %s -> %s", c.kind, c.from, c.to)
		}
	}
	if err := ValidateNodeTransition(NodeGoal, NodeOpen, NodeMet); err != nil {
		t.Fatalf("goal open -> met rejected: %v", err)
	}
	if err := ValidateNodeTransition(NodeIntent, NodeRunning, NodeDone); err != nil {
		t.Fatalf("intent running -> done rejected: %v", err)
	}
}

func TestGraphStateChangeRequiresMatchingFromState(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	if err := board.updateNodeState(NodeStateChangedRecord{NodeID: "goal-1", From: NodeMet, To: NodeAbandoned, At: now}); err == nil {
		t.Fatal("state change accepted a stale from-state")
	}
	changed := now.Add(time.Second)
	if err := board.updateNodeState(NodeStateChangedRecord{NodeID: "goal-1", From: NodeOpen, To: NodeMet, Reason: "proven", At: changed}); err != nil {
		t.Fatalf("valid transition rejected: %v", err)
	}
	_, node, _ := board.findNode("goal-1")
	if node.State != NodeMet || node.Reason != "proven" {
		t.Fatalf("node = %+v", node)
	}
}

func TestGraphEdgeIsIdempotent(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeIntent, NodeRunning, "intent-1", now)
	mustNode(t, board, NodeFact, NodeConfirmed, "fact-1", now)
	edge := Edge{RunID: "run-1", From: "intent-1", Rel: EdgeYields, To: "fact-1", CreatedAt: now}
	if err := board.addEdge(edge); err != nil {
		t.Fatalf("add edge: %v", err)
	}
	revision := board.Revision
	if err := board.addEdge(edge); err != nil {
		t.Fatalf("repeat edge: %v", err)
	}
	if board.Revision != revision {
		t.Fatalf("idempotent edge advanced revision")
	}
	if len(board.Edges) != 1 {
		t.Fatalf("edges = %d, want 1", len(board.Edges))
	}
}

func TestGraphEdgeRejectsUnknownEndpointsAndSelfLoops(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	if err := board.addEdge(Edge{RunID: "run-1", From: "goal-1", Rel: EdgeYields, To: "missing", CreatedAt: now}); err != nil {
		t.Fatalf("addEdge permits dangling endpoints; Validate must reject: %v", err)
	}
	if err := board.Validate(); err == nil || !strings.Contains(err.Error(), "missing node") {
		t.Fatalf("err = %v, want missing node", err)
	}
	board2 := graphBoard(t)
	mustNode(t, board2, NodeGoal, NodeOpen, "goal-1", now)
	if err := board2.addEdge(Edge{RunID: "run-1", From: "goal-1", Rel: EdgeYields, To: "goal-1", CreatedAt: now}); err == nil {
		t.Fatal("self loop accepted")
	}
}

func TestGraphEdgeRelationIsValidated(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	mustNode(t, board, NodeFact, NodeConfirmed, "fact-1", now)
	err := board.addEdge(Edge{RunID: "run-1", From: "fact-1", Rel: EdgeRel("explains"), To: "goal-1", CreatedAt: now})
	if err == nil || !strings.Contains(err.Error(), "unknown edge relation") {
		t.Fatalf("err = %v, want unknown edge relation", err)
	}
}

func TestGraphReplayReproducesBoard(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	board := graphBoard(t)
	mustNode(t, board, NodeGoal, NodeOpen, "goal-1", now)
	mustNode(t, board, NodeIntent, NodeRunning, "intent-1", now)
	mustNode(t, board, NodeFact, NodeConfirmed, "fact-1", now)
	if err := board.addEdge(Edge{RunID: "run-1", From: "intent-1", Rel: EdgeYields, To: "fact-1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	_, goal, _ := board.findNode("goal-1")
	_, intent, _ := board.findNode("intent-1")
	_, fact, _ := board.findNode("fact-1")
	edge := board.Edges[0]
	if err := board.updateNodeState(NodeStateChangedRecord{NodeID: "goal-1", From: NodeOpen, To: NodeMet, Reason: "proven", At: now}); err != nil {
		t.Fatal(err)
	}

	records := []Record{
		{Type: RecordNodeCreated, Payload: mustJSON(t, NodeCreatedRecord{Node: goal})},
		{Type: RecordNodeCreated, Payload: mustJSON(t, NodeCreatedRecord{Node: intent})},
		{Type: RecordNodeCreated, Payload: mustJSON(t, NodeCreatedRecord{Node: fact})},
		{Type: RecordEdgeCreated, Payload: mustJSON(t, EdgeCreatedRecord{Edge: edge})},
		{Type: RecordNodeStateChanged, Payload: mustJSON(t, NodeStateChangedRecord{NodeID: "goal-1", From: NodeOpen, To: NodeMet, Reason: "proven", At: now})},
	}
	replayed := NewBoard("run-1")
	for _, record := range records {
		record.RunID = "run-1"
		record.SchemaVersion = 1
		if err := replayed.Apply(record); err != nil {
			t.Fatalf("apply %s: %v", record.Type, err)
		}
	}
	if replayed.Revision != board.Revision {
		t.Fatalf("replayed revision = %d, want %d", replayed.Revision, board.Revision)
	}
	_, replayedGoal, ok := replayed.findNode("goal-1")
	if !ok || replayedGoal.State != NodeMet || replayedGoal.Reason != "proven" {
		t.Fatalf("replayed goal = %+v", replayedGoal)
	}
	if err := replayed.Validate(); err != nil {
		t.Fatalf("replayed board invalid: %v", err)
	}
}

// mustJSON encodes one record payload for replay.
func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := CanonicalJSON(value)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	return data
}

func TestGraphNodePayloadMustBeValidJSON(t *testing.T) {
	board := graphBoard(t)
	now := time.Unix(100, 0).UTC()
	err := board.addNode(Node{ID: "goal-1", RunID: "run-1", Kind: NodeGoal, State: NodeOpen, Payload: json.RawMessage(`{`), CreatedAt: now})
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err = %v, want invalid JSON", err)
	}
}
