package kernel_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
)

// writingExplore writes the stop-signal file as its first action, then keeps
// offering to explore forever. Without the early stop it would exhaust the tool
// budget; with it the turn ends after the signal appears.
type writingExplore struct {
	toolCalls atomic.Int64
	signal    string
	mu        sync.Mutex
	proved    bool
}

func (w *writingExplore) ExecutePrompt(core.ExploreRequest) (string, error)  { return "explore", nil }
func (w *writingExplore) ConcludePrompt(core.ExploreRequest) (string, error) { return "conclude", nil }

func (w *writingExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{Kind: core.ClaimNegative, Description: "no signal", ObservationRefs: []string{"obs-1"}},
		Observations: []core.ObservationProposal{{
			LocalID: "obs-1", Kind: "test.result", Summary: "no signal", Target: "target-1",
			EvidenceFiles: []string{"evidence.txt"},
		}},
	}, nil
}

// goalAfterProof proposes one intent, then proves the goal on every later
// round. Parsing counts as the planner seeing a completed attempt.
type goalAfterProof struct {
	mu    sync.Mutex
	calls int
}

func (g *goalAfterProof) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (g *goalAfterProof) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	g.mu.Lock()
	g.calls++
	call := g.calls
	g.mu.Unlock()
	if call > 1 {
		evidence := observedClaimID(req.Claims)
		if evidence == "" {
			return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
		}
		return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
			GoalID: "goal", EvidenceID: evidence, Reason: "proven by the archived evidence",
		}}}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
		From: []string{"origin"}, Description: "probe",
	}}}, nil
}

// TestKernelStopsAttemptWhenSignalAppears proves the early-stop probe: an agent
// that creates the declared signal file ends its turn long before the tool-call
// budget, and the attempt still concludes normally.
func TestKernelStopsAttemptWhenSignalAppears(t *testing.T) {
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
			probe := &writingExplore{signal: "proof.txt"}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				session := &fakeSession{events: make(chan engine.AgentEvent, 8)}
				session.prompt = func(ctx context.Context, _ string, call int) error {
					// First turn: write the signal, then keep going as if the
					// agent ignored the objective.
					probe.toolCalls.Add(1)
					if err := os.MkdirAll(req.WorkspaceDir, 0o700); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(req.WorkspaceDir, probe.signal), []byte("flag{done}\n"), 0o600); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "evidence.txt"), []byte("no signal"), 0o600); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "report.json"), []byte(`{}`), 0o600); err != nil {
						return err
					}
					select {
					case session.events <- engine.AgentEvent{Kind: engine.AgentEventSettled}:
					case <-ctx.Done():
						return ctx.Err()
					}
					return nil
				}
				return session
			}}
			reason := &goalAfterProof{}
			spec := kernelSpec(t, reason, probe, executorRuntime, 1)
			// Tiny budget: without early stopping this attempt cannot finish.
			spec.Policy.Exploration.MaxToolCallsPerAttempt = 2
			spec.Policy.Exploration.StopSignalFile = "proof.txt"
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
			_ = runner.Close(context.Background())
		})
	}
}
