// Package config owns strict run and preset configuration decoding and the
// composition registry that turns a validated file into kernel adapters.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/pi"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/verify"
)

// PolicyFile keeps the established flat exploration keys while mapping them
// into the canonical RunPolicy before validation and execution.
type PolicyFile struct {
	MaxTotalIntents             int           `json:"max_total_intents,omitempty" yaml:"max_total_intents,omitempty"`
	MaxAttemptsPerIntent        int           `json:"max_attempts_per_intent,omitempty" yaml:"max_attempts_per_intent,omitempty"`
	MaxToolCallsPerAttempt      int           `json:"max_tool_calls_per_attempt,omitempty" yaml:"max_tool_calls_per_attempt,omitempty"`
	MaxWallTimePerAttempt       time.Duration `json:"max_wall_time_per_attempt,omitempty" yaml:"max_wall_time_per_attempt,omitempty"`
	MaxConcurrentAttempts       int           `json:"max_concurrent_attempts,omitempty" yaml:"max_concurrent_attempts,omitempty"`
	MaxProposals                int           `json:"max_proposals,omitempty" yaml:"max_proposals,omitempty"`
	HintFile                    string        `json:"hint_file,omitempty" yaml:"hint_file,omitempty"`
	SettleGrace                 time.Duration `json:"settle_grace,omitempty" yaml:"settle_grace,omitempty"`
	StopSignalFile              string        `json:"stop_signal_file,omitempty" yaml:"stop_signal_file,omitempty"`
	ConcludeTimeout             time.Duration `json:"conclude_timeout,omitempty" yaml:"conclude_timeout,omitempty"`
	StagnationRounds            int           `json:"stagnation_rounds,omitempty" yaml:"stagnation_rounds,omitempty"`
	MaxReasonerToolCalls        int           `json:"max_reasoner_tool_calls,omitempty" yaml:"max_reasoner_tool_calls,omitempty"`
	MaxReasonerWallTime         time.Duration `json:"max_reasoner_wall_time,omitempty" yaml:"max_reasoner_wall_time,omitempty"`
	MaxReasonerFailures         int           `json:"max_reasoner_failures,omitempty" yaml:"max_reasoner_failures,omitempty"`
	MaxAuthorityObserveFailures int           `json:"max_authority_observe_failures,omitempty" yaml:"max_authority_observe_failures,omitempty"`
	PlannerHeartbeat            time.Duration `json:"planner_heartbeat,omitempty" yaml:"planner_heartbeat,omitempty"`
	EnginePollInterval          time.Duration `json:"engine_poll_interval,omitempty" yaml:"engine_poll_interval,omitempty"`
	DrainTimeout                time.Duration `json:"drain_timeout,omitempty" yaml:"drain_timeout,omitempty"`
	AbortTimeout                time.Duration `json:"abort_timeout,omitempty" yaml:"abort_timeout,omitempty"`
	// ScopePolicy and Verification stay nil unless the file declares them, so a
	// config without these blocks produces the same policy as before.
	Scope        *ScopePolicyFile        `json:"scope,omitempty" yaml:"scope,omitempty"`
	Verification *VerificationPolicyFile `json:"verification,omitempty" yaml:"verification,omitempty"`
}

// ScopePolicyFile declares whether a Run must carry an authorization envelope.
type ScopePolicyFile struct {
	Required bool `json:"required,omitempty" yaml:"required,omitempty"`
}

// VerificationPolicyFile sets the evidence level a successful verdict must
// reach. Zero keeps the historical behaviour.
type VerificationPolicyFile struct {
	MinLevelForSuccess int `json:"min_level_for_success,omitempty" yaml:"min_level_for_success,omitempty"`
}

// ScopeFileConfig is the declarative authorization envelope. Times are RFC3339
// strings so a malformed value produces a field-level error, not a decode
// failure with no field name.
type ScopeFileConfig struct {
	ID               string            `json:"id" yaml:"id"`
	Customer         string            `json:"customer,omitempty" yaml:"customer,omitempty"`
	Engagement       string            `json:"engagement,omitempty" yaml:"engagement,omitempty"`
	AuthorizationRef string            `json:"authorization_ref" yaml:"authorization_ref"`
	CIDRs            []string          `json:"cidrs,omitempty" yaml:"cidrs,omitempty"`
	Domains          []string          `json:"domains,omitempty" yaml:"domains,omitempty"`
	Ports            []int             `json:"ports,omitempty" yaml:"ports,omitempty"`
	Exclusions       []string          `json:"exclusions,omitempty" yaml:"exclusions,omitempty"`
	NotBefore        string            `json:"not_before,omitempty" yaml:"not_before,omitempty"`
	NotAfter         string            `json:"not_after,omitempty" yaml:"not_after,omitempty"`
	MaxRatePerMinute int               `json:"max_rate_per_minute,omitempty" yaml:"max_rate_per_minute,omitempty"`
	AllowedClasses   []string          `json:"allowed_classes,omitempty" yaml:"allowed_classes,omitempty"`
	DeniedTechniques []string          `json:"denied_techniques,omitempty" yaml:"denied_techniques,omitempty"`
	DataHandling     string            `json:"data_handling,omitempty" yaml:"data_handling,omitempty"`
	Egress           *EgressFileConfig `json:"egress,omitempty" yaml:"egress,omitempty"`
}

// EgressFileConfig turns the run network into a controlled exit. It is opt-in
// because it changes how the target is addressed inside the network.
type EgressFileConfig struct {
	Enforce   bool     `json:"enforce,omitempty" yaml:"enforce,omitempty"`
	Allow     []string `json:"allow,omitempty" yaml:"allow,omitempty"`
	Image     string   `json:"image,omitempty" yaml:"image,omitempty"`
	ProxyPort int      `json:"proxy_port,omitempty" yaml:"proxy_port,omitempty"`
}

// toDocker converts the declarative egress block into the adapter spec.
func (e *EgressFileConfig) toDocker(owner string) docker.EgressSpec {
	if e == nil {
		return docker.EgressSpec{}
	}
	return docker.EgressSpec{
		Image: e.Image, Allow: append([]string(nil), e.Allow...),
		ProxyPort: e.ProxyPort, Owner: owner,
	}
}

// ToScope converts the declarative envelope into the domain type.
func (s *ScopeFileConfig) ToScope() (*harness.ScopeManifest, error) {
	if s == nil {
		return nil, nil
	}
	manifest := &harness.ScopeManifest{
		ID: s.ID, Customer: s.Customer, Engagement: s.Engagement,
		AuthorizationRef: s.AuthorizationRef,
		CIDRs:            append([]string(nil), s.CIDRs...),
		Domains:          append([]string(nil), s.Domains...),
		Ports:            append([]int(nil), s.Ports...),
		Exclusions:       append([]string(nil), s.Exclusions...),
		MaxRatePerMinute: s.MaxRatePerMinute,
		DeniedTechniques: append([]string(nil), s.DeniedTechniques...),
		DataHandling:     s.DataHandling,
	}
	for _, class := range s.AllowedClasses {
		manifest.AllowedClasses = append(manifest.AllowedClasses, harness.IntentClass(class))
	}
	if s.NotBefore != "" {
		at, err := time.Parse(time.RFC3339, s.NotBefore)
		if err != nil {
			return nil, fmt.Errorf("scope not_before: %w", err)
		}
		manifest.NotBefore = &at
	}
	if s.NotAfter != "" {
		at, err := time.Parse(time.RFC3339, s.NotAfter)
		if err != nil {
			return nil, fmt.Errorf("scope not_after: %w", err)
		}
		manifest.NotAfter = &at
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	return manifest, nil
}

func (p PolicyFile) ToRunPolicy() harness.RunPolicy {
	policy := harness.DefaultRunPolicy()
	policy.Exploration = harness.ExplorationPolicy{
		MaxTotalIntents:      p.MaxTotalIntents,
		MaxAttemptsPerIntent: p.MaxAttemptsPerIntent, MaxToolCallsPerAttempt: p.MaxToolCallsPerAttempt,
		MaxWallTimePerAttempt: p.MaxWallTimePerAttempt, MaxConcurrentAttempts: p.MaxConcurrentAttempts,
		MaxProposals: p.MaxProposals,
		HintFile:     p.HintFile, SettleGrace: p.SettleGrace,
		StopSignalFile:   p.StopSignalFile,
		ConcludeTimeout:  p.ConcludeTimeout,
		StagnationRounds: p.StagnationRounds, MaxReasonerToolCalls: p.MaxReasonerToolCalls,
		MaxReasonerWallTime: p.MaxReasonerWallTime, MaxReasonerFailures: p.MaxReasonerFailures,
		MaxAuthorityObserveFailures: p.MaxAuthorityObserveFailures,
		PlannerHeartbeat:            p.PlannerHeartbeat,
		EnginePollInterval:          p.EnginePollInterval, DrainTimeout: p.DrainTimeout, AbortTimeout: p.AbortTimeout,
	}
	if p.Scope != nil {
		policy.Scope = &harness.ScopePolicy{Required: p.Scope.Required}
	}
	if p.Verification != nil {
		policy.Verification = &harness.VerificationPolicy{
			MinLevelForSuccess: harness.VerificationLevel(p.Verification.MinLevelForSuccess),
		}
	}
	return harness.NormalizeRunPolicy(policy)
}

type BudgetFile struct {
	WallTimeSeconds int     `json:"wall_time_seconds,omitempty" yaml:"wall_time_seconds,omitempty"`
	MaxTokens       int     `json:"max_tokens,omitempty" yaml:"max_tokens,omitempty"`
	MaxModelCalls   int     `json:"max_model_calls,omitempty" yaml:"max_model_calls,omitempty"`
	MaxToolCalls    int     `json:"max_tool_calls,omitempty" yaml:"max_tool_calls,omitempty"`
	MaxCostUSD      float64 `json:"max_cost_usd,omitempty" yaml:"max_cost_usd,omitempty"`
}

type TargetFileConfig struct {
	Kind        string   `json:"kind,omitempty" yaml:"kind,omitempty"`
	ID          string   `json:"id,omitempty" yaml:"id,omitempty"`
	Addresses   []string `json:"addresses,omitempty" yaml:"addresses,omitempty"`
	Isolation   string   `json:"isolation,omitempty" yaml:"isolation,omitempty"`
	Image       string   `json:"image,omitempty" yaml:"image,omitempty"`
	Command     []string `json:"command,omitempty" yaml:"command,omitempty"`
	Ports       []string `json:"ports,omitempty" yaml:"ports,omitempty"`
	Network     string   `json:"network,omitempty" yaml:"network,omitempty"`
	ComposeFile string   `json:"compose_file,omitempty" yaml:"compose_file,omitempty"`
	ProjectName string   `json:"project_name,omitempty" yaml:"project_name,omitempty"`
	Service     string   `json:"service,omitempty" yaml:"service,omitempty"`
	Port        string   `json:"port,omitempty" yaml:"port,omitempty"`
}

type AgentFileSpec struct {
	ID            string               `json:"id" yaml:"id"`
	Image         string               `json:"image,omitempty" yaml:"image,omitempty"`
	Command       []string             `json:"command,omitempty" yaml:"command,omitempty"`
	Env           map[string]string    `json:"env,omitempty" yaml:"env,omitempty"`
	EnvFrom       []string             `json:"env_from,omitempty" yaml:"env_from,omitempty"`
	Mounts        []harness.Mount      `json:"mounts,omitempty" yaml:"mounts,omitempty"`
	Network       string               `json:"network,omitempty" yaml:"network,omitempty"`
	CapAdd        []string             `json:"cap_add,omitempty" yaml:"cap_add,omitempty"`
	Resources     harness.ResourceSpec `json:"resources,omitempty" yaml:"resources,omitempty"`
	RuntimeConfig any                  `json:"runtime,omitempty" yaml:"runtime,omitempty"`
}

type FileConfig struct {
	APIVersion    string           `json:"apiVersion" yaml:"apiVersion"`
	Task          harness.Task     `json:"task" yaml:"task"`
	Target        TargetFileConfig `json:"target" yaml:"target"`
	Scope         *ScopeFileConfig `json:"scope,omitempty" yaml:"scope,omitempty"`
	Reasoner      AgentFileSpec    `json:"reasoner" yaml:"reasoner"`
	Executor      AgentFileSpec    `json:"executor" yaml:"executor"`
	Policy        PolicyFile       `json:"policy,omitempty" yaml:"policy,omitempty"`
	Budget        BudgetFile       `json:"budget,omitempty" yaml:"budget,omitempty"`
	SecretEnv     []string         `json:"secret_env,omitempty" yaml:"secret_env,omitempty"`
	WorkspaceRoot string           `json:"workspace_root,omitempty" yaml:"workspace_root,omitempty"`
	Verifier      *verify.Command  `json:"verifier,omitempty" yaml:"verifier,omitempty"`
}

func LoadConfig(path string) (*FileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	for _, legacy := range []string{"workflow", "pi", "agents", "targets", "exploration"} {
		if _, ok := raw[legacy]; ok {
			return nil, fmt.Errorf("legacy key %q is unsupported; use apiVersion harness/v4 (see examples/run.yaml)", legacy)
		}
	}
	var cfg FileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if cfg.APIVersion == "" {
		cfg.APIVersion = "harness/v4"
	}
	if cfg.APIVersion != "harness/v4" {
		return nil, fmt.Errorf("unsupported apiVersion %q", cfg.APIVersion)
	}
	if cfg.Target.Isolation == "" {
		cfg.Target.Isolation = string(harness.IsolationCallerManaged)
	}
	return &cfg, nil
}

// ToKernelSpec composes serializable configuration with deployment adapters
// for the v5 kernel. owner scopes Docker labels to the active database.
func (c *FileConfig) ToKernelSpec(starter pi.Starter, owner string) (kernel.Spec, error) {
	target := harness.TargetSpec{ID: c.Target.ID, Addresses: append([]string(nil), c.Target.Addresses...), Isolation: harness.IsolationMode(c.Target.Isolation)}
	policy := c.Policy.ToRunPolicy()
	policy.Budget = harness.Budget{WallTime: time.Duration(c.Budget.WallTimeSeconds) * time.Second, MaxTokens: c.Budget.MaxTokens, MaxModelCalls: c.Budget.MaxModelCalls, MaxToolCalls: c.Budget.MaxToolCalls, MaxCostUSD: c.Budget.MaxCostUSD}
	spec := kernel.Spec{
		Task: c.Task, Target: target, Policy: policy,
		SecretEnv: append([]string(nil), c.SecretEnv...), WorkspaceRoot: c.WorkspaceRoot,
		VerifierID: "verifier",
	}
	scope, scopeErr := c.Scope.ToScope()
	if scopeErr != nil {
		return kernel.Spec{}, fmt.Errorf("scope: %w", scopeErr)
	}
	spec.Scope = scope
	var err error
	reasoner, convertErr := c.Reasoner.toHarness()
	if convertErr != nil {
		return kernel.Spec{}, fmt.Errorf("reasoner: %w", convertErr)
	}
	spec.Reasoner, err = composeAgent(reasoner, starter)
	if err != nil {
		return kernel.Spec{}, fmt.Errorf("reasoner: %w", err)
	}
	executor, convertErr := c.Executor.toHarness()
	if convertErr != nil {
		return kernel.Spec{}, fmt.Errorf("executor: %w", convertErr)
	}
	executor, err = composeAgent(executor, starter)
	if err != nil {
		return kernel.Spec{}, fmt.Errorf("executor: %w", err)
	}
	spec.Executor = executor
	spec.Provisioner, err = BuildTarget(c.Target, owner)
	if err != nil {
		return kernel.Spec{}, err
	}
	if c.Scope != nil && c.Scope.Egress != nil && c.Scope.Egress.Enforce {
		if err := c.enableEgress(spec.Provisioner, owner, &spec); err != nil {
			return kernel.Spec{}, err
		}
	}
	if c.Verifier != nil {
		spec.Verifier = *c.Verifier
		spec.VerifierDigest = c.Verifier.BindingDigest()
	}
	return spec, nil
}

func (a AgentFileSpec) toHarness() (harness.AgentSpec, error) {
	var runtimeConfig json.RawMessage
	if a.RuntimeConfig != nil {
		encoded, err := json.Marshal(a.RuntimeConfig)
		if err != nil {
			return harness.AgentSpec{}, err
		}
		runtimeConfig = encoded
	}
	return harness.AgentSpec{ID: a.ID, Image: a.Image, Command: a.Command, Env: a.Env, EnvFrom: a.EnvFrom, Mounts: a.Mounts, Network: a.Network, CapAdd: a.CapAdd, Resources: a.Resources, RuntimeConfig: runtimeConfig}, nil
}

// composeAgent resolves the agent's declared runtime through the runtime
// registry. An empty runtime type keeps the Pi default.
func composeAgent(agent harness.AgentSpec, starter pi.Starter) (harness.AgentSpec, error) {
	runtime, err := BuildRuntime(agent.RuntimeConfig, starter)
	if err != nil {
		return agent, err
	}
	agent.Runtime = runtime
	return agent, nil
}

// enableEgress wraps the target provisioner so the run network becomes a
// controlled exit. It fails closed on every configuration that cannot actually
// be enforced, instead of starting a Run that claims isolation it does not have.
func (c *FileConfig) enableEgress(inner harness.TargetProvisioner, owner string, spec *kernel.Spec) error {
	if strings.ToLower(c.Target.Kind) != "image" {
		return fmt.Errorf("scope.egress.enforce requires target.kind: image; the runtime must own the target container")
	}
	if inner == nil {
		return fmt.Errorf("scope.egress.enforce requires a target provisioner")
	}
	egress := c.Scope.Egress.toDocker(owner)
	if err := egress.Validate(); err != nil {
		return fmt.Errorf("scope.egress: %w", err)
	}
	// The agent only reaches the target by its in-network alias, so the
	// authorization envelope has to name that alias. Otherwise the scope
	// authorizes an address the agent cannot use, and the gate would deny every
	// Intent for the wrong reason. The adapter owns the rule; config only frames
	// the refusal.
	if err := docker.ValidateEgressAddresses(c.Target.Addresses); err != nil {
		return fmt.Errorf("scope.egress.enforce: %w", err)
	}
	spec.Provisioner = docker.EgressProvisioner{Inner: inner, Spec: egress}
	return nil
}
