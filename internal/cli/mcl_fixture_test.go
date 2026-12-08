package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness"
)

// TestMCLFixture keeps examples/mcl/mcl.yaml honest. The fixture is the
// end-to-end demonstration, so a change that makes its config unparseable or
// drops the authorization envelope must fail here rather than at run time.
func TestMCLFixture(t *testing.T) {
	cfg, err := LoadConfig("../../examples/mcl/mcl.yaml")
	if err != nil {
		t.Fatalf("load fixture config: %v", err)
	}
	spec, err := cfg.ToKernelSpec(nil, "owner")
	if err != nil {
		t.Fatalf("compose fixture spec: %v", err)
	}
	if spec.Scope == nil {
		t.Fatal("fixture declares no scope")
	}
	if !spec.Policy.ScopeRequired() {
		t.Fatal("fixture does not require its scope")
	}
	if spec.Policy.MinLevelForSuccess() != harness.VerifyLevelObserved {
		t.Fatalf("fixture min level = %d, want 2", spec.Policy.MinLevelForSuccess())
	}
	if len(spec.Target.Addresses) == 0 {
		t.Fatal("fixture has no target address")
	}
	decision := spec.Scope.TargetsInScope(spec.Target.Addresses)
	if !decision.Allow {
		t.Fatalf("fixture target is not in its own scope: %s", decision.Reason)
	}
	// The verifier is what turns "the command ran" into "the effect exists";
	// a fixture without one would only ever prove the graph.
	if spec.Verifier == nil {
		t.Fatal("fixture declares no verifier")
	}
	// The scope must be a real envelope: no wildcard ranges, no empty class set.
	for _, cidr := range spec.Scope.CIDRs {
		if strings.HasSuffix(cidr, "/0") {
			t.Fatalf("fixture scope authorizes the whole internet: %s", cidr)
		}
	}
	if len(spec.Scope.AllowedClasses) == 0 {
		t.Fatal("fixture scope allows no class")
	}
	// A fixture Run must not be able to run forever.
	if spec.Policy.Budget.WallTime <= 0 || spec.Policy.Budget.WallTime > 30*time.Minute {
		t.Fatalf("fixture budget = %s, want a bounded wall time", spec.Policy.Budget.WallTime)
	}
}
