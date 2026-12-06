package kernel_test

// These tests pin the control-loop fixes that came out of the three-way
// efficiency comparison. Each one failed on the live bench before the change:
// a Run that had already recovered the flag was discarded because the planner
// could not be woken while every Executor slot was busy.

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

// proveWhenFindingLands proposes one long-running intent, then proves the goal
// on the first round that runs after a finding exists. It records how many
// planning rounds it saw, so a test can assert the planner was actually woken
// while the slot was still busy.
type proveWhenFindingLands struct {
	mu       sync.Mutex
	calls    int
	proved   bool
	sawBusy  bool
	roundsAt []int
}

func (p *proveWhenFindingLands) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (p *proveWhenFindingLands) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.roundsAt = append(p.roundsAt, p.calls)
	if p.calls == 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
			From: []string{"origin"}, Description: "hold the only slot",
		}}}, nil
	}
	// Later rounds only happen if the planner was woken while slots were full.
	if req.FreeSlots == 0 {
		p.sawBusy = true
	}
	if p.proved {
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	evidence := observedClaimID(req.Claims)
	if evidence == "" {
		// Nothing archived yet; wait for the attempt in the held slot.
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	p.proved = true
	return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
		GoalID: "goal", EvidenceID: evidence, Reason: "the finding proves the goal",
	}}}, nil
}

func (p *proveWhenFindingLands) rounds() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *proveWhenFindingLands) provedWhileBusy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sawBusy
}

// TestPlannerWakesWhileEverySlotIsBusy is the regression for the freeSlots
// deadlock: a single-slot Run used to plan exactly once, so a goal could never
// be proven until the attempt that held the slot ended on its own.
func TestPlannerWakesWhileEverySlotIsBusy(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			store := factory.open(t)
			runner, err := kernel.New(kernel.Config{
				// The heartbeat fallback needs a clock that advances with real
				// time; testClock only ticks per call.
				Store: store, Clock: runtime.SystemClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
				Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 4,
				CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			// The worker holds its slot for a bounded time and then settles,
			// archiving a negative claim. A planner that only woke on an idle
			// slot would never see the board moving, so the assertion is that it
			// was given a turn while the slot was still busy.
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				session := writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
				// Hold the slot briefly before the normal settle so the planner
				// gets turns while the board is full, then let the attempt
				// archive its claim the usual way.
				write := session.prompt
				session.prompt = func(ctx context.Context, prompt string, limit int) error {
					select {
					case <-time.After(400 * time.Millisecond):
					case <-ctx.Done():
						return ctx.Err()
					}
					return write(ctx, prompt, limit)
				}
				return session
			}}
			reason := &proveWhenFindingLands{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			spec.Policy.Exploration.MaxWallTimePerAttempt = 30 * time.Second
			// Short heartbeat so the test does not wait 90s for the fallback,
			// and a short settle grace so the proven Run closes promptly.
			spec.Policy.Exploration.PlannerHeartbeat = 150 * time.Millisecond
			spec.Policy.Exploration.SettleGrace = 200 * time.Millisecond
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan core.RunResult, 1)
			go func() {
				result, waitErr := run.Wait(context.Background())
				if waitErr != nil {
					result.Error = waitErr.Error()
				}
				done <- result
			}()
			var result core.RunResult
			select {
			case result = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("Run did not converge: the planner was never woken while the slot was busy")
			}
			if result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("outcome = %s error=%s", result.Outcome, result.Error)
			}
			if !reason.provedWhileBusy() {
				t.Fatalf("planner never observed a full board: rounds=%v", reason.roundsAt)
			}
			if got := reason.rounds(); got < 2 {
				t.Fatalf("planner rounds = %d, want at least 2", got)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestIntentCeilingDefersToTheGraph is the regression for the hard failure seen
// on the bench: reaching max_total_intents returned an error and marked the Run
// failed even though the graph already held a proven goal.
func TestIntentCeilingDefersToTheGraph(t *testing.T) {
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
			// Every attempt concludes and the planner keeps asking for more
			// Intents, so the ceiling is reached on the second round.
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
			}}
			reason := &alwaysMoreIntents{}
			spec := kernelSpec(t, reason, &negativeExplore{}, executorRuntime, 1)
			// One intent allowed total: the first round spends it, the second
			// round would exceed the ceiling.
			spec.Policy.Exploration.MaxTotalIntents = 1
			spec.Verifier = nil
			spec.VerifierDigest = ""

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			// A failed outcome is expected here (nothing proves the goal); what
			// matters is *why* it failed.
			result, _ := run.Wait(context.Background())
			// The key assertion: the Run is decided by the authority path, not
			// discarded with a raw "max total intents reached" error.
			if strings.Contains(result.Error, "max total intents reached") {
				t.Fatalf("intent ceiling failed the Run instead of deferring to the graph: %s", result.Error)
			}
			// Reaching the ceiling must hand control to the graph authority,
			// which reports the missing proof rather than a budget error.
			if result.Outcome != core.OutcomeFailed {
				t.Fatalf("outcome = %s, want failed without proof", result.Outcome)
			}
			if !strings.Contains(result.Error, "goals are not proven") {
				t.Fatalf("Run did not reach the graph authority path: %s", result.Error)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// alwaysMoreIntents asks for a new intent on every round and never proves.
type alwaysMoreIntents struct{}

func (alwaysMoreIntents) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (alwaysMoreIntents) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
		From: []string{"origin"}, Description: "another probe",
	}}}, nil
}

// negativeExplore concludes with a negative claim so attempts finish quickly.
type negativeExplore struct{}

func (negativeExplore) ExecutePrompt(core.ExploreRequest) (string, error)  { return "explore", nil }
func (negativeExplore) ConcludePrompt(core.ExploreRequest) (string, error) { return "conclude", nil }

func (negativeExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{Kind: core.ClaimNegative, Description: "no signal", ObservationRefs: []string{"obs-1"}},
		Observations: []core.ObservationProposal{{
			LocalID: "obs-1", Kind: "test.result", Summary: "no signal", Target: "target-1",
			EvidenceFiles: []string{"evidence.txt"},
		}},
	}, nil
}
