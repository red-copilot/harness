package core

import (
	"fmt"
	"time"
)

// ExplorationPolicy contains all mechanically enforced Claim/Intent limits.
type ExplorationPolicy struct {
	MaxTotalIntents        int           `json:"max_total_intents" yaml:"max_total_intents"`
	MaxAttemptsPerIntent   int           `json:"max_attempts_per_intent" yaml:"max_attempts_per_intent"`
	MaxToolCallsPerAttempt int           `json:"max_tool_calls_per_attempt" yaml:"max_tool_calls_per_attempt"`
	MaxWallTimePerAttempt  time.Duration `json:"max_wall_time_per_attempt" yaml:"max_wall_time_per_attempt"`
	// MaxConcurrentAttempts is the number of Executor slots one Run may fill.
	// One keeps the historical serial loop; values above one let the planner
	// dispatch several independent Intents to N workers at once.
	MaxConcurrentAttempts int `json:"max_concurrent_attempts" yaml:"max_concurrent_attempts"`
	// MaxProposals is the frontier-mode ceiling on Intents one Reason report
	// may queue. Zero (the default) keeps the historical rule: a report may
	// propose at most one Intent per free Executor slot, and a surplus is
	// rejected wholesale. A positive value lets Reason deposit that many
	// open Intents even when fewer slots are idle; the scheduler claims only
	// as many as there are free slots and does not call Reason again until
	// that frontier is empty. Zero is the off switch, not an unset value, so
	// NormalizeRunPolicy must not fill it. omitempty keeps a stored manifest
	// that predates the field byte-identical.
	MaxProposals int `json:"max_proposals,omitempty" yaml:"max_proposals,omitempty"`
	// StopSignalFile is a workspace-relative path whose existence ends an
	// attempt turn early. Empty (the default) disables the probe. Callers set it
	// to the artifact that proves the objective, so a worker that already
	// succeeded stops instead of burning its remaining budget.
	StopSignalFile string `json:"stop_signal_file,omitempty" yaml:"stop_signal_file,omitempty"`
	// HintFile is a workspace-relative file the operator may rewrite at any
	// time to inject guidance. Each distinct content is recorded once as a hint
	// graph node, so the planner and workers see it in their next turn. Empty
	// (the default) disables hint ingestion.
	HintFile             string        `json:"hint_file,omitempty" yaml:"hint_file,omitempty"`
	ConcludeTimeout      time.Duration `json:"conclude_timeout" yaml:"conclude_timeout"`
	StagnationRounds     int           `json:"stagnation_rounds" yaml:"stagnation_rounds"`
	MaxReasonerToolCalls int           `json:"max_reasoner_tool_calls" yaml:"max_reasoner_tool_calls"`
	MaxReasonerWallTime  time.Duration `json:"max_reasoner_wall_time" yaml:"max_reasoner_wall_time"`
	MaxReasonerFailures  int           `json:"max_reasoner_failures" yaml:"max_reasoner_failures"`
	// PlannerHeartbeat bounds how long the planner may stay idle while the
	// situation signature is unchanged, so a board that stopped moving is still
	// re-judged against the evidence it holds. Zero disables the fallback.
	PlannerHeartbeat time.Duration `json:"planner_heartbeat,omitempty" yaml:"planner_heartbeat,omitempty"`
	// SettleGrace bounds how long a Run that already proved its goal waits for
	// in-flight attempts to land their own result before cancelling them. It is
	// the difference between keeping late evidence and hanging on a turn that
	// never settles.
	SettleGrace time.Duration `json:"settle_grace,omitempty" yaml:"settle_grace,omitempty"`
	// MaxAuthorityObserveFailures bounds tolerated transient backend Observe
	// errors. The final authority observation is always strict.
	MaxAuthorityObserveFailures int `json:"max_authority_observe_failures" yaml:"max_authority_observe_failures"`
	// EnginePollInterval is the blackboard loop tick. Zero falls back to the
	// default.
	EnginePollInterval time.Duration `json:"engine_poll_interval,omitempty" yaml:"engine_poll_interval,omitempty"`
	// DrainTimeout bounds how long cancellation waits for in-flight attempt
	// results before giving up. Zero falls back to the default.
	DrainTimeout time.Duration `json:"drain_timeout,omitempty" yaml:"drain_timeout,omitempty"`
	// AbortTimeout bounds the hard abort of an agent session after a failed
	// turn. Zero falls back to the default.
	AbortTimeout time.Duration `json:"abort_timeout,omitempty" yaml:"abort_timeout,omitempty"`
}

// ContextPolicy owns deterministic model-context bounds.
type ContextPolicy struct {
	MaxBoardItems     int   `json:"max_board_items" yaml:"max_board_items"`
	MaxBoardBytes     int64 `json:"max_board_bytes" yaml:"max_board_bytes"`
	MaxClaimBytes     int   `json:"max_claim_bytes" yaml:"max_claim_bytes"`
	MaxIntentBytes    int   `json:"max_intent_bytes" yaml:"max_intent_bytes"`
	MaxAssistantBytes int   `json:"max_assistant_bytes" yaml:"max_assistant_bytes"`
}

// EvidencePolicy owns report and artifact bounds.
type EvidencePolicy struct {
	MaxReportBytes             int64 `json:"max_report_bytes" yaml:"max_report_bytes"`
	MaxEvidenceFilesPerAttempt int   `json:"max_evidence_files_per_attempt" yaml:"max_evidence_files_per_attempt"`
	MaxArtifactBytes           int64 `json:"max_artifact_bytes" yaml:"max_artifact_bytes"`
	MaxAttemptArtifactBytes    int64 `json:"max_attempt_artifact_bytes" yaml:"max_attempt_artifact_bytes"`
}

// RunPolicy groups bounds by the component that mechanically enforces them.
type RunPolicy struct {
	Budget      Budget            `json:"budget" yaml:"budget"`
	Exploration ExplorationPolicy `json:"exploration" yaml:"exploration"`
	Context     ContextPolicy     `json:"context" yaml:"context"`
	Evidence    EvidencePolicy    `json:"evidence" yaml:"evidence"`
	// Scope and Verification are pointers on purpose. Every other field of
	// RunPolicy is a value without omitempty, so a new value field would change
	// the canonical encoding of the *stored* manifest and break the digest of
	// every Run created before it existed. A nil pointer encodes as absent, so
	// old manifests keep their exact digest.
	Scope        *ScopePolicy        `json:"scope,omitempty" yaml:"scope,omitempty"`
	Verification *VerificationPolicy `json:"verification,omitempty" yaml:"verification,omitempty"`
}

// ScopePolicy controls whether a Run must declare an authorization envelope.
// The gate itself is active whenever the manifest carries a ScopeManifest; this
// policy only decides whether a missing envelope is an error.
type ScopePolicy struct {
	Required bool `json:"required" yaml:"required"`
}

// VerificationPolicy sets the evidence level a successful verdict must reach.
// Zero keeps the historical behaviour: any verifier or graph verdict passes.
type VerificationPolicy struct {
	MinLevelForSuccess VerificationLevel `json:"min_level_for_success" yaml:"min_level_for_success"`
}

// ScopeRequired reports whether the Run must declare a scope manifest.
func (p RunPolicy) ScopeRequired() bool { return p.Scope != nil && p.Scope.Required }

// MinLevelForSuccess reports the configured success threshold.
func (p RunPolicy) MinLevelForSuccess() VerificationLevel {
	if p.Verification == nil {
		return VerifyLevelNone
	}
	return p.Verification.MinLevelForSuccess
}

// AttemptBudget bounds one Intent attempt.
type AttemptBudget struct {
	MaxToolCalls int           `json:"max_tool_calls"`
	MaxWallTime  time.Duration `json:"max_wall_time"`
}

// DefaultRunPolicy returns the v4 policy defaults.
func DefaultRunPolicy() RunPolicy {
	return RunPolicy{
		Exploration: ExplorationPolicy{
			MaxTotalIntents: 20, MaxAttemptsPerIntent: 3,
			MaxToolCallsPerAttempt: 20, MaxWallTimePerAttempt: 10 * time.Minute,
			MaxConcurrentAttempts: 1,
			ConcludeTimeout:       90 * time.Second, StagnationRounds: 3,
			MaxReasonerToolCalls: 4, MaxReasonerWallTime: 2 * time.Minute,
			MaxReasonerFailures: 3, MaxAuthorityObserveFailures: 3,
			PlannerHeartbeat: 90 * time.Second, SettleGrace: 20 * time.Second,
			EnginePollInterval: 20 * time.Millisecond, DrainTimeout: 3 * time.Second, AbortTimeout: 5 * time.Second,
		},
		Context: ContextPolicy{
			MaxBoardItems: 64, MaxBoardBytes: 64 << 10, MaxClaimBytes: 2 << 10,
			MaxIntentBytes: 2 << 10, MaxAssistantBytes: 1 << 20,
		},
		Evidence: EvidencePolicy{
			MaxReportBytes: 1 << 20, MaxEvidenceFilesPerAttempt: 16,
			MaxArtifactBytes: 10 << 20, MaxAttemptArtifactBytes: 50 << 20,
		},
	}
}

// NormalizeRunPolicy fills only zero values. Negative values remain visible to
// validation so they cannot silently become unlimited access.
func NormalizeRunPolicy(policy RunPolicy) RunPolicy {
	defaults := DefaultRunPolicy()
	e, d := &policy.Exploration, defaults.Exploration
	if e.MaxTotalIntents == 0 {
		e.MaxTotalIntents = d.MaxTotalIntents
	}
	if e.MaxAttemptsPerIntent == 0 {
		e.MaxAttemptsPerIntent = d.MaxAttemptsPerIntent
	}
	if e.MaxToolCallsPerAttempt == 0 {
		e.MaxToolCallsPerAttempt = d.MaxToolCallsPerAttempt
	}
	if e.MaxWallTimePerAttempt == 0 {
		e.MaxWallTimePerAttempt = d.MaxWallTimePerAttempt
	}
	if e.MaxConcurrentAttempts == 0 {
		e.MaxConcurrentAttempts = d.MaxConcurrentAttempts
	}
	if e.ConcludeTimeout == 0 {
		e.ConcludeTimeout = d.ConcludeTimeout
	}
	if e.StagnationRounds == 0 {
		e.StagnationRounds = d.StagnationRounds
	}
	if e.MaxReasonerToolCalls == 0 {
		e.MaxReasonerToolCalls = d.MaxReasonerToolCalls
	}
	if e.MaxReasonerWallTime == 0 {
		e.MaxReasonerWallTime = d.MaxReasonerWallTime
	}
	if e.MaxReasonerFailures == 0 {
		e.MaxReasonerFailures = d.MaxReasonerFailures
	}
	if e.MaxAuthorityObserveFailures == 0 {
		e.MaxAuthorityObserveFailures = d.MaxAuthorityObserveFailures
	}
	if e.PlannerHeartbeat == 0 {
		e.PlannerHeartbeat = d.PlannerHeartbeat
	}
	if e.SettleGrace == 0 {
		e.SettleGrace = d.SettleGrace
	}
	if e.EnginePollInterval == 0 {
		e.EnginePollInterval = d.EnginePollInterval
	}
	if e.DrainTimeout == 0 {
		e.DrainTimeout = d.DrainTimeout
	}
	if e.AbortTimeout == 0 {
		e.AbortTimeout = d.AbortTimeout
	}
	c, dc := &policy.Context, defaults.Context
	if c.MaxBoardItems == 0 {
		c.MaxBoardItems = dc.MaxBoardItems
	}
	if c.MaxBoardBytes == 0 {
		c.MaxBoardBytes = dc.MaxBoardBytes
	}
	if c.MaxClaimBytes == 0 {
		c.MaxClaimBytes = dc.MaxClaimBytes
	}
	if c.MaxIntentBytes == 0 {
		c.MaxIntentBytes = dc.MaxIntentBytes
	}
	if c.MaxAssistantBytes == 0 {
		c.MaxAssistantBytes = dc.MaxAssistantBytes
	}
	ev, de := &policy.Evidence, defaults.Evidence
	if ev.MaxReportBytes == 0 {
		ev.MaxReportBytes = de.MaxReportBytes
	}
	if ev.MaxEvidenceFilesPerAttempt == 0 {
		ev.MaxEvidenceFilesPerAttempt = de.MaxEvidenceFilesPerAttempt
	}
	if ev.MaxArtifactBytes == 0 {
		ev.MaxArtifactBytes = de.MaxArtifactBytes
	}
	if ev.MaxAttemptArtifactBytes == 0 {
		ev.MaxAttemptArtifactBytes = de.MaxAttemptArtifactBytes
	}
	return policy
}

// MaxConcurrentAttemptsCeiling bounds Executor slots per Run. Containers are
// heavyweight, so the ceiling is deliberately small.
const MaxConcurrentAttemptsCeiling = 8

// MaxProposalsCeiling bounds how many Intents one Reason report may queue when
// frontier mode is on. The scheduler still claims only free slots.
const MaxProposalsCeiling = 32

// ValidateRunPolicy rejects structurally impossible policy values and negative
// limits before a Run record is created.
func ValidateRunPolicy(policy RunPolicy) error {
	limits := []struct {
		name  string
		value int64
	}{
		{"max_total_intents", int64(policy.Exploration.MaxTotalIntents)},
		{"max_attempts_per_intent", int64(policy.Exploration.MaxAttemptsPerIntent)},
		{"max_tool_calls_per_attempt", int64(policy.Exploration.MaxToolCallsPerAttempt)},
		{"stagnation_rounds", int64(policy.Exploration.StagnationRounds)},
		{"max_reasoner_tool_calls", int64(policy.Exploration.MaxReasonerToolCalls)},
		{"max_reasoner_failures", int64(policy.Exploration.MaxReasonerFailures)},
		{"max_authority_observe_failures", int64(policy.Exploration.MaxAuthorityObserveFailures)},
		{"max_concurrent_attempts", int64(policy.Exploration.MaxConcurrentAttempts)},
		{"max_proposals", int64(policy.Exploration.MaxProposals)},
		{"max_board_items", int64(policy.Context.MaxBoardItems)},
		{"max_board_bytes", policy.Context.MaxBoardBytes},
		{"max_claim_bytes", int64(policy.Context.MaxClaimBytes)},
		{"max_intent_bytes", int64(policy.Context.MaxIntentBytes)},
		{"max_assistant_bytes", int64(policy.Context.MaxAssistantBytes)},
		{"max_report_bytes", policy.Evidence.MaxReportBytes},
		{"max_evidence_files_per_attempt", int64(policy.Evidence.MaxEvidenceFilesPerAttempt)},
		{"max_artifact_bytes", policy.Evidence.MaxArtifactBytes},
		{"max_attempt_artifact_bytes", policy.Evidence.MaxAttemptArtifactBytes},
		{"max_tokens", int64(policy.Budget.MaxTokens)},
		{"max_model_calls", int64(policy.Budget.MaxModelCalls)},
		{"max_tool_calls", int64(policy.Budget.MaxToolCalls)},
	}
	for _, limit := range limits {
		if limit.value < 0 {
			return fmt.Errorf("%s must not be negative", limit.name)
		}
	}
	if policy.Exploration.MaxConcurrentAttempts > MaxConcurrentAttemptsCeiling {
		return fmt.Errorf("max_concurrent_attempts %d exceeds the ceiling of %d", policy.Exploration.MaxConcurrentAttempts, MaxConcurrentAttemptsCeiling)
	}
	if policy.Exploration.MaxProposals > MaxProposalsCeiling {
		return fmt.Errorf("max_proposals %d exceeds the ceiling of %d", policy.Exploration.MaxProposals, MaxProposalsCeiling)
	}
	if policy.Exploration.MaxConcurrentAttempts == 0 {
		return fmt.Errorf("max_concurrent_attempts must be at least 1")
	}
	if policy.Exploration.MaxWallTimePerAttempt < 0 || policy.Exploration.MaxReasonerWallTime < 0 || policy.Exploration.ConcludeTimeout < 0 || policy.Budget.WallTime < 0 {
		return fmt.Errorf("durations must not be negative")
	}
	if policy.Exploration.EnginePollInterval < 0 || policy.Exploration.DrainTimeout < 0 || policy.Exploration.AbortTimeout < 0 {
		return fmt.Errorf("durations must not be negative")
	}
	if policy.Budget.MaxCostUSD < 0 {
		return fmt.Errorf("max_cost_usd must not be negative")
	}
	if policy.Verification != nil && !policy.Verification.MinLevelForSuccess.Valid() {
		return fmt.Errorf("verification min_level_for_success %d is invalid (want 0..4)", int(policy.Verification.MinLevelForSuccess))
	}
	return nil
}
