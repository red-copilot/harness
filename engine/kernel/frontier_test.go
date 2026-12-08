package kernel_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
)

// frontierReason proposes three intents on the first call, then proves the goal
// once evidence exists. A call that still sees an open Intent means Reason ran
// before the frontier drained.
type frontierReason struct {
	mu              sync.Mutex
	calls           int
	calledWhileOpen bool
	proposalLimit   int
	freeSlots       int
}

func (f *frontierReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (f *frontierReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	if req.ProposalLimit > f.proposalLimit {
		f.proposalLimit = req.ProposalLimit
	}
	if call == 1 {
		f.freeSlots = req.FreeSlots
	}
	for _, intent := range req.Intents {
		if intent.State == core.IntentOpen {
			f.calledWhileOpen = true
		}
	}
	f.mu.Unlock()
	if call == 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{
			{From: []string{"origin"}, Description: "probe one"},
			{From: []string{"origin"}, Description: "probe two"},
			{From: []string{"origin"}, Description: "probe three"},
		}}, nil
	}
	evidence := observedClaimID(req.Claims)
	if evidence == "" {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
		GoalID: "goal", EvidenceID: evidence, Reason: "the archived evidence satisfies the goal",
	}}}, nil
}

func (f *frontierReason) snapshot() (calls int, whileOpen bool, limit, slots int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.calledWhileOpen, f.proposalLimit, f.freeSlots
}

// TestFrontierQueuesSurplusAndDrainsBeforeReason is the 2609.07344 scheduler:
// one idle slot, three proposed intents, all three stored open, only one claimed
// at a time, and Reason not called again until that frontier is empty.
func TestFrontierQueuesSurplusAndDrainsBeforeReason(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(),
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &frontierReason{}
			spec := kernelSpec(t, reason, testExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.MaxProposals = 3
			spec.Policy.Exploration.MaxTotalIntents = 8
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatalf("wait: %v", err)
			}
			if result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("outcome = %s error=%s", result.Outcome, result.Error)
			}
			calls, whileOpen, limit, slots := reason.snapshot()
			if whileOpen {
				t.Fatal("reason ran while an intent was still open")
			}
			if limit != 3 || slots != 1 {
				t.Fatalf("planner saw proposal limit %d and free slots %d, want 3 and 1", limit, slots)
			}
			if calls < 2 {
				t.Fatalf("reason calls = %d, want the refill after the frontier drained", calls)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			concluded := 0
			for _, intent := range board.Intents {
				if intent.State == core.IntentConcluded {
					concluded++
				}
			}
			if concluded != 3 {
				t.Fatalf("concluded intents = %d, want 3", concluded)
			}
			_ = runner.Close(context.Background())
		})
	}
}
