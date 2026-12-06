package kernel

import (
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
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

type mapSecrets map[string]string

func (m mapSecrets) LookupEnv(name string) (string, bool) {
	value, ok := m[name]
	return value, ok
}

func TestRedactorForRegistersAgentEnvFromValues(t *testing.T) {
	runner := &Runner{secrets: mapSecrets{
		"REASONER_TOKEN": "r-secret-value",
		"EXECUTOR_TOKEN": "e-secret-value",
		"MISSING":        "unused",
	}}
	spec := Spec{
		Reasoner: engine.AgentSpec{EnvFrom: []string{"REASONER_TOKEN"}},
		Executor: engine.AgentSpec{
			EnvFrom: []string{"EXECUTOR_TOKEN"},
			Env:     map[string]string{"PLAIN": "visible-value"},
		},
		SecretEnv: []string{"NOT_SET"},
	}
	redactor := runner.redactorFor(spec)
	if got := redactor.Redact("prefix r-secret-value suffix"); got != "prefix [REDACTED] suffix" {
		t.Fatalf("reasoner env_from value was not registered: %q", got)
	}
	if got := redactor.Redact("prefix e-secret-value suffix"); got != "prefix [REDACTED] suffix" {
		t.Fatalf("executor env_from value was not registered: %q", got)
	}
	if got := redactor.Redact("visible-value"); got != "visible-value" {
		t.Fatalf("a non-secret agent env value must not be registered: %q", got)
	}
}

func TestAdoptPersistedStateRestoresExplorationBudgets(t *testing.T) {
	run := &activeRun{}
	run.adoptPersistedState(core.State{GoalCandidate: true, NonGrowthRounds: 3, ReasonFailures: 2})
	if !run.goalCandidate || run.nonGrowth != 3 || run.reasonFailures != 2 || run.stagnated || run.stopped {
		t.Fatalf("adopted state = goal %v nonGrowth %d reasonFailures %d stagnated %v stopped %v",
			run.goalCandidate, run.nonGrowth, run.reasonFailures, run.stagnated, run.stopped)
	}
	run.adoptPersistedState(core.State{NonGrowthRounds: 4, ReasonFailures: 5, Stagnated: true})
	if run.nonGrowth != 4 || run.reasonFailures != 5 || !run.stagnated || !run.stopped {
		t.Fatalf("stagnated state = nonGrowth %d reasonFailures %d stagnated %v stopped %v",
			run.nonGrowth, run.reasonFailures, run.stagnated, run.stopped)
	}
}

func TestBindingsMatchRedactsDescriptorsBeforeComparing(t *testing.T) {
	runner := &Runner{secrets: mapSecrets{}}
	manifest := core.Manifest{
		Reasoner: core.AgentDescriptor{ID: "reasoner", Env: map[string]string{"TOKEN": core.RedactedValue}},
		Executor: core.AgentDescriptor{ID: "executor"},
		Verifier: core.VerifierDescriptor{ID: "verifier"},
	}
	spec := Spec{
		Reasoner:     engine.AgentSpec{ID: "reasoner", Env: map[string]string{"TOKEN": "rotated-secret"}},
		Executor:     engine.AgentSpec{ID: "executor"},
		KnownSecrets: []string{"rotated-secret"},
	}
	if err := runner.bindingsMatch(manifest, spec); err != nil {
		t.Fatalf("rotated secret should match after redaction: %v", err)
	}
	spec.Reasoner.Image = "different-image"
	if err := runner.bindingsMatch(manifest, spec); err == nil {
		t.Fatal("changed reasoner image was accepted")
	}
}
