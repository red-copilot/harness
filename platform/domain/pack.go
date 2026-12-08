package domain

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	core "github.com/red-copilot/harness/core/v6"
)

const (
	// ActionBootstrap is the reserved action used for the first Intent on an
	// empty exploration graph.
	ActionBootstrap = "bootstrap"
	// ActionReason is the reserved action used when new information requires
	// another reasoning turn.
	ActionReason = "reason"
)

// Action describes one pack-owned Intent action and the worker capabilities it
// requires. Capabilities are intentionally open strings agreed by the pack and
// registered worker implementations.
type Action struct {
	Name                 string   `json:"name"`
	RequiredCapabilities []string `json:"required_capabilities,omitempty"`
}

// Validate checks an action declaration.
func (a Action) Validate() error {
	if strings.TrimSpace(a.Name) == "" {
		return errors.New("action name is required")
	}
	seen := make(map[string]struct{}, len(a.RequiredCapabilities))
	for _, capability := range a.RequiredCapabilities {
		if strings.TrimSpace(capability) == "" {
			return fmt.Errorf("action %q has an empty required capability", a.Name)
		}
		if _, ok := seen[capability]; ok {
			return fmt.Errorf("action %q repeats capability %q", a.Name, capability)
		}
		seen[capability] = struct{}{}
	}
	return nil
}

// GoalRule is the pure graph predicate exposed to consumers. It only decides
// whether a cited Fact set is structurally acceptable; semantic verification is
// outside the pack contract.
type GoalRule interface {
	Accept(core.Projection, []core.Fact) error
}

// GoalRuleFunc adapts a function to GoalRule.
type GoalRuleFunc func(core.Projection, []core.Fact) error

// Accept implements GoalRule.
func (f GoalRuleFunc) Accept(projection core.Projection, facts []core.Fact) error {
	return f(projection, facts)
}

// EvidencePolicy validates evidence references for a proposed Fact. Packs may
// require evidence for selected Fact kinds or actions, but cannot override the
// server's sealed persistence boundary.
type EvidencePolicy interface {
	Validate(core.FactKind, []string) error
}

// EvidencePolicyFunc adapts a function to EvidencePolicy.
type EvidencePolicyFunc func(core.FactKind, []string) error

// Validate implements EvidencePolicy.
func (f EvidencePolicyFunc) Validate(kind core.FactKind, refs []string) error {
	return f(kind, refs)
}

// TargetPolicy validates the authorized target declaration fixed at Project
// creation. It is not a network ACL.
type TargetPolicy interface {
	Validate(core.Target) error
}

// TargetPolicyFunc adapts a function to TargetPolicy.
type TargetPolicyFunc func(core.Target) error

// Validate implements TargetPolicy.
func (f TargetPolicyFunc) Validate(target core.Target) error { return f(target) }

// RedactionPolicy applies pack-specific redaction before worker proposals are
// sent to the server. The server always applies its own registered-secret
// redactor when sealing writes.
type RedactionPolicy interface {
	Redact(string) string
}

// RedactionPolicyFunc adapts a function to RedactionPolicy.
type RedactionPolicyFunc func(string) string

// Redact implements RedactionPolicy.
func (f RedactionPolicyFunc) Redact(value string) string { return f(value) }

// PromptContext is the deterministic graph snapshot supplied to a pack prompt
// renderer. Collections are sorted by their canonical identifiers.
type PromptContext struct {
	Project core.Project
	Intent  core.Intent
	Facts   []core.Fact
	Intents []core.Intent
	Hints   []core.Hint
}

// DomainPack is the complete static domain contract. Implementations are
// registered at process startup; the server never loads plugins dynamically.
type DomainPack interface {
	ID() string
	Version() string
	Actions() []Action
	RenderPrompt(action string, context PromptContext) (string, error)
	GoalRule() GoalRule
	EvidencePolicy() EvidencePolicy
	TargetPolicy() TargetPolicy
	RedactionPolicy() RedactionPolicy
}

// FindAction returns the declared action by name.
func FindAction(pack DomainPack, name string) (Action, bool) {
	if pack == nil {
		return Action{}, false
	}
	for _, action := range pack.Actions() {
		if action.Name == name {
			return action, true
		}
	}
	return Action{}, false
}

// AnchorableFact reports whether a Fact kind may anchor a new direction. A plan
// decision, a refuted premise and a worker's goal candidate are all visible for
// context but must never be cited as a premise.
func AnchorableFact(kind core.FactKind) bool {
	switch kind {
	case core.FactPlan, core.FactNegative, core.FactGoalCandidate:
		return false
	default:
		return true
	}
}

// ActionNames returns the pack's declared actions in stable order. It is used
// by prompts that must list only actions the pack actually accepts.
func ActionNames(pack DomainPack) []string {
	if nilPack(pack) {
		return nil
	}
	names := make([]string, 0, len(pack.Actions()))
	for _, action := range pack.Actions() {
		names = append(names, action.Name)
	}
	sort.Strings(names)
	return names
}

// ValidatePack checks the static identity and action declaration of a pack.
func ValidatePack(pack DomainPack) error {
	if nilPack(pack) {
		return errors.New("domain pack is nil")
	}
	if strings.TrimSpace(pack.ID()) == "" {
		return errors.New("domain pack id is required")
	}
	if strings.TrimSpace(pack.Version()) == "" {
		return errors.New("domain pack version is required")
	}
	seen := make(map[string]struct{})
	for i, action := range pack.Actions() {
		if err := action.Validate(); err != nil {
			return fmt.Errorf("actions[%d]: %w", i, err)
		}
		if _, ok := seen[action.Name]; ok {
			return fmt.Errorf("action %q is duplicated", action.Name)
		}
		seen[action.Name] = struct{}{}
	}
	return nil
}
