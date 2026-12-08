// Package drill binds built-in synthetic assessments to the ordinary Run kernel.
package drill

import (
	"fmt"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
)

const (
	targetID     = "offline-drill"
	observation  = "synthetic-telemetry"
	artifactName = "telemetry.json"
	ruleVersion  = "alert-window/v1"
	alertWindow  = 30
)

type scenario struct {
	id       string
	expected bool
	fixture  string
}

func selectScenario(id string) (scenario, error) {
	switch id {
	case "alert-observed":
		return scenario{id: id, expected: true, fixture: `{"alert_seconds":[12]}`}, nil
	case "alert-missing":
		return scenario{id: id, expected: true, fixture: `{"alert_seconds":[31]}`}, nil
	case "unexpected-alert":
		return scenario{id: id, expected: false, fixture: `{"alert_seconds":[8]}`}, nil
	default:
		return scenario{}, fmt.Errorf("unknown built-in drill %q", id)
	}
}

// Spec accepts a built-in ID, never caller-supplied telemetry, paths or tools.
func Spec(id string) (kernel.Spec, error) {
	s, err := selectScenario(id)
	if err != nil {
		return kernel.Spec{}, err
	}
	policy := core.DefaultRunPolicy()
	policy.Budget.WallTime = 15 * time.Second
	policy.Exploration.MaxTotalIntents = 1
	policy.Exploration.MaxAttemptsPerIntent = 1
	fixtureDigest := engine.ArtifactContentID([]byte(s.fixture))
	binding := engine.ArtifactContentID([]byte(fmt.Sprintf("%s:%d:%s:%t:%s", ruleVersion, alertWindow, s.id, s.expected, fixtureDigest)))
	return kernel.Spec{
		Task:           core.Task{ID: id, Objective: "Assess the detection control against built-in synthetic telemetry"},
		Target:         core.TargetSpec{ID: targetID, Isolation: core.IsolationCallerManaged},
		Policy:         policy,
		Reasoner:       engine.AgentSpec{ID: "drill-planner-v1", Runtime: scenarioRuntime{}},
		Executor:       engine.AgentSpec{ID: "drill-recorder-v1", Runtime: scenarioRuntime{fixture: s.fixture}},
		ReasonStrategy: planner{}, ExploreStrategy: recorder{},
		Verifier: assessment{scenario: s}, VerifierID: ruleVersion, VerifierDigest: binding,
	}, nil
}

type planner struct{}

func (planner) Prompt(core.ReasonRequest) (string, error) { return "assess synthetic telemetry", nil }

func (planner) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	report := core.ReasonReport{BoardRevision: req.BoardRevision}
	for _, claim := range req.Claims {
		if claim.Kind == core.ClaimFinding && len(claim.ObservationIDs) > 0 {
			report.GoalCandidate = &core.GoalCandidate{From: []string{claim.ID}, Description: "Evaluate the archived drill telemetry"}
			return report, nil
		}
	}
	if req.CanCreateIntent && len(req.Intents) == 0 {
		report.Intents = []core.IntentProposal{{From: []string{"origin"}, Description: "Archive the built-in synthetic telemetry"}}
	}
	return report, nil
}

type recorder struct{}

func (recorder) ExecutePrompt(core.ExploreRequest) (string, error)  { return "archive telemetry", nil }
func (recorder) ConcludePrompt(core.ExploreRequest) (string, error) { return "record telemetry", nil }

func (recorder) Parse(req core.ExploreRequest, _ core.TurnResult) (core.AttemptReport, error) {
	return core.AttemptReport{
		IntentID: req.Intent.ID, Phase: core.IntentAttemptConcluded,
		Claim: &core.ClaimProposal{Kind: core.ClaimFinding, Description: "Synthetic telemetry was archived for assessment", ObservationRefs: []string{observation}},
		Observations: []core.ObservationProposal{{
			LocalID: observation, Kind: "drill.telemetry", Target: targetID,
			Summary: "Built-in synthetic telemetry; does not represent a live control", EvidenceFiles: []string{artifactName},
		}},
	}, nil
}
