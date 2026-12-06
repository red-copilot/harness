package kernel_test

// Regression tests for the three trust-boundary defects that the bench exposed.
// Each one let a Run claim progress it had not earned: a success computed from
// the objective text, and a graph that could not say what had been done.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
)

// candidateFromGoal asks for verification citing only the goal claim. The goal
// claim always restates the objective, so this is the exact report that closed
// a bench Run with nothing archived.
type candidateFromGoal struct {
	mu    sync.Mutex
	calls int
}

func (c *candidateFromGoal) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (c *candidateFromGoal) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	// No Intent is ever proposed, so the Run records nothing an attempt could
	// have observed. This is the report shape that ended a bench Run whose
	// attempts were still running: "verify the objective" with no evidence.
	return core.ReasonReport{BoardRevision: req.BoardRevision, GoalCandidate: &core.GoalCandidate{
		From: []string{"goal"}, Description: "the objective says find the flag",
	}}, nil
}

func (c *candidateFromGoal) sawRejection() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// TestGoalCandidateMustCiteEvidence pins that a goal candidate built only from
// the objective is rejected rather than closing the Run. The planner is asked
// again instead of the Run finalizing with no evidence.
func TestGoalCandidateMustCiteEvidence(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &candidateFromGoal{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.StagnationRounds = 40
			spec.Policy.Exploration.PlannerHeartbeat = 30 * time.Millisecond
			spec.Policy.Exploration.MaxReasonerFailures = 100
			spec.Policy.Exploration.MaxTotalIntents = 0
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			// The Run must never reach a successful verdict from this report.
			// A planner that keeps insisting is bounded by stagnation_rounds, so
			// finalizing as stagnated is the correct ceiling -- what must not
			// happen is success.
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome == core.OutcomeSucceeded {
				t.Fatalf("Run succeeded on a goal candidate that cited no evidence: %s", result.Error)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// proofFromGoal proves the goal from the goal node itself. Accepting it let a
// Run compute success from its own objective text.
type proofFromGoal struct {
	mu    sync.Mutex
	calls int
}

func (p *proofFromGoal) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (p *proofFromGoal) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
			From: []string{"origin"}, Description: "do the work",
		}}}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
		GoalID: "goal", EvidenceID: "goal", Reason: "the goal is the goal",
	}}}, nil
}

// TestProofEvidenceMustBeFindingOrFact pins that prove_goal rejects a goal or
// intent node as evidence. Only a fact/finding records something observed.
func TestProofEvidenceMustBeFindingOrFact(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &proofFromGoal{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.StagnationRounds = 40
			spec.Policy.Exploration.PlannerHeartbeat = 30 * time.Millisecond
			spec.Policy.Exploration.MaxReasonerFailures = 100
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome == core.OutcomeSucceeded {
				t.Fatalf("Run succeeded on a proof that cited the goal as its own evidence")
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestIntentNodesReachTerminalState pins that the graph mirrors the Intent
// lifecycle. Every intent node used to stay `open` for the whole Run, so the
// graph the planner reads back could not distinguish finished work from
// unstarted work.
func TestIntentNodesReachTerminalState(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &alwaysMoreIntents{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 2)
			spec.Policy.Exploration.MaxTotalIntents = 2
			spec.Policy.Exploration.StagnationRounds = 40
			spec.Policy.Exploration.PlannerHeartbeat = 30 * time.Millisecond
			spec.Policy.Exploration.MaxReasonerFailures = 100
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan core.RunResult, 1)
			go func() {
				result, _ := run.Wait(context.Background())
				done <- result
			}()
			select {
			case <-done:
			case <-time.After(25 * time.Second):
				t.Fatal("Run never terminated")
			}
			events, err := store.Events(context.Background(), "run-1", 0)
			if err != nil {
				t.Fatal(err)
			}
			var intentNodes, moved int
			for _, event := range events {
				switch event.Type {
				case core.RecordNodeCreated:
					if strings.Contains(string(event.Payload), `"kind":"intent"`) {
						intentNodes++
					}
				case core.RecordNodeStateChanged:
					if strings.Contains(string(event.Payload), `"to":"done"`) ||
						strings.Contains(string(event.Payload), `"to":"abandoned"`) {
						moved++
					}
				}
			}
			if intentNodes == 0 {
				t.Fatal("no intent nodes were recorded")
			}
			if moved == 0 {
				t.Fatalf("%d intent node(s) were created but none ever left the open state", intentNodes)
			}
			_ = runner.Close(context.Background())
		})
	}
}
