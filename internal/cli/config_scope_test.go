package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/sandbox/docker"
)

const scopedConfig = `apiVersion: harness/v4
task:
  id: task-1
  objective: test target
target:
  id: target-1
  addresses: ["127.0.0.1:8080"]
  isolation: caller_managed
scope:
  id: scope-1
  customer: internal
  engagement: mcl
  authorization_ref: LAB-1
  cidrs: [127.0.0.1/32]
  domains: [example.test]
  ports: [8080]
  exclusions: [127.0.0.2/32]
  not_before: 2026-12-08T00:00:00Z
  not_after: 2026-12-08T02:00:00Z
  allowed_classes: [info, exploit]
reasoner:
  id: reasoner
  runtime: {provider: test, model: plan}
executor:
  id: exec-1
policy:
  scope:
    required: true
  verification:
    min_level_for_success: 2
`

func writeScopedConfig(t *testing.T, body string) (*FileConfig, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(path)
}

func TestScopeBlockDecodesIntoTheDomainEnvelope(t *testing.T) {
	cfg, err := writeScopedConfig(t, scopedConfig)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := cfg.ToKernelSpec(nil, "owner")
	if err != nil {
		t.Fatal(err)
	}
	scope := spec.Scope
	if scope == nil {
		t.Fatal("scope did not reach the kernel spec")
	}
	if scope.ID != "scope-1" || scope.AuthorizationRef != "LAB-1" {
		t.Fatalf("scope identity = %+v", scope)
	}
	if len(scope.CIDRs) != 1 || scope.CIDRs[0] != "127.0.0.1/32" {
		t.Fatalf("scope cidrs = %v", scope.CIDRs)
	}
	if len(scope.AllowedClasses) != 2 || scope.AllowedClasses[1] != harness.IntentClassExploit {
		t.Fatalf("scope classes = %v", scope.AllowedClasses)
	}
	notAfter, err := time.Parse(time.RFC3339, "2026-12-08T02:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if scope.NotAfter == nil || !scope.NotAfter.Equal(notAfter) {
		t.Fatalf("scope not_after = %v", scope.NotAfter)
	}
	if !spec.Policy.ScopeRequired() {
		t.Fatal("policy scope.required did not reach the kernel spec")
	}
	if spec.Policy.MinLevelForSuccess() != harness.VerifyLevelObserved {
		t.Fatalf("min level = %d, want 2", spec.Policy.MinLevelForSuccess())
	}
}

func TestConfigWithoutScopeKeepsTheLegacyPolicy(t *testing.T) {
	cfg, err := writeScopedConfig(t, `apiVersion: harness/v4
task:
  id: task-1
  objective: test target
target:
  id: target-1
  addresses: ["127.0.0.1:8080"]
reasoner:
  id: reasoner
  runtime: {provider: test, model: plan}
executor:
  id: exec-1
`)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := cfg.ToKernelSpec(nil, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Scope != nil {
		t.Fatal("config without a scope block produced a scope")
	}
	if spec.Policy.Scope != nil || spec.Policy.Verification != nil {
		t.Fatal("config without policy blocks produced policy pointers")
	}
	// The encoded policy of a legacy config must stay byte-identical, because
	// it is part of the manifest the journal chains to.
	encoded, err := core.CanonicalJSON(spec.Policy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "scope") || strings.Contains(string(encoded), "verification") {
		t.Fatalf("legacy policy gained a scope block: %s", encoded)
	}
}

func TestInvalidScopeBlockFailsLoudly(t *testing.T) {
	cases := map[string]string{
		"missing authorization": strings.Replace(scopedConfig, "  authorization_ref: LAB-1\n", "", 1),
		"bad cidr":              strings.Replace(scopedConfig, "cidrs: [127.0.0.1/32]", "cidrs: [127.0.0.1/64]", 1),
		"bad timestamp":         strings.Replace(scopedConfig, "not_after: 2026-12-08T02:00:00Z", "not_after: tomorrow", 1),
		"unknown key":           strings.Replace(scopedConfig, "  ports: [8080]", "  ports: [8080]\n  allow_everything: true", 1),
		"unknown class":         strings.Replace(scopedConfig, "allowed_classes: [info, exploit]", "allowed_classes: [lateral]", 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := writeScopedConfig(t, body)
			if err != nil {
				// A strict decoder rejects unknown keys before conversion.
				return
			}
			if _, err := cfg.ToKernelSpec(nil, "owner"); err == nil {
				t.Fatal("invalid scope config produced a kernel spec")
			}
		})
	}
}

func TestEgressEnforcementRequiresADockerTargetAndTheAliasAddress(t *testing.T) {
	egressBlock := "  egress:\n    enforce: true\n    image: harness-egress:test\n    allow: [api.provider.test:443]\n"
	base := `apiVersion: harness/v4
task:
  id: task-1
  objective: test target
target:
  kind: %s
  id: target-1
  addresses: [%s]
%s
scope:
  id: scope-1
  authorization_ref: LAB-1
  domains: [target]
  ports: [8080]
%s
reasoner:
  id: reasoner
  runtime: {provider: test, model: plan}
executor:
  id: exec-1
`
	published := "  ports: [\"18080:8080\"]\n"
	cases := map[string]struct {
		kind, address, ports string
		wantErr              bool
	}{
		"image target with alias address": {"image", "target:8080", published, false},
		"external target":                 {"external", "target:8080", "", true},
		"published host address":          {"image", "0.0.0.0:8080", published, true},
		"address without port":            {"image", "target", published, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := fmt.Sprintf(base, tc.kind, tc.address, tc.ports, egressBlock)
			cfg, err := writeScopedConfig(t, body)
			if err != nil {
				if tc.wantErr {
					return
				}
				t.Fatalf("load config: %v", err)
			}
			spec, err := cfg.ToKernelSpec(nil, "owner")
			if tc.wantErr {
				if err == nil {
					t.Fatal("unenforceable egress configuration was accepted")
				}
				return
			}
			if err != nil {
				t.Fatalf("valid egress configuration rejected: %v", err)
			}
			if _, ok := spec.Provisioner.(docker.EgressProvisioner); !ok {
				t.Fatalf("provisioner = %T, want an egress provisioner", spec.Provisioner)
			}
		})
	}
}
