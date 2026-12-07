package generic

import (
	"strings"
	"testing"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
)

func TestPackValidationActionsAndCapabilities(t *testing.T) {
	pack := New()
	if err := pack.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidatePack(pack); err != nil {
		t.Fatal(err)
	}
	if pack.ID() != ID || pack.Version() != Version {
		t.Fatalf("pack identity = %s@%s", pack.ID(), pack.Version())
	}
	for _, want := range []struct {
		action       string
		capabilities []string
	}{
		{action: domain.ActionBootstrap, capabilities: []string{"reason"}},
		{action: domain.ActionReason, capabilities: []string{"reason"}},
		{action: ActionExplore, capabilities: []string{"search"}},
		{action: ActionCorrection, capabilities: []string{"reason"}},
	} {
		action, ok := domain.FindAction(pack, want.action)
		if !ok {
			t.Fatalf("action %q not declared", want.action)
		}
		if strings.Join(action.RequiredCapabilities, ",") != strings.Join(want.capabilities, ",") {
			t.Fatalf("action %q capabilities = %v, want %v", want.action, action.RequiredCapabilities, want.capabilities)
		}
	}
	var nilPack *Pack
	if err := domain.ValidatePack(nilPack); err == nil {
		t.Fatal("typed nil pack accepted")
	}
	if err := nilPack.Validate(); err == nil {
		t.Fatal("typed nil generic pack validated")
	}
}

func TestRenderPromptIsDeterministicAndContainsGraphContext(t *testing.T) {
	redactor := core.NewRedactor("secret")
	at := time.Unix(1_800_000_000, 0).UTC()
	origin := packTestFact(redactor, "f-origin", "p-1", core.FactOrigin, "authorized start", at)
	goal := packTestFact(redactor, "f-goal", "p-1", core.FactGoal, "answer the open question", at)
	findingA := packTestFact(redactor, "f-a", "p-1", core.FactFinding, "first result", at)
	negativeB := packTestFact(redactor, "f-b", "p-1", core.FactNegative, "second result was absent", at)
	project := core.Project{
		ID: "p-1", OriginFactID: origin.ID, GoalFactID: goal.ID,
		Target: core.Target{ID: "target-1", Description: core.SealText(redactor, "authorized corpus")},
		Status: core.ProjectActive, Revision: 1, CreatedAt: at, UpdatedAt: at,
	}
	intentA := core.Intent{ID: "i-a", ProjectID: "p-1", From: []core.Reference{{Kind: core.ReferenceFact, ID: origin.ID}}, Kind: core.IntentExplore, Action: ActionExplore, Priority: 4, State: core.IntentOpen, Creator: "dispatcher"}
	intentB := core.Intent{ID: "i-b", ProjectID: "p-1", From: []core.Reference{{Kind: core.ReferenceFact, ID: goal.ID}}, Kind: core.IntentReason, Action: domain.ActionReason, Priority: 1, State: core.IntentOpen, Creator: "dispatcher"}
	activeHint := core.Hint{ID: "h-a", ProjectID: "p-1", Author: "operator", Body: core.SealText(redactor, "search the archive"), State: core.HintActive, CreatedAt: at}
	withdrawnHint := core.Hint{ID: "h-b", ProjectID: "p-1", Author: "operator", Body: core.SealText(redactor, "withdrawn guidance"), State: core.HintWithdrawn, CreatedAt: at, WithdrawnAt: &at, Reason: textPtr(core.SealText(redactor, "obsolete"))}
	context := domain.PromptContext{
		Project: project, Intent: intentA,
		Facts:   []core.Fact{negativeB, goal, findingA, origin},
		Intents: []core.Intent{intentB, intentA},
		Hints:   []core.Hint{withdrawnHint, activeHint},
	}
	pack := New("secret")
	first, err := pack.RenderPrompt(ActionExplore, context)
	if err != nil {
		t.Fatal(err)
	}
	context.Facts = []core.Fact{origin, findingA, goal, negativeB}
	context.Intents = []core.Intent{intentA, intentB}
	context.Hints = []core.Hint{activeHint, withdrawnHint}
	second, err := pack.RenderPrompt(ActionExplore, context)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("prompt is not deterministic\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	for _, want := range []string{
		"Generic search task", "Action: explore", "Target: target-1",
		"Origin (f-origin): authorized start", "Goal (f-goal): answer the open question",
		"f-a [finding] first result", "f-b [negative] second result was absent",
		"i-a [explore/open] action=explore priority=4", "h-a by=operator search the archive",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("prompt missing %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "withdrawn guidance") {
		t.Fatalf("withdrawn hint rendered:\n%s", first)
	}
	if _, err := pack.RenderPrompt("undeclared", context); err == nil {
		t.Fatal("undeclared action rendered")
	}
}

func TestGoalRuleChecksStructureReferencesAndKindsOnly(t *testing.T) {
	redactor := core.NewRedactor()
	at := time.Unix(1_800_000_000, 0).UTC()
	origin := packTestFact(redactor, "f-origin", "p-1", core.FactOrigin, "start", at)
	goal := packTestFact(redactor, "f-goal", "p-1", core.FactGoal, "finish", at)
	finding := packTestFact(redactor, "f-finding", "p-1", core.FactFinding, "finding without evidence", at)
	finding.EvidenceRefs = nil
	negative := packTestFact(redactor, "f-negative", "p-1", core.FactNegative, "negative claim without evidence", at)
	foreign := packTestFact(redactor, "f-foreign", "p-2", core.FactFinding, "foreign", at)
	projection := core.Projection{
		Project:    core.Project{ID: "p-1", OriginFactID: origin.ID, GoalFactID: goal.ID},
		HasProject: true,
		Facts: map[string]core.Fact{
			origin.ID: origin, goal.ID: goal, finding.ID: finding, negative.ID: negative, foreign.ID: foreign,
		},
		Intents: map[string]core.Intent{}, Hints: map[string]core.Hint{},
	}
	rule := (&Pack{}).GoalRule()
	for _, tc := range []struct {
		name  string
		facts []core.Fact
	}{
		{name: "finding", facts: []core.Fact{finding}},
		{name: "negative", facts: []core.Fact{negative}},
		{name: "finding with context", facts: []core.Fact{origin, finding}},
		{name: "negative with goal", facts: []core.Fact{negative, goal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := rule.Accept(projection, tc.facts); err != nil {
				t.Fatalf("valid citation rejected by structural goal rule: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		facts []core.Fact
	}{
		{name: "empty", facts: nil},
		{name: "context only", facts: []core.Fact{origin, goal}},
		{name: "missing", facts: []core.Fact{{ID: "missing"}}},
		{name: "duplicate", facts: []core.Fact{finding, finding}},
		{name: "foreign", facts: []core.Fact{foreign}},
		{name: "blank id", facts: []core.Fact{{ID: " "}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := rule.Accept(projection, tc.facts); err == nil {
				t.Fatal("invalid citation was accepted")
			}
		})
	}
	if err := rule.Accept(core.Projection{}, []core.Fact{finding}); err == nil {
		t.Fatal("uninitialized projection accepted")
	}
}

func TestEvidencePolicyDoesNotRequireRefsButRejectsEmptyAndDuplicateRefs(t *testing.T) {
	policy := (&Pack{}).EvidencePolicy()
	for _, kind := range []core.FactKind{core.FactFinding, core.FactNegative, core.FactGoal} {
		if err := policy.Validate(kind, nil); err != nil {
			t.Fatalf("%s without evidence rejected by generic pack: %v", kind, err)
		}
	}
	if err := policy.Validate(core.FactFinding, []string{"artifact://1"}); err != nil {
		t.Fatalf("non-empty evidence rejected: %v", err)
	}
	if err := policy.Validate(core.FactFinding, []string{"artifact://1", "artifact://2"}); err != nil {
		t.Fatalf("distinct evidence rejected: %v", err)
	}
	if err := policy.Validate(core.FactFinding, []string{"artifact://1", "artifact://1"}); err == nil {
		t.Fatal("duplicate evidence refs accepted")
	}
	if err := policy.Validate(core.FactNegative, []string{" "}); err == nil {
		t.Fatal("blank evidence ref accepted")
	}
	if err := policy.Validate(core.FactFinding, []string{"flag{keep}"}); err != nil {
		t.Fatalf("evidence shape was interpreted by generic policy: %v", err)
	}
}

func TestTargetAndRedactionPolicies(t *testing.T) {
	redactor := core.NewRedactor("super-secret")
	pack := New("super-secret")
	if err := pack.TargetPolicy().Validate(core.Target{}); err == nil {
		t.Fatal("zero target accepted")
	}
	valid := core.Target{ID: "target-1", Description: core.SealText(redactor, "authorized target")}
	if err := pack.TargetPolicy().Validate(valid); err != nil {
		t.Fatal(err)
	}
	redacted := pack.RedactionPolicy().Redact("token=super-secret flag{keep}")
	if strings.Contains(redacted, "super-secret") {
		t.Fatalf("registered secret survived redaction: %q", redacted)
	}
	if !strings.Contains(redacted, "flag{keep}") {
		t.Fatalf("flag was scrubbed by shape: %q", redacted)
	}
	if got := (&Pack{}).RedactionPolicy().Redact("unchanged"); got != "unchanged" {
		t.Fatalf("default redaction changed value to %q", got)
	}
}

func packTestFact(redactor *core.Redactor, id, projectID string, kind core.FactKind, description string, at time.Time) core.Fact {
	return core.Fact{
		ID: id, ProjectID: projectID, Kind: kind,
		Description: core.SealText(redactor, description), AssertedBy: "worker", CreatedAt: at,
	}
}

func textPtr(value core.SealedText) *core.SealedText { return &value }
