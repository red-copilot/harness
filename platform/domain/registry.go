package domain

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	core "github.com/red-copilot/harness/core/v6"
)

// Registry is a process-local static domain pack registry. It is safe for
// concurrent reads while startup registration is in progress.
type Registry struct {
	mu    sync.RWMutex
	packs map[string]DomainPack
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{packs: make(map[string]DomainPack)}
}

// Default is the package-level registry used by compiled-in domains.
var Default = NewRegistry()

// Register adds a pack to the package-level static registry.
func Register(pack DomainPack) error { return Default.Register(pack) }

// Lookup returns a pack from the package-level registry.
func Lookup(id, version string) (DomainPack, bool) { return Default.Lookup(id, version) }

// Resolve returns the pack fixed by a Project PackRef.
func Resolve(ref core.PackRef) (DomainPack, error) { return Default.Resolve(ref) }

// Register validates and adds one pack. Duplicate id/version pairs are rejected
// so a Project's immutable pack identity always resolves deterministically.
func (r *Registry) Register(pack DomainPack) error {
	if r == nil {
		return errors.New("domain registry is nil")
	}
	if err := ValidatePack(pack); err != nil {
		return err
	}
	key := registryKey(pack.ID(), pack.Version())
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.packs[key]; exists {
		return fmt.Errorf("domain pack %s@%s is already registered", pack.ID(), pack.Version())
	}
	r.packs[key] = pack
	return nil
}

// Lookup resolves an exact pack id and version.
func (r *Registry) Lookup(id, version string) (DomainPack, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	pack, ok := r.packs[registryKey(id, version)]
	return pack, ok
}

// Resolve validates a Project PackRef and returns its exact registered pack.
func (r *Registry) Resolve(ref core.PackRef) (DomainPack, error) {
	if err := ref.Validate(); err != nil {
		return nil, fmt.Errorf("project pack reference: %w", err)
	}
	pack, ok := r.Lookup(ref.ID, ref.Version)
	if !ok {
		return nil, fmt.Errorf("domain pack %s@%s is not registered", ref.ID, ref.Version)
	}
	return pack, nil
}

// Packs returns registered packs ordered by id and version.
func (r *Registry) Packs() []DomainPack {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.packs))
	for key := range r.packs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	packs := make([]DomainPack, 0, len(keys))
	for _, key := range keys {
		packs = append(packs, r.packs[key])
	}
	return packs
}

func registryKey(id, version string) string {
	return strings.TrimSpace(id) + "\x00" + strings.TrimSpace(version)
}

// CheckIntent validates a direction against the Project's fixed pack: the action
// must be declared, and a pinned knowledge reference must match the artifact.
// Implementations satisfy platform/store's IntentPolicy so the single writer can
// enforce this inside the claim transaction instead of trusting the dispatcher.
func (r *Registry) CheckIntent(ref core.PackRef, intent core.Intent) error {
	pack, err := r.Resolve(ref)
	if err != nil {
		return err
	}
	if _, ok := FindAction(pack, intent.Action); !ok {
		return fmt.Errorf("pack %s@%s does not declare action %q", ref.ID, ref.Version, intent.Action)
	}
	var payload []byte
	if intent.Payload != nil {
		payload = intent.Payload.Bytes()
	}
	return CheckKnowledgePin(KnowledgeOf(pack), payload)
}

// CheckConclusion applies the pack evidence policy to the Facts a worker wants to
// conclude with. The single writer calls it before appending, so the dispatcher's
// copy of the same check is a fast path rather than the enforcement point.
func (r *Registry) CheckConclusion(ref core.PackRef, facts []core.Fact) error {
	pack, err := r.Resolve(ref)
	if err != nil {
		return err
	}
	policy := pack.EvidencePolicy()
	if policy == nil {
		return nil
	}
	for i, fact := range facts {
		if err := policy.Validate(fact.Kind, fact.EvidenceRefs); err != nil {
			return fmt.Errorf("conclusion_facts[%d]: %w", i, err)
		}
	}
	return nil
}
