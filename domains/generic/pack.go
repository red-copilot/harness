package generic

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
)

const (
	// ID is the stable generic search pack identifier.
	ID = "generic"
	// Version is the initial generic search pack version.
	Version = "1"

	// ActionExplore is the worker action that performs one bounded search step.
	ActionExplore = "explore"
	// ActionCorrection is the action assigned by projects.reopen to compensation
	// work.
	ActionCorrection = "correct"
)

// Pack is the static domain-neutral search implementation. Its redactor
// contains only explicitly registered secret values.
type Pack struct {
	redactor *core.Redactor
}

// New constructs a generic search pack with optional registered secrets.
func New(secrets ...string) *Pack {
	return &Pack{redactor: core.NewRedactor(secrets...)}
}

// ID implements domain.DomainPack.
func (*Pack) ID() string { return ID }

// Version implements domain.DomainPack.
func (*Pack) Version() string { return Version }

// Actions implements domain.DomainPack.
func (*Pack) Actions() []domain.Action {
	return []domain.Action{
		{Name: domain.ActionBootstrap, RequiredCapabilities: []string{"reason"}},
		{Name: domain.ActionReason, RequiredCapabilities: []string{"reason"}},
		{Name: ActionExplore, RequiredCapabilities: []string{"search"}},
		{Name: ActionCorrection, RequiredCapabilities: []string{"reason"}},
	}
}

// RenderPrompt renders a deterministic, domain-neutral search context. Input
// collections are re-sorted so output does not depend on map iteration or
// caller ordering.
func (p *Pack) RenderPrompt(action string, context domain.PromptContext) (string, error) {
	if _, ok := domain.FindAction(p, action); !ok {
		return "", fmt.Errorf("generic pack does not declare action %q", action)
	}
	facts := append([]core.Fact(nil), context.Facts...)
	sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	intents := append([]core.Intent(nil), context.Intents...)
	sort.Slice(intents, func(i, j int) bool { return intents[i].ID < intents[j].ID })
	hints := append([]core.Hint(nil), context.Hints...)
	sort.Slice(hints, func(i, j int) bool { return hints[i].ID < hints[j].ID })

	var out strings.Builder
	out.WriteString("Generic search task\n")
	out.WriteString("Use the authorized origin and goal to search the supplied context. Record a finding or negative claim that a consumer can cite.\n")
	fmt.Fprintf(&out, "Action: %s\n", action)
	fmt.Fprintf(&out, "Project: %s\n", context.Project.ID)
	fmt.Fprintf(&out, "Target: %s\n", context.Project.Target.ID)
	fmt.Fprintf(&out, "Current Intent: %s\n", context.Intent.ID)
	fmt.Fprintf(&out, "Origin (%s): %s\n", context.Project.OriginFactID, factDescription(context.Project.OriginFactID, context.Facts))
	fmt.Fprintf(&out, "Goal (%s): %s\n", context.Project.GoalFactID, factDescription(context.Project.GoalFactID, context.Facts))

	out.WriteString("Facts:\n")
	for _, fact := range facts {
		fmt.Fprintf(&out, "- %s [%s] %s", fact.ID, fact.Kind, fact.Description.String())
		if len(fact.EvidenceRefs) > 0 {
			fmt.Fprintf(&out, " evidence=%s", strings.Join(fact.EvidenceRefs, ","))
		}
		if !domain.AnchorableFact(fact.Kind) {
			out.WriteString(" [not a premise]")
		}
		out.WriteByte('\n')
	}
	out.WriteString("Intents:\n")
	for _, intent := range intents {
		fmt.Fprintf(&out, "- %s [%s/%s] action=%s priority=%d", intent.ID, intent.Kind, intent.State, intent.Action, intent.Priority)
		if len(intent.From) > 0 {
			refs := make([]string, len(intent.From))
			for i, ref := range intent.From {
				refs[i] = string(ref.Kind) + ":" + ref.ID
			}
			fmt.Fprintf(&out, " from=%s", strings.Join(refs, ","))
		}
		out.WriteByte('\n')
	}
	out.WriteString("Hints:\n")
	for _, hint := range hints {
		if hint.State != core.HintActive {
			continue
		}
		fmt.Fprintf(&out, "- %s by=%s %s\n", hint.ID, hint.Author, hint.Body.String())
	}
	if action == domain.ActionBootstrap || action == domain.ActionReason {
		fmt.Fprintf(&out, "Planning turn: return one plan fact explaining the chosen direction. You may also return up to 4 intent proposals, each citing existing Fact IDs in from, kind=explore, and one of these pack actions: %s. Proposals are advisory; the server validates them.\n", strings.Join(domain.ActionNames(p), ", "))
	}
	return out.String(), nil
}

// GoalRule implements domain.DomainPack.
func (*Pack) GoalRule() domain.GoalRule { return goalRule{} }

// EvidencePolicy implements domain.DomainPack.
func (*Pack) EvidencePolicy() domain.EvidencePolicy { return evidencePolicy{} }

// TargetPolicy implements domain.DomainPack.
func (*Pack) TargetPolicy() domain.TargetPolicy { return targetPolicy{} }

// RedactionPolicy implements domain.DomainPack.
func (p *Pack) RedactionPolicy() domain.RedactionPolicy {
	if p == nil || p.redactor == nil {
		return domain.RedactionPolicyFunc(func(value string) string { return value })
	}
	return domain.RedactionPolicyFunc(p.redactor.Redact)
}

// Validate checks static pack identity, actions, and policy presence.
func (p *Pack) Validate() error {
	if p == nil {
		return errors.New("generic pack is nil")
	}
	if err := domain.ValidatePack(p); err != nil {
		return err
	}
	if p.GoalRule() == nil || p.EvidencePolicy() == nil || p.TargetPolicy() == nil || p.RedactionPolicy() == nil {
		return errors.New("generic pack has a nil policy")
	}
	return nil
}

type goalRule struct{}

func (goalRule) Accept(projection core.Projection, facts []core.Fact) error {
	if !projection.HasProject {
		return errors.New("goal rule requires an initialized project")
	}
	if strings.TrimSpace(projection.Project.ID) == "" {
		return errors.New("goal rule requires a project id")
	}
	if len(facts) == 0 {
		return errors.New("generic completion requires at least one finding or negative fact")
	}
	seen := make(map[string]struct{}, len(facts))
	hasFindingOrNegative := false
	for _, cited := range facts {
		if strings.TrimSpace(cited.ID) == "" {
			return errors.New("cited fact id is required")
		}
		if _, ok := seen[cited.ID]; ok {
			return fmt.Errorf("cited fact %q is duplicated", cited.ID)
		}
		seen[cited.ID] = struct{}{}
		fact, ok := projection.Facts[cited.ID]
		if !ok {
			return fmt.Errorf("cited fact %q is not in the project graph", cited.ID)
		}
		if fact.ProjectID != projection.Project.ID {
			return fmt.Errorf("cited fact %q belongs to a foreign project", cited.ID)
		}
		switch fact.Kind {
		case core.FactFinding, core.FactNegative:
			hasFindingOrNegative = true
		}
	}
	if !hasFindingOrNegative {
		return errors.New("generic completion requires at least one finding or negative fact")
	}
	return nil
}

type evidencePolicy struct{}

func (evidencePolicy) Validate(_ core.FactKind, refs []string) error {
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		trimmed := strings.TrimSpace(ref)
		if trimmed == "" {
			return errors.New("evidence ref must not be empty")
		}
		if _, ok := seen[trimmed]; ok {
			return fmt.Errorf("evidence ref %q is duplicated", trimmed)
		}
		seen[trimmed] = struct{}{}
	}
	return nil
}

type targetPolicy struct{}

func (targetPolicy) Validate(target core.Target) error {
	if err := target.Validate(); err != nil {
		return fmt.Errorf("generic target: %w", err)
	}
	return nil
}

func factDescription(id string, facts []core.Fact) string {
	for _, fact := range facts {
		if fact.ID == id {
			return fact.Description.String()
		}
	}
	return ""
}

var _ domain.DomainPack = (*Pack)(nil)
