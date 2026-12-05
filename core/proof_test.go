package core

import (
	"testing"
	"time"
)

// graphNodeRecord builds a NodeCreated record whose payload names claimID (when
// non-empty).
func graphNodeRecord(t *testing.T, id string, kind NodeKind, state NodeState, claimID string, at time.Time) boardRecord {
	t.Helper()
	var payload []byte
	if claimID != "" {
		encoded, err := CanonicalJSON(map[string]any{"claim_id": claimID, "description": id})
		if err != nil {
			t.Fatal(err)
		}
		payload = encoded
	}
	return boardRecord{RecordNodeCreated, NodeCreatedRecord{Node: Node{
		ID: id, RunID: "run-1", Kind: kind, State: state,
		Payload: payload, CreatedAt: at, UpdatedAt: at,
	}}}
}

// proofRecords builds a valid board with an origin fact, a goal, the concluded
// intent, a confirmed finding node for claim-1, and the supplied tail records.
func proofRecords(t *testing.T, artifact Artifact, tail ...boardRecord) []boardRecord {
	t.Helper()
	at := time.Unix(1, 0).UTC()
	records := validBoardRecords(artifact)
	records = append(records,
		graphNodeRecord(t, "origin", NodeFact, NodeConfirmed, "origin", at),
		graphNodeRecord(t, "goal", NodeGoal, NodeOpen, "goal", at),
		graphNodeRecord(t, "intent-1", NodeIntent, NodeDone, "", at),
		graphNodeRecord(t, "claim-1", NodeFinding, NodeConfirmed, "claim-1", at),
	)
	return append(records, tail...)
}

func TestGoalMetAcceptsConfirmedProvenance(t *testing.T) {
	artifact := testArtifact()
	at := time.Unix(1, 0).UTC()
	records := proofRecords(t, artifact, boardRecord{RecordGoalMet, GoalMetRecord{
		GoalID: "goal", EvidenceID: "claim-1", At: at,
	}})
	board := NewBoard("run-1")
	if err := board.ApplyAll(boardChain(t, "run-1", records)); err != nil {
		t.Fatal(err)
	}
	if !board.GoalsMet() {
		t.Fatal("valid proof did not mark the goal met")
	}
}

func TestGoalMetRejectsNonEvidenceSource(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	cases := []struct {
		name  string
		from  string
		extra *boardRecord
	}{
		{name: "origin fact", from: "origin"},
		{name: "hint", from: "hint-1", extra: func() *boardRecord {
			record := graphNodeRecord(t, "hint-1", NodeHint, NodeActive, "", at)
			return &record
		}()},
		{name: "intent", from: "intent-1"},
		{name: "goal itself", from: "goal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			records := proofRecords(t, testArtifact())
			if tc.extra != nil {
				records = append(records, *tc.extra)
			}
			records = append(records, boardRecord{RecordGoalMet, GoalMetRecord{
				GoalID: "goal", EvidenceID: tc.from, At: at,
			}})
			if err := NewBoard("run-1").ApplyAll(boardChain(t, "run-1", records)); err == nil {
				t.Fatalf("goal met accepted a %s proof source", tc.name)
			}
		})
	}
}

func TestGoalMetRejectsProvenanceLessEvidence(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	board := &Board{
		RunID: "run-1",
		Claims: []Claim{{
			ID: "claim-1", RunID: "run-1", TaskID: "task-1", Kind: ClaimFinding,
			Description: "found", CreatedAt: at,
		}},
		Nodes: []Node{
			{ID: "goal", RunID: "run-1", Kind: NodeGoal, State: NodeOpen, CreatedAt: at, UpdatedAt: at},
			{ID: "claim-1", RunID: "run-1", Kind: NodeFinding, State: NodeConfirmed,
				Payload: mustJSON(t, map[string]any{"claim_id": "claim-1"}), CreatedAt: at, UpdatedAt: at},
		},
	}
	if err := board.markGoalMet(GoalMetRecord{GoalID: "goal", EvidenceID: "claim-1", At: at}); err == nil {
		t.Fatal("goal met accepted evidence with no observations or artifacts")
	}
}

func TestGoalMetRequiresConfirmedEvidence(t *testing.T) {
	t.Helper()
	artifact := testArtifact()
	at := time.Unix(1, 0).UTC()
	records := validBoardRecords(artifact)
	records = append(records,
		graphNodeRecord(t, "origin", NodeFact, NodeConfirmed, "origin", at),
		graphNodeRecord(t, "goal", NodeGoal, NodeOpen, "goal", at),
		graphNodeRecord(t, "intent-1", NodeIntent, NodeDone, "", at),
		graphNodeRecord(t, "claim-1", NodeFinding, NodeCandidate, "claim-1", at),
		boardRecord{RecordGoalMet, GoalMetRecord{GoalID: "goal", EvidenceID: "claim-1", At: at}},
	)
	if err := NewBoard("run-1").ApplyAll(boardChain(t, "run-1", records)); err == nil {
		t.Fatal("goal met accepted a candidate-state evidence node")
	}
}

func TestBoardRejectsDirectProvesEdgeInjection(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	for _, from := range []string{"origin", "hint-1", "goal"} {
		artifact := testArtifact()
		records := validBoardRecords(artifact)
		records = append(records,
			graphNodeRecord(t, "origin", NodeFact, NodeConfirmed, "origin", at),
			graphNodeRecord(t, "hint-1", NodeHint, NodeActive, "", at),
			graphNodeRecord(t, "goal", NodeGoal, NodeOpen, "goal", at),
			graphNodeRecord(t, "claim-1", NodeFinding, NodeConfirmed, "claim-1", at),
			boardRecord{RecordEdgeCreated, EdgeCreatedRecord{Edge: Edge{
				RunID: "run-1", From: from, Rel: EdgeProves, To: "goal", CreatedAt: at,
			}}},
		)
		if err := NewBoard("run-1").ApplyAll(boardChain(t, "run-1", records)); err == nil {
			t.Fatalf("direct proves edge from %q was accepted", from)
		}
	}
}

func TestGoalsMetRequiresValidProvesEdge(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	claimID := mustJSON(t, map[string]any{"claim_id": "claim-1"})
	board := &Board{
		RunID: "run-1",
		Claims: []Claim{{
			ID: "claim-1", RunID: "run-1", TaskID: "task-1", Kind: ClaimFinding,
			Description: "found", ObservationIDs: []string{"obs-1"}, CreatedAt: at,
		}, {
			ID: "origin", RunID: "run-1", TaskID: "task-1", Kind: ClaimOrigin,
			Description: "objective", CreatedAt: at,
		}},
		Nodes: []Node{
			{ID: "goal", RunID: "run-1", Kind: NodeGoal, State: NodeMet, CreatedAt: at, UpdatedAt: at},
			{ID: "origin", RunID: "run-1", Kind: NodeFact, State: NodeConfirmed,
				Payload: mustJSON(t, map[string]any{"claim_id": "origin"}), CreatedAt: at, UpdatedAt: at},
			{ID: "claim-1", RunID: "run-1", Kind: NodeFinding, State: NodeConfirmed,
				Payload: claimID, CreatedAt: at, UpdatedAt: at},
		},
		Edges: []Edge{{
			RunID: "run-1", From: "origin", Rel: EdgeProves, To: "goal", CreatedAt: at,
		}},
	}
	if board.GoalsMet() {
		t.Fatal("GoalsMet trusted a proves edge from the origin fact")
	}
	board.Edges[0].From = "claim-1"
	if !board.GoalsMet() {
		t.Fatal("GoalsMet rejected a valid proves edge")
	}
}

func TestReplayRejectsInvalidProofRecords(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	artifact := testArtifact()
	cases := map[string]boardRecord{
		"origin-based goal met": {RecordGoalMet, GoalMetRecord{GoalID: "goal", EvidenceID: "origin", At: at}},
		"self goal met":         {RecordGoalMet, GoalMetRecord{GoalID: "goal", EvidenceID: "goal", At: at}},
		"hint edge": {RecordEdgeCreated, EdgeCreatedRecord{Edge: Edge{
			RunID: "run-1", From: "intent-1", Rel: EdgeProves, To: "goal", CreatedAt: at,
		}}},
	}
	for name, tail := range cases {
		t.Run(name, func(t *testing.T) {
			records := proofRecords(t, artifact, tail)
			if err := NewBoard("run-1").ApplyAll(boardChain(t, "run-1", records)); err == nil {
				t.Fatalf("replay accepted %s", name)
			}
		})
	}
}

func TestNormalizeResumeReopensIntentNodes(t *testing.T) {
	at := time.Unix(1, 0).UTC()
	records := boardChain(t, "run-1", []boardRecord{
		{RecordClaimCreated, ClaimCreatedRecord{Claim: Claim{ID: "origin", RunID: "run-1", TaskID: "task-1", Kind: ClaimOrigin, Description: "goal", CreatedAt: at}}},
		{RecordIntentProposed, IntentProposedRecord{Intent: Intent{ID: "intent-1", RunID: "run-1", FromClaimIDs: []string{"origin"}, Description: "probe", State: IntentOpen, CreatedAt: at}}},
		{RecordIntentClaimed, IntentClaimedRecord{IntentID: "intent-1", ExecutorID: "executor", At: at}},
		graphNodeRecord(t, "intent-1", NodeIntent, NodeRunning, "", at),
		{RecordRunResumed, RunResumedRecord{HeadSeq: 4, Normalizations: ResumeNormalizations}},
		{RecordRunResumed, RunResumedRecord{HeadSeq: 5, Normalizations: ResumeNormalizations}},
	})
	board := NewBoard("run-1")
	if err := board.ApplyAll(records); err != nil {
		t.Fatal(err)
	}
	// Four board-changing setup records plus one resume revision; the second
	// resume changes nothing.
	if board.Revision != 5 {
		t.Fatalf("revision = %d, want 5", board.Revision)
	}
	if board.Intents[0].State != IntentOpen {
		t.Fatalf("intent = %+v", board.Intents[0])
	}
	_, node, ok := board.findNode("intent-1")
	if !ok || node.State != NodeOpen {
		t.Fatalf("intent node = %+v, want open", node)
	}
}
