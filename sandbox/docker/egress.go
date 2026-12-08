package docker

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/internal/naming"
)

// EgressTargetAlias is the stable in-network name of the target. Agents address
// the target as target:<port>; an operator who enables egress must declare the
// target that way, because the published host address has no route from the
// internal network and silently rewriting it would change what the scope
// authorized.
const EgressTargetAlias = "target"

// EgressSpec describes the allowlist proxy that turns a run network into a
// default-deny network. It is deployment configuration, not Run configuration:
// the image and the allowlist do not change per Run.
type EgressSpec struct {
	// Image runs cmd/harness-egress.
	Image string
	// Allow lists the destinations the agent may reach, as host:port or
	// cidr:port with an explicit port. At least one entry is required.
	Allow []string
	// ProxyPort is the proxy's listen port inside the network. Zero means 3128.
	ProxyPort int
	// Docker binary. Empty means "docker".
	Docker string
	// Owner scopes orphan cleanup, as it does for targets.
	Owner string
}

// Validate rejects an egress configuration that cannot enforce anything.
func (s EgressSpec) Validate() error {
	if strings.TrimSpace(s.Image) == "" {
		return fmt.Errorf("egress proxy image is required")
	}
	if len(s.Allow) == 0 {
		return fmt.Errorf("egress allowlist is required: a proxy with no rule blocks every destination")
	}
	for _, entry := range s.Allow {
		if strings.TrimSpace(entry) == "" {
			return fmt.Errorf("egress allowlist contains an empty entry")
		}
	}
	if s.ProxyPort < 0 || s.ProxyPort > 65535 {
		return fmt.Errorf("egress proxy port %d is out of range", s.ProxyPort)
	}
	return nil
}

// proxyPort returns the effective listen port.
func (s EgressSpec) proxyPort() int {
	if s.ProxyPort == 0 {
		return 3128
	}
	return s.ProxyPort
}

// EgressProvisioner wraps a Docker-backed target provisioner and makes the run
// network a controlled exit: an internal network with the allowlist proxy as
// the only member that can reach the outside.
//
// It is deliberately not wired into the default composition: enforcing egress
// changes how the target is addressed inside the run network, which is an
// authorization-relevant change an operator has to make on purpose.
type EgressProvisioner struct {
	Inner harness.TargetProvisioner
	Spec  EgressSpec
}

// egressRuntime is what Provision adds to the binding.
type egressRuntime struct {
	network    string
	proxyName  string
	proxyURL   string
	container  string
	createdNet bool
}

// Provision starts the target, then builds the internal network and the proxy
// around it.
func (p EgressProvisioner) Provision(ctx context.Context, req harness.ProvisionRequest) (harness.TargetBinding, error) {
	if err := p.Spec.Validate(); err != nil {
		return harness.TargetBinding{}, err
	}
	if p.Inner == nil {
		return harness.TargetBinding{}, fmt.Errorf("egress provisioning requires an inner target provisioner")
	}
	binding, err := p.Inner.Provision(ctx, req)
	if err != nil {
		return harness.TargetBinding{}, err
	}
	if binding.Runtime == nil || binding.Runtime.ContainerName == "" {
		_ = p.Inner.Close(ctx, binding)
		return harness.TargetBinding{}, fmt.Errorf("egress enforcement requires a container target (kind: image); target %q has no container", binding.TargetID)
	}
	runtime, err := p.start(ctx, req, binding)
	if err != nil {
		_ = p.Inner.Close(ctx, binding)
		return harness.TargetBinding{}, err
	}
	binding.Runtime.Network = runtime.network
	binding.Runtime.EgressProxy = runtime.proxyURL
	return binding, nil
}

func (p EgressProvisioner) start(ctx context.Context, req harness.ProvisionRequest, binding harness.TargetBinding) (egressRuntime, error) {
	docker := p.Spec.Docker
	if docker == "" {
		docker = "docker"
	}
	identifier := naming.Identifier(req.RunID, "egress")
	network := "harness_egress_" + identifier
	proxyName := "harness_egress_proxy_" + identifier
	runtime := egressRuntime{network: network, proxyName: proxyName, container: binding.Runtime.ContainerName, createdNet: true}

	// An internal network has no route off the host, so the proxy is the only
	// way out even for a client that ignores HTTPS_PROXY.
	if err := run(ctx, docker, "network", "create", "--internal",
		"--label", "harness.managed=true", "--label", "harness.run_id="+req.RunID,
		"--label", "harness.owner="+ownerLabel(p.Spec.Owner), network); err != nil {
		return runtime, fmt.Errorf("create egress network: %w", err)
	}
	if err := ValidateEgressAddresses(binding.Addresses); err != nil {
		_ = run(ctx, docker, "network", "rm", "-f", network)
		return runtime, err
	}
	if err := run(ctx, docker, "network", "connect", "--alias", EgressTargetAlias, network, binding.Runtime.ContainerName); err != nil {
		_ = run(ctx, docker, "network", "rm", network)
		return runtime, fmt.Errorf("attach target to egress network: %w", err)
	}
	args := []string{"run", "-d", "--name", proxyName, "--network", "bridge",
		"--label", "harness.managed=true", "--label", "harness.run_id=" + req.RunID,
		"--label", "harness.owner=" + ownerLabel(p.Spec.Owner),
		p.Spec.Image, "--addr", fmt.Sprintf(":%d", p.Spec.proxyPort()), "--audit", "-"}
	for _, entry := range p.Spec.Allow {
		args = append(args, "--allow", entry)
	}
	if err := run(ctx, docker, args...); err != nil {
		_ = run(ctx, docker, "network", "rm", "-f", network)
		return runtime, fmt.Errorf("start egress proxy: %w", err)
	}
	if err := run(ctx, docker, "network", "connect", network, proxyName); err != nil {
		_ = run(ctx, docker, "rm", "-f", proxyName)
		_ = run(ctx, docker, "network", "rm", "-f", network)
		return runtime, fmt.Errorf("attach egress proxy to the run network: %w", err)
	}
	runtime.proxyURL = fmt.Sprintf("http://%s:%d", proxyName, p.Spec.proxyPort())
	return runtime, nil
}

// ValidateEgressAddresses keeps the authorization honest: an egress-enforced
// Run may only address the target by its in-network alias, so the scope that
// authorized it names exactly what the agent can reach.
func ValidateEgressAddresses(addresses []string) error {
	if len(addresses) == 0 {
		return fmt.Errorf("egress enforcement requires at least one target address of the form %s:<port>", EgressTargetAlias)
	}
	for _, address := range addresses {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("egress enforcement requires host:port target addresses, have %q", address)
		}
		if host != EgressTargetAlias {
			return fmt.Errorf("egress enforcement requires target addresses of the form %s:<port>, have %q", EgressTargetAlias, address)
		}
	}
	return nil
}

// Close tears the proxy and the network down, then closes the target. The names
// come from the binding itself, so Close works even after a resume that never
// saw this process's Provision call.
func (p EgressProvisioner) Close(ctx context.Context, binding harness.TargetBinding) error {
	docker := p.Spec.Docker
	if docker == "" {
		docker = "docker"
	}
	if binding.Runtime != nil && binding.Runtime.EgressProxy != "" {
		proxyName := strings.TrimPrefix(binding.Runtime.EgressProxy, "http://")
		if index := strings.Index(proxyName, ":"); index > 0 {
			proxyName = proxyName[:index]
		}
		_ = run(ctx, docker, "rm", "-f", proxyName)
		if binding.Runtime.Network != "" {
			_ = run(ctx, docker, "network", "rm", "-f", binding.Runtime.Network)
		}
	}
	if p.Inner == nil {
		return nil
	}
	return p.Inner.Close(ctx, binding)
}
