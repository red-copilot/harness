package domain

import (
	"testing"

	core "github.com/red-copilot/harness/core/v6"
)

type testPack struct {
	id      string
	version string
	actions []Action
}

func (p testPack) ID() string        { return p.id }
func (p testPack) Version() string   { return p.version }
func (p testPack) Actions() []Action { return append([]Action(nil), p.actions...) }
func (p testPack) RenderPrompt(string, PromptContext) (string, error) {
	return "prompt", nil
}
func (p testPack) GoalRule() GoalRule {
	return GoalRuleFunc(func(core.Projection, []core.Fact) error { return nil })
}
func (p testPack) EvidencePolicy() EvidencePolicy {
	return EvidencePolicyFunc(func(core.FactKind, []string) error { return nil })
}
func (p testPack) TargetPolicy() TargetPolicy {
	return TargetPolicyFunc(func(core.Target) error { return nil })
}
func (p testPack) RedactionPolicy() RedactionPolicy {
	return RedactionPolicyFunc(func(value string) string { return value })
}

func TestAnchorableFactExcludesDecisionsAndSelfReports(t *testing.T) {
	for _, kind := range []core.FactKind{core.FactPlan, core.FactNegative, core.FactGoalCandidate} {
		if AnchorableFact(kind) {
			t.Fatalf("%s is anchorable", kind)
		}
	}
	for _, kind := range []core.FactKind{core.FactOrigin, core.FactGoal, core.FactFinding, core.FactExternalFeedback} {
		if !AnchorableFact(kind) {
			t.Fatalf("%s is not anchorable", kind)
		}
	}
}

func TestRegistryResolvesStaticPackAndRejectsDuplicates(t *testing.T) {
	registry := NewRegistry()
	pack := testPack{id: "synthetic", version: "1", actions: []Action{
		{Name: ActionBootstrap},
		{Name: ActionReason, RequiredCapabilities: []string{"reason"}},
	}}
	if err := registry.Register(pack); err != nil {
		t.Fatal(err)
	}
	ref, err := core.NewPackRef("synthetic", "1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := registry.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID() != "synthetic" || got.Version() != "1" {
		t.Fatalf("resolved pack = %s@%s", got.ID(), got.Version())
	}
	if err := registry.Register(pack); err == nil {
		t.Fatal("duplicate pack registration accepted")
	}
	if _, ok := registry.Lookup("missing", "1"); ok {
		t.Fatal("missing pack resolved")
	}
}

func TestRegistryRejectsMalformedPacksAndActions(t *testing.T) {
	cases := []struct {
		name string
		pack DomainPack
	}{
		{name: "nil", pack: nil},
		{name: "missing id", pack: testPack{version: "1"}},
		{name: "missing version", pack: testPack{id: "x"}},
		{name: "duplicate action", pack: testPack{id: "x", version: "1", actions: []Action{{Name: "scan"}, {Name: "scan"}}}},
		{name: "empty capability", pack: testPack{id: "x", version: "1", actions: []Action{{Name: "scan", RequiredCapabilities: []string{""}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewRegistry().Register(tc.pack); err == nil {
				t.Fatal("malformed pack registered")
			}
		})
	}
}

func TestFindActionAndPolicies(t *testing.T) {
	pack := testPack{id: "x", version: "1", actions: []Action{{Name: "scan", RequiredCapabilities: []string{"http"}}}}
	action, ok := FindAction(pack, "scan")
	if !ok || action.Name != "scan" || len(action.RequiredCapabilities) != 1 {
		t.Fatalf("action = %+v, %v", action, ok)
	}
	if _, ok := FindAction(pack, "missing"); ok {
		t.Fatal("missing action found")
	}
	if err := pack.GoalRule().Accept(core.Projection{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := pack.EvidencePolicy().Validate(core.FactFinding, nil); err != nil {
		t.Fatal(err)
	}
	if err := pack.TargetPolicy().Validate(core.Target{}); err != nil {
		t.Fatal(err)
	}
	if got := pack.RedactionPolicy().Redact("secret"); got != "secret" {
		t.Fatalf("redacted value = %q", got)
	}
}
