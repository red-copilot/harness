package kernel_test

// Regression for a stagnation false positive found on the live bench: the
// planner was told "no Executor slot is free, do not propose an Intent", it
// complied, and the kernel then declared the Run stagnant because a slot had
// freed up while the planner was thinking. Two open Intents were still queued
// and the Run had useful work left to do.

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

// complyWhenFull proposes Intents only when told slots are free, exactly as the
// prompt instructs. It records how many rounds it was asked to stay quiet.
type complyWhenFull struct {
	mu       sync.Mutex
	rounds   int
	quiet    int
	proposed int
}

func (c *complyWhenFull) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (c *complyWhenFull) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rounds++
	if !req.CanCreateIntent || req.FreeSlots <= 0 {
		// The prompt forbids proposing here; returning nothing is compliance,
		// not stagnation.
		c.quiet++
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	c.proposed++
	// Keep a long frontier of open Intents so the board never runs dry while
	// attempts hold every slot.
	proposals := make([]core.IntentProposal, 0, req.FreeSlots)
	for i := 0; i < req.FreeSlots; i++ {
		proposals = append(proposals, core.IntentProposal{From: []string{"origin"}, Description: "hold a slot"})
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: proposals}, nil
}

// TestQuietPlannerRoundIsNotStagnation pins the distinction between a planner
// that stopped thinking and one that correctly declined to over-propose.
func TestQuietPlannerRoundIsNotStagnation(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 8,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			// Each attempt holds its slot briefly, so the planner is repeatedly
			// woken while every slot is busy.
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				session := writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
				session.prompt = func(ctx context.Context, _ string, _ int) error {
					select {
					case <-time.After(40 * time.Millisecond):
					case <-ctx.Done():
						return ctx.Err()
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
			reason := &complyWhenFull{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 3)
			spec.Policy.Exploration.MaxTotalIntents = 12
			spec.Policy.Exploration.PlannerHeartbeat = 60 * time.Millisecond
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
			var result core.RunResult
			select {
			case result = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("Run never terminated")
			}
			reason.mu.Lock()
			rounds, quiet := reason.rounds, reason.quiet
			reason.mu.Unlock()
			if quiet == 0 {
				t.Fatalf("planner was never asked to stay quiet: rounds=%d", rounds)
			}
			// The whole point: a compliant quiet round must not end the Run.
			if result.Outcome == core.OutcomeStagnated {
				t.Fatalf("a compliant quiet round stagnated the Run: %s", result.Error)
			}
			_ = runner.Close(context.Background())
		})
	}
}
