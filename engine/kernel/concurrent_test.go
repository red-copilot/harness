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

// fanOutReason proposes `want` intents on its first turn, then a goal
// candidate once every intent has completed.
type fanOutReason struct {
	mu     sync.Mutex
	calls  int
	want   int
	inited bool
}

func (f *fanOutReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (f *fanOutReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if !f.inited {
		f.inited = true
		proposals := make([]core.IntentProposal, 0, f.want)
		for i := 0; i < f.want; i++ {
			proposals = append(proposals, core.IntentProposal{From: []string{"origin"}, Description: "parallel probe"})
		}
		return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: proposals}, nil
	}
	evidence := observedClaimID(req.Claims)
	if evidence == "" {
		// Attempts are still running; wait for their claims instead of asking
		// to verify a board with nothing on it.
		return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, GoalCandidate: &core.GoalCandidate{
		From: []string{evidence}, Description: "evidence should satisfy the goal",
	}}, nil
}

// barrierExplore blocks every attempt until observe has seen `want` concurrent
// attempts running, proving the slots really overlap.
type barrierExplore struct {
	mu       sync.Mutex
	running  int
	maxCoinc int
	release  chan struct{}
	once     sync.Once
}

func newBarrierExplore(want int) *barrierExplore {
	return &barrierExplore{release: make(chan struct{})}
}

func (b *barrierExplore) ExecutePrompt(core.ExploreRequest) (string, error)  { return "explore", nil }
func (b *barrierExplore) ConcludePrompt(core.ExploreRequest) (string, error) { return "conclude", nil }

func (b *barrierExplore) begin() {
	b.mu.Lock()
	b.running++
	if b.running > b.maxCoinc {
		b.maxCoinc = b.running
	}
	b.mu.Unlock()
}

func (b *barrierExplore) end() {
	b.mu.Lock()
	b.running--
	b.mu.Unlock()
}

func (b *barrierExplore) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{Kind: core.ClaimNegative, Description: "no signal", ObservationRefs: []string{"obs-1"}},
		Observations: []core.ObservationProposal{{
			LocalID: "obs-1", Kind: "test.result", Summary: "no signal", Target: "target-1",
			EvidenceFiles: []string{"evidence.txt"},
		}},
	}, nil
}

// TestKernelRunsConcurrentAttempts proves that with MaxConcurrentAttempts>1 the
// planner can fill several slots at once and the attempts actually overlap.
func TestKernelRunsConcurrentAttempts(t *testing.T) {
	const want = 3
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
			explore := newBarrierExplore(want)
			// Gate the executor session so each attempt holds its slot until the
			// observed concurrency reaches `want`.
			executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
				session := writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
				write := session.prompt
				session.prompt = func(ctx context.Context, prompt string, limit int) error {
					explore.begin()
					select {
					case <-explore.release:
					case <-ctx.Done():
						explore.end()
						return ctx.Err()
					}
					explore.end()
					// Run the normal settle path so the attempt archives its
					// claim; the barrier only controls when that happens.
					return write(ctx, prompt, limit)
				}
				return session
			}}
			spec := kernelSpec(t, &fanOutReason{want: want}, explore, executorRuntime, want)

			// Release the barrier once `want` attempts are observed running.
			go func() {
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					explore.mu.Lock()
					reached := explore.maxCoinc >= want
					explore.mu.Unlock()
					if reached {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				explore.once.Do(func() { close(explore.release) })
			}()

			run, err := runner.Start(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			result, err := run.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome != core.OutcomeSucceeded {
				t.Fatalf("outcome = %s error=%s", result.Outcome, result.Error)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(board.Attempts); got < want {
				t.Fatalf("attempts = %d, want at least %d", got, want)
			}
			explore.mu.Lock()
			maxCoinc := explore.maxCoinc
			explore.mu.Unlock()
			if maxCoinc < want {
				t.Fatalf("max concurrent attempts = %d, want %d", maxCoinc, want)
			}
			// Each Executor slot is a distinct session.
			sessions := map[string]bool{}
			for _, attempt := range board.Attempts {
				sessions[attempt.SessionID] = true
			}
			if len(sessions) < want {
				t.Fatalf("distinct executor sessions = %d, want %d: %v", len(sessions), want, sessions)
			}
			_ = runner.Close(context.Background())
		})
	}
}

// TestRunnerStartAcceptsFourSlotsWithinDerivedSessions pins the CLI's derived
// session budget: a 4-slot policy needs 5 sessions (planner + 4 executors).
func TestRunnerStartAcceptsFourSlotsWithinDerivedSessions(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner, err := kernel.New(kernel.Config{
		Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(), MaxSessions: 5,
		CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
	}}
	spec := kernelSpec(t, &fanOutReason{want: 4}, testExplore{}, executorRuntime, 4)
	run, err := runner.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start rejected a 4-slot policy with 5 sessions: %v", err)
	}
	if _, err := run.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = runner.Close(context.Background())
}

// TestKernelRejectsConcurrencyAboveCeiling keeps the slot count bounded.
func TestKernelRejectsConcurrencyAboveCeiling(t *testing.T) {
	policy := testPolicy()
	policy.Exploration.MaxConcurrentAttempts = core.MaxConcurrentAttemptsCeiling + 1
	if err := core.ValidateRunPolicy(core.NormalizeRunPolicy(policy)); err == nil {
		t.Fatal("policy above the concurrency ceiling accepted")
	}
}

// kernelSpec builds a spec with a caller-supplied executor runtime and slot count.
func kernelSpec(t *testing.T, reason core.ReasonStrategy, explore core.ExploreStrategy, executor *fakeRuntime, slots int) kernel.Spec {
	t.Helper()
	policy := testPolicy()
	policy.Exploration.MaxTotalIntents = slots + 2
	policy.Exploration.MaxConcurrentAttempts = slots
	policy.Exploration.MaxWallTimePerAttempt = 10 * time.Second
	reasonRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, nil)
	}}
	return kernel.Spec{
		Task:            core.Task{ID: "task-1", Objective: "test the authorized target"},
		Target:          core.TargetSpec{ID: "target-1", Addresses: []string{"10.0.0.1:80"}, Isolation: core.IsolationCallerManaged},
		Policy:          policy,
		Reasoner:        engine.AgentSpec{ID: "reasoner", Runtime: reasonRuntime},
		Executor:        engine.AgentSpec{ID: "executor", Runtime: executor},
		ReasonStrategy:  reason,
		ExploreStrategy: explore,
		Verifier:        &testVerifier{},
		VerifierDigest:  "test-verifier-digest",
	}
}

// proveGoalReason proposes one intent, then proves the goal from the claim the
// attempt archived — never asking for a verifier.
type proveGoalReason struct {
	mu    sync.Mutex
	calls int
}

func (p *proveGoalReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (p *proveGoalReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call > 1 {
		evidence := observedClaimID(req.Claims)
		if evidence == "" {
			return core.ReasonReport{BoardRevision: req.BoardRevision}, nil
		}
		return core.ReasonReport{BoardRevision: req.BoardRevision, Proofs: []core.GoalProof{{
			GoalID: "goal", EvidenceID: evidence, Reason: "the archived evidence satisfies the goal",
		}}}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: []core.IntentProposal{{
		From: []string{"origin"}, Description: "probe the target",
	}}}, nil
}

// observedClaimID returns the id of the first claim carrying observation or
// artifact provenance. A proof must cite one of these: origin and goal claims
// restate the objective and prove nothing.
func observedClaimID(claims []core.Claim) string {
	for _, claim := range claims {
		if len(claim.ObservationIDs) > 0 || len(claim.ArtifactIDs) > 0 {
			return claim.ID
		}
	}
	return ""
}

// TestKernelSucceedsFromGraphWithoutVerifier proves the in-graph authority:
// no verifier is configured, the planner proves the goal, and the Run succeeds
// with VerdictAuthorityGraph.
func TestKernelSucceedsFromGraphWithoutVerifier(t *testing.T) {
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
			spec := kernelSpec(t, &proveGoalReason{}, testExplore{}, executorRuntime, 1)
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
			if result.Verdict == nil || !result.Verdict.Success || result.Verdict.Authority != core.VerdictAuthorityGraph {
				t.Fatalf("verdict = %+v", result.Verdict)
			}
			board, err := store.Board(context.Background(), result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if !board.GoalsMet() {
				t.Fatal("graph goals are not proven")
			}
			_ = runner.Close(context.Background())
		})
	}
}
