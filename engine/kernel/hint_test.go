package kernel_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// recordingReason records every ReasonRequest the planner received. It answers
// with one intent on the first round, then a goal candidate.
type recordingReason struct {
	mu      chan struct{}
	seen    []core.ReasonRequest
	calls   int
	firstOK bool
}

func newRecordingReason() *recordingReason {
	return &recordingReason{mu: make(chan struct{}, 1), firstOK: true}
}

func (s *recordingReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (s *recordingReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	s.mu <- struct{}{}
	defer func() { <-s.mu }()
	s.calls++
	s.seen = append(s.seen, req)
	if s.calls > 1 || !s.firstOK {
		// Prove the goal from the claim the attempt archived, so the run closes
		// through the graph authority without needing a verifier.
		if evidence := observedClaimID(req.Claims); evidence != "" {
			return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
				GoalID: "goal", EvidenceID: evidence, Reason: "test proof",
			}}}, nil
		}
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
		From: []string{"origin"}, Description: "probe the target",
	}}}, nil
}

func (s *recordingReason) snapshot() []core.ReasonRequest {
	s.mu <- struct{}{}
	defer func() { <-s.mu }()
	return append([]core.ReasonRequest(nil), s.seen...)
}

// writeHintRuntime wraps a runtime so the planner session creation plants the
// operator hint file in the run directory before the first planning round.
func writeHintRuntime(base *fakeRuntime, content string) *fakeRuntime {
	inner := base.new
	base.new = func(req engine.RuntimeRequest) engine.AgentSession {
		// req.WorkspaceDir is <run root>/<session>; the run root is its parent.
		runDir := filepath.Dir(req.WorkspaceDir)
		if err := os.WriteFile(filepath.Join(runDir, "hint.txt"), []byte(content), 0o600); err != nil {
			panic(err)
		}
		return inner(req)
	}
	return base
}

// TestKernelIngestsHintFile verifies the operator guidance path: a hint file in
// the run directory becomes a hint graph node and reaches the planner.
func TestKernelIngestsHintFile(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner := newRunner(t, store)
			reason := newRecordingReason()
			spec := testSpec(reason, nil)
			spec.Policy.Exploration.HintFile = "hint.txt"
			spec.Reasoner = engine.AgentSpec{
				ID:      "reasoner",
				Runtime: writeHintRuntime(specReasonRuntime(`{}`), "try the /admin path"),
			}
			result, err := runner.Run(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var hint core.Node
			for _, node := range board.Nodes {
				if node.Kind == core.NodeHint {
					hint = node
				}
			}
			if hint.ID == "" {
				t.Fatalf("hint node not recorded; nodes = %+v", board.Nodes)
			}
			if !containsBytes(hint.Payload, "/admin") {
				t.Fatalf("hint payload = %s, want the operator text", hint.Payload)
			}
			requests := reason.snapshot()
			if len(requests) == 0 {
				t.Fatal("planner never ran")
			}
			// The hint is ingested before dispatch, so the first planning request
			// must already carry the hint node.
			if !requestHasKind(requests[0], core.NodeHint) {
				t.Fatalf("first planner request did not see the hint node: %+v", requests[0].Nodes)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestKernelPlannerWakesOnlyOnChange asserts the planner is not re-invoked on
// every poll tick when the situation is unchanged. The scripted planner proposes
// one Intent, then proves the goal from the claim that attempt archived, so the
// situation changes exactly once and the planner needs exactly two turns.
func TestKernelPlannerWakesOnlyOnChange(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	reason := newRecordingReason()
	spec := testSpec(reason, nil)
	if _, err := runner.Run(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if got := len(reason.snapshot()); got > 2 {
		t.Fatalf("planner ran %d times for one board change; wake-up gating is not working", got)
	}
	_ = runner.Close(context.Background())
}

func specReasonRuntime(report string) *fakeRuntime {
	return &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, report, nil)
	}}
}

func requestHasKind(req core.ReasonRequest, kind core.NodeKind) bool {
	for _, node := range req.Nodes {
		if node.Kind == kind {
			return true
		}
	}
	return false
}

func containsBytes(payload []byte, want string) bool {
	return len(payload) > 0 && indexOf(string(payload), want) >= 0
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
