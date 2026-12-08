package docker_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/sandbox/docker"
)

// fakeDocker records every docker invocation, one command per line.
func fakeDocker(t *testing.T) (path, logPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "docker.log")
	t.Setenv("FAKE_DOCKER_LOG", logPath)
	path = filepath.Join(dir, "docker")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FAKE_DOCKER_LOG\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, logPath
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(data)
}

// innerProvisioner returns a container-backed binding without touching docker.
type innerProvisioner struct {
	binding harness.TargetBinding
	closed  int
}

func (p *innerProvisioner) Provision(context.Context, harness.ProvisionRequest) (harness.TargetBinding, error) {
	return p.binding, nil
}

func (p *innerProvisioner) Close(context.Context, harness.TargetBinding) error {
	p.closed++
	return nil
}

func containerBinding() harness.TargetBinding {
	return harness.TargetBinding{
		TargetID: "target-1", Addresses: []string{"target:18080"}, Isolation: harness.IsolationCallerManaged,
		Runtime: &harness.TargetRuntime{ContainerName: "harness_target_run1", Network: "harness_net_run1"},
	}
}

// TestEgressProvisionerBuildsAControlledExit is the deployment contract: an
// internal network, the target attached to it, and a proxy that is the only
// member with a route out.
func TestEgressProvisionerBuildsAControlledExit(t *testing.T) {
	dockerPath, logPath := fakeDocker(t)
	inner := &innerProvisioner{binding: containerBinding()}
	provisioner := docker.EgressProvisioner{
		Inner: inner,
		Spec: docker.EgressSpec{
			Docker: dockerPath, Image: "harness-egress:test",
			Allow: []string{"api.provider.test:443"}, Owner: "owner",
		},
	}
	binding, err := provisioner.Provision(context.Background(), harness.ProvisionRequest{
		RunID: "run1", Task: harness.Task{ID: "task"}, Target: harness.TargetSpec{ID: "target-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if binding.Runtime.EgressProxy != "http://harness_egress_proxy_run1:3128" {
		t.Fatalf("egress proxy = %q", binding.Runtime.EgressProxy)
	}
	if binding.Runtime.Network != "harness_egress_run1" {
		t.Fatalf("network = %q, want the egress network", binding.Runtime.Network)
	}
	log := readLog(t, logPath)
	for _, want := range []string{
		"network create --internal",
		"network connect --alias target harness_egress_run1 harness_target_run1",
		"run -d --name harness_egress_proxy_run1 --network bridge",
		"--allow api.provider.test:443",
		"network connect harness_egress_run1 harness_egress_proxy_run1",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("docker log missing %q:\n%s", want, log)
		}
	}
}

// TestEgressProvisionerRefusesNonContainerTarget: egress enforcement cannot be
// bolted onto a target the runtime does not own.
func TestEgressProvisionerRefusesNonContainerTarget(t *testing.T) {
	dockerPath, _ := fakeDocker(t)
	inner := &innerProvisioner{binding: harness.TargetBinding{TargetID: "target-1", Isolation: harness.IsolationCallerManaged}}
	provisioner := docker.EgressProvisioner{
		Inner: inner,
		Spec:  docker.EgressSpec{Docker: dockerPath, Image: "harness-egress:test", Allow: []string{"api:443"}},
	}
	if _, err := provisioner.Provision(context.Background(), harness.ProvisionRequest{RunID: "run1"}); err == nil {
		t.Fatal("egress enforcement accepted a target with no container")
	}
	if inner.closed != 1 {
		t.Fatalf("inner target was not closed after a failed attach")
	}
}

func TestEgressSpecValidate(t *testing.T) {
	cases := map[string]docker.EgressSpec{
		"no image":    {Allow: []string{"api:443"}},
		"no allow":    {Image: "harness-egress:test"},
		"empty entry": {Image: "harness-egress:test", Allow: []string{" "}},
		"bad port":    {Image: "harness-egress:test", Allow: []string{"api:443"}, ProxyPort: 70000},
	}
	for name, spec := range cases {
		if err := spec.Validate(); err == nil {
			t.Fatalf("%s: invalid spec accepted", name)
		}
	}
	valid := docker.EgressSpec{Image: "harness-egress:test", Allow: []string{"api:443"}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
}

// TestEgressProvisionerRequiresTheAliasAddress: an egress-enforced Run may only
// address the target by its in-network alias, so the scope names exactly what
// the agent can reach.
func TestEgressProvisionerRequiresTheAliasAddress(t *testing.T) {
	dockerPath, _ := fakeDocker(t)
	binding := containerBinding()
	binding.Addresses = []string{"0.0.0.0:18080"}
	inner := &innerProvisioner{binding: binding}
	provisioner := docker.EgressProvisioner{
		Inner: inner,
		Spec:  docker.EgressSpec{Docker: dockerPath, Image: "harness-egress:test", Allow: []string{"api:443"}},
	}
	if _, err := provisioner.Provision(context.Background(), harness.ProvisionRequest{RunID: "run1"}); err == nil {
		t.Fatal("a published host address was accepted under egress enforcement")
	}
	if inner.closed != 1 {
		t.Fatal("inner target was not closed after a rejected address")
	}
}
