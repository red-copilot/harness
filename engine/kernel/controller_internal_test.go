package kernel

import (
	"testing"

	"github.com/red-copilot/harness/core"
)

func goalCandidateBoard() core.Board {
	payload := func(claimID string) []byte {
		return []byte(`{"claim_id":"` + claimID + `"}`)
	}
	return core.Board{
		RunID: "run-1",
		Claims: []core.Claim{
			{ID: "origin", RunID: "run-1", Kind: core.ClaimOrigin},
			{ID: "goal", RunID: "run-1", Kind: core.ClaimGoal},
			{ID: "claim-good", RunID: "run-1", Kind: core.ClaimFinding, ObservationIDs: []string{"obs-1"}},
			{ID: "claim-no-node", RunID: "run-1", Kind: core.ClaimFinding, ObservationIDs: []string{"obs-2"}},
		},
		Nodes: []core.Node{
			{ID: "origin", RunID: "run-1", Kind: core.NodeFact, State: core.NodeConfirmed, Payload: payload("origin")},
			{ID: "goal", RunID: "run-1", Kind: core.NodeGoal, State: core.NodeOpen, Payload: payload("goal")},
			{ID: "claim-good", RunID: "run-1", Kind: core.NodeFinding, State: core.NodeConfirmed, Payload: payload("claim-good")},
		},
	}
}

func TestValidateGoalCandidateRequiresCitedEvidence(t *testing.T) {
	run := &activeRun{}
	board := goalCandidateBoard()

	cases := []struct {
		name string
		from []string
		ok   bool
	}{
		{name: "unrelated valid claim does not satisfy a goal citation", from: []string{"goal"}},
		{name: "unrelated valid claim does not satisfy an origin citation", from: []string{"origin"}},
		{name: "cited evidence-bearing claim", from: []string{"claim-good"}, ok: true},
		{name: "missing claim", from: []string{"missing"}},
		{name: "cited claim without a confirmed graph node", from: []string{"claim-no-node"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run.validateGoalCandidate(board, &core.GoalCandidate{From: tc.from})
			if tc.ok && err != nil {
				t.Fatalf("candidate rejected: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("candidate citing %v was accepted", tc.from)
			}
		})
	}
}
