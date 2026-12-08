package core_test

import (
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
)

func scopeFixture(t *testing.T) *core.ScopeManifest {
	t.Helper()
	notBefore := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	notAfter := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	scope := &core.ScopeManifest{
		ID: "scope-demo-001", Customer: "internal", Engagement: "mcl-fixture",
		AuthorizationRef: "LAB-2026-12-08",
		CIDRs:            []string{"127.0.0.1/32", "10.10.0.0/24"},
		Domains:          []string{"example.test"},
		Ports:            []int{8080},
		Exclusions:       []string{"10.10.0.9"},
		NotBefore:        &notBefore,
		NotAfter:         &notAfter,
		AllowedClasses:   []core.IntentClass{core.IntentClassInfo, core.IntentClassExploit},
	}
	if err := scope.Validate(); err != nil {
		t.Fatalf("fixture scope does not validate: %v", err)
	}
	return scope
}

func TestScopeCheck(t *testing.T) {
	inside := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	before := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		target string
		class  core.IntentClass
		at     time.Time
		want   string // empty means allow
	}{
		{name: "in scope ip and port", target: "127.0.0.1:8080", class: core.IntentClassInfo, at: inside},
		{name: "in scope url", target: "http://127.0.0.1:8080/login?next=/", class: core.IntentClassInfo, at: inside},
		{name: "in scope ip without port", target: "10.10.0.5", class: core.IntentClassInfo, at: inside},
		{name: "in scope domain", target: "api.example.test:8080", class: core.IntentClassInfo, at: inside},
		{name: "localhost is loopback", target: "localhost:8080", class: core.IntentClassInfo, at: inside},
		{name: "out of scope ip", target: "10.0.0.5:22", class: core.IntentClassInfo, at: inside, want: core.ScopeReasonOutOfScope},
		{name: "port not allowed", target: "127.0.0.1:22", class: core.IntentClassInfo, at: inside, want: core.ScopeReasonPortNotAllowed},
		{name: "excluded host", target: "10.10.0.9:8080", class: core.IntentClassInfo, at: inside, want: core.ScopeReasonExcluded},
		{name: "class not allowed", target: "127.0.0.1:8080", class: core.IntentClassDestructive, at: inside, want: core.ScopeReasonApprovalUnsupported},
		{name: "outside window", target: "127.0.0.1:8080", class: core.IntentClassInfo, at: before, want: core.ScopeReasonOutsideWindow},
		{name: "invalid target", target: "http://", class: core.IntentClassInfo, at: inside, want: core.ScopeReasonInvalidTarget},
		{name: "unknown class", target: "127.0.0.1:8080", class: core.IntentClass("lateral"), at: inside, want: core.ScopeReasonClassNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision := scopeFixture(t).Check(tc.target, tc.class, tc.at)
			if tc.want == "" {
				if !decision.Allow {
					t.Fatalf("denied: %s", decision.Reason)
				}
				return
			}
			if decision.Allow || decision.Reason != tc.want {
				t.Fatalf("decision = %+v, want deny %q", decision, tc.want)
			}
		})
	}
}

func TestScopeCheckRequiresClassWhenClassesAreDeclared(t *testing.T) {
	decision := scopeFixture(t).Check("127.0.0.1:8080", "", time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC))
	if decision.Allow || decision.Reason != core.ScopeReasonClassRequired {
		t.Fatalf("decision = %+v, want %q", decision, core.ScopeReasonClassRequired)
	}
}

func TestScopeCheckWithoutManifestDenies(t *testing.T) {
	var scope *core.ScopeManifest
	decision := scope.Check("127.0.0.1:8080", core.IntentClassInfo, time.Now())
	if decision.Allow || decision.Reason != core.ScopeReasonNoManifest {
		t.Fatalf("decision = %+v", decision)
	}
	if decision := scope.TargetsInScope([]string{"127.0.0.1:8080"}); decision.Allow {
		t.Fatal("a nil scope authorized a target")
	}
}

func TestScopeTargetsInScopeRequiresEveryAddress(t *testing.T) {
	scope := scopeFixture(t)
	if decision := scope.TargetsInScope([]string{"127.0.0.1:8080"}); !decision.Allow {
		t.Fatalf("denied a bound target: %s", decision.Reason)
	}
	if decision := scope.TargetsInScope([]string{"127.0.0.1:8080", "10.0.0.5:22"}); decision.Allow {
		t.Fatal("authorized a target set containing an out-of-scope address")
	}
	if decision := scope.TargetsInScope(nil); decision.Allow || decision.Reason != core.ScopeReasonOutOfScope {
		t.Fatalf("empty target set = %+v, want out_of_scope", decision)
	}
}

func TestScopeValidate(t *testing.T) {
	cases := map[string]func(*core.ScopeManifest){
		"missing id":                 func(s *core.ScopeManifest) { s.ID = "" },
		"missing authorization ref":  func(s *core.ScopeManifest) { s.AuthorizationRef = " " },
		"missing ranges":             func(s *core.ScopeManifest) { s.CIDRs = nil; s.Domains = nil },
		"bad cidr":                   func(s *core.ScopeManifest) { s.CIDRs = []string{"10.0.0.0/33"} },
		"bad domain":                 func(s *core.ScopeManifest) { s.Domains = []string{"http://example.test"} },
		"bad exclusion":              func(s *core.ScopeManifest) { s.Exclusions = []string{""} },
		"bad port":                   func(s *core.ScopeManifest) { s.Ports = []int{70000} },
		"negative rate":              func(s *core.ScopeManifest) { s.MaxRatePerMinute = -1 },
		"unknown class":              func(s *core.ScopeManifest) { s.AllowedClasses = []core.IntentClass{"lateral"} },
		"window ends before starts":  func(s *core.ScopeManifest) { *s.NotAfter = s.NotBefore.Add(-time.Hour) },
		"window ends when it starts": func(s *core.ScopeManifest) { *s.NotAfter = *s.NotBefore },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			scope := scopeFixture(t)
			mutate(scope)
			if err := scope.Validate(); err == nil {
				t.Fatal("invalid scope accepted")
			}
		})
	}
}

func TestScopeDigestIsStableAndSensitive(t *testing.T) {
	first, err := scopeFixture(t).Digest()
	if err != nil {
		t.Fatal(err)
	}
	second, err := scopeFixture(t).Digest()
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("digest is not stable: %q vs %q", first, second)
	}
	changed := scopeFixture(t)
	changed.Ports = []int{8081}
	other, err := changed.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Fatal("changing the scope did not change its digest")
	}
}

func TestScopeCheckWindow(t *testing.T) {
	scope := scopeFixture(t)
	if err := scope.CheckWindow(time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("inside window rejected: %v", err)
	}
	if err := scope.CheckWindow(time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("expired window accepted")
	}
	// The window is a creation-time check; loading an expired scope must stay
	// possible so a finished Run remains readable.
	if err := scope.Validate(); err != nil {
		t.Fatalf("expired scope no longer validates structurally: %v", err)
	}
}
