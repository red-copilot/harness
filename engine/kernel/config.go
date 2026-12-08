// Package kernel implements the Run lifecycle on the event-sourced journal.
package kernel

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// Config configures a v5 Runner.
type Config struct {
	Store           engine.V5Store
	Clock           engine.Clock
	IDs             engine.IDSource
	Secrets         engine.SecretSource
	Workspace       engine.Workspace
	WorkspaceRoot   string
	MaxSessions     int
	PollInterval    time.Duration
	CloseTimeout    time.Duration
	FinalizeTimeout time.Duration
}

// Spec binds serializable Run inputs to runtime adapters. Task, Target and
// Policy are used only when creating a Run; Resume uses the persisted manifest.
type Spec struct {
	Task   core.Task
	Target core.TargetSpec
	// Scope is the authorization envelope the dispatch gate enforces. Nil keeps
	// the historical ungated behaviour.
	Scope             *core.ScopeManifest
	Policy            core.RunPolicy
	Reasoner          engine.AgentSpec
	Executor          engine.AgentSpec
	ReasonStrategy    core.ReasonStrategy
	ExploreStrategy   core.ExploreStrategy
	Provisioner       engine.TargetProvisioner
	Verifier          engine.Verifier
	VerifierID        string
	VerifierDigest    string
	SecretEnv         []string
	KnownSecrets      []string
	WorkspaceRoot     string
	MaterializeSkills func(string) error
}

// Validate rejects incomplete adapter bindings before a Run is created.
func (s Spec) Validate() error {
	if strings.TrimSpace(s.Task.ID) == "" {
		return errors.New("task.id is required")
	}
	if strings.TrimSpace(s.Task.Objective) == "" {
		return errors.New("task.objective is required")
	}
	if strings.TrimSpace(s.Target.ID) == "" {
		return errors.New("target.id is required")
	}
	isolation := s.Target.Isolation
	if isolation == "" {
		isolation = core.IsolationCallerManaged
	}
	if isolation != core.IsolationCallerManaged {
		return fmt.Errorf("target.isolation %q is unsupported", isolation)
	}
	if strings.TrimSpace(s.Reasoner.ID) == "" || s.Reasoner.Runtime == nil {
		return errors.New("reasoner id and runtime are required")
	}
	if strings.TrimSpace(s.Executor.ID) == "" || s.Executor.Runtime == nil {
		return errors.New("executor id and runtime are required")
	}
	// A verifier is optional. Without one, a Run succeeds only when the
	// exploration graph proves every goal (VerdictAuthorityGraph). With one, its
	// verdict is a required negative check: a rejection, error, panic or timeout
	// fails the Run.
	if s.Verifier != nil && strings.TrimSpace(s.VerifierDigest) == "" {
		return errors.New("verifier config digest is required when a verifier is configured")
	}
	if s.Verifier == nil && strings.TrimSpace(s.VerifierDigest) != "" {
		return errors.New("verifier config digest requires a configured verifier")
	}
	policy := core.NormalizeRunPolicy(s.Policy)
	if err := core.ValidateRunPolicy(policy); err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	if s.Scope == nil {
		// Requiring a scope without supplying one is a configuration error, not
		// a Run that silently runs ungated.
		if policy.ScopeRequired() {
			return errors.New("policy requires a scope manifest but none was supplied")
		}
		return nil
	}
	if err := s.Scope.Validate(); err != nil {
		return fmt.Errorf("scope: %w", err)
	}
	// The declared addresses are checked here when the caller knows them. A
	// target whose addresses are resolved at provision time is checked again by
	// the dispatch gate against the real binding.
	if len(s.Target.Addresses) > 0 {
		if decision := s.Scope.TargetsInScope(s.Target.Addresses); !decision.Allow {
			return fmt.Errorf("scope does not authorize the target: %s", decision.Reason)
		}
	}
	return nil
}

// Manifest builds the immutable description persisted at creation.
func (s Spec) Manifest(runID string, at time.Time) core.Manifest {
	policy := core.NormalizeRunPolicy(s.Policy)
	verifierID := strings.TrimSpace(s.VerifierID)
	if verifierID == "" {
		verifierID = "verifier"
	}
	verifier := core.VerifierDescriptor{ID: verifierID}
	if s.Verifier != nil {
		verifier.ConfigDigest = s.VerifierDigest
	}
	return core.Manifest{
		SchemaVersion: core.ManifestSchemaVersion,
		RunID:         runID,
		Task:          s.Task,
		Target:        s.Target,
		Scope:         s.Scope,
		Policy:        policy,
		Reasoner:      s.Reasoner.Descriptor(),
		Executor:      s.Executor.Descriptor(),
		Verifier:      verifier,
		CreatedAt:     at.UTC(),
	}
}

// ValidateRunSpec is kept as a package-level helper for callers.
func ValidateRunSpec(spec Spec) error { return spec.Validate() }
