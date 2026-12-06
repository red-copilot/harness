package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/internal/config"
)

func TestTargetsAreStrictAtomicAndETagged(t *testing.T) {
	root := t.TempDir()
	sidecar, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	target, err := sidecar.CreateTarget(Target{ID: "target-1", Name: "Lab", Addresses: []string{"10.0.0.1:80"}})
	if err != nil {
		t.Fatal(err)
	}
	if target.ETag == "" {
		t.Fatal("missing ETag")
	}
	info, err := os.Stat(filepath.Join(root, "targets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("targets.yaml permissions = %o", info.Mode().Perm())
	}
	if _, err := sidecar.UpdateTarget("target-1", `"stale"`, Target{ID: "target-1", Name: "Lab", Addresses: []string{"10.0.0.2"}}); err == nil {
		t.Fatal("stale ETag accepted")
	}
	if _, err := sidecar.UpdateTarget("target-1", target.ETag, Target{ID: "target-1", Name: "Lab", Addresses: []string{"10.0.0.2"}}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.GetTarget("target-1")
	if err != nil || got.Addresses[0] != "10.0.0.2" {
		t.Fatalf("reloaded target = %+v err=%v", got, err)
	}
}

func TestUnknownTargetFieldsFailClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "targets.yaml"), []byte("version: workbench/v1\ntargets:\n  - id: t\n    name: T\n    addresses: [10.0.0.1]\n    image: alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); err == nil {
		t.Fatal("unknown target field accepted")
	}
}

func TestTargetDeleteRejectsRunReferences(t *testing.T) {
	sidecar, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sidecar.CreateTarget(Target{ID: "target-1", Name: "Lab", Addresses: []string{"10.0.0.1"}}); err != nil {
		t.Fatal(err)
	}
	if err := sidecar.AppendRunIndex(RunIndexRecord{RunID: "run-1", PresetID: "p", TargetID: "target-1", Actor: "alice", Status: IndexQueued}); err != nil {
		t.Fatal(err)
	}
	if err := sidecar.DeleteTarget("target-1"); err == nil || !strings.Contains(err.Error(), "referenced") {
		t.Fatalf("delete err = %v", err)
	}
}

func TestAuditChainDetectsTampering(t *testing.T) {
	root := t.TempDir()
	sidecar, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sidecar.AppendAudit(AuditEntry{Actor: "alice", Role: "operator", Action: "run.start", Target: "run-1", Outcome: "allowed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sidecar.AppendAudit(AuditEntry{Actor: "alice", Role: "operator", Action: "run.cancel", Target: "run-1", Outcome: "allowed"}); err != nil {
		t.Fatal(err)
	}
	if err := sidecar.VerifyAudit(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "audit.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `"action":"run.start"`, `"action":"run.forged"`, 1))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); err == nil || !strings.Contains(err.Error(), "audit chain invalid") {
		t.Fatalf("tampered audit err = %v", err)
	}
}

func TestPresetRejectsInlineSecretsAndDockerSocket(t *testing.T) {
	base := Preset{
		ID: "default", Name: "Default",
		Reasoner: config.AgentFileSpec{ID: "planner"}, Executor: config.AgentFileSpec{ID: "executor"},
	}
	inline := base
	inline.Executor.Env = map[string]string{"API_KEY": "secret"}
	if err := ValidatePreset(inline); err == nil || !strings.Contains(err.Error(), "env values") {
		t.Fatalf("inline env err = %v", err)
	}
	socket := base
	socket.Reasoner.Mounts = []harness.Mount{{Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"}}
	if err := ValidatePreset(socket); err == nil || !strings.Contains(err.Error(), "docker") {
		t.Fatalf("docker socket err = %v", err)
	}
}

func TestExampleWorkbenchPresetLoads(t *testing.T) {
	root := filepath.Join("..", "..", "..", "examples", "workbench")
	sidecar, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(sidecar.Presets()) == 0 {
		t.Fatal("example preset did not load")
	}
}
