package domain

import (
	"reflect"
	"sort"

	core "github.com/red-copilot/harness/core/v6"
)

// ContextLimits is the structural prompt budget. A pack may narrow the slice,
// but it can never widen it beyond these caps: prompt size must not grow with
// the journal.
type ContextLimits struct {
	Facts   int
	Intents int
	Hints   int
	// Bytes caps the rendered prompt. Counting entries alone is not enough: one
	// oversized action or description can dominate the request.
	Bytes int
}

// DefaultContextLimits bounds one rendered prompt. The numbers are deliberately
// small: the graph is the state store, so the prompt only needs the local
// neighbourhood plus the frontier, not the whole history.
var DefaultContextLimits = ContextLimits{Facts: 64, Intents: 48, Hints: 16, Bytes: 256 << 10}

// ContextSlicer is an optional pack capability. It selects the part of the graph
// snapshot that is relevant to the Intent being dispatched (domain knowledge),
// while the dispatcher still applies the structural budget afterwards.
type ContextSlicer interface {
	SliceContext(PromptContext) PromptContext
}

// SliceContext applies the pack slicer when the pack implements one, then the
// structural budget. Order matters: a slicer can only reduce work, never raise
// the cap.
func SliceContext(pack DomainPack, ctx PromptContext) PromptContext {
	if pack != nil {
		if slicer, ok := pack.(ContextSlicer); ok && !nilPack(slicer) {
			ctx = slicer.SliceContext(ctx)
		}
	}
	return BoundedContext(ctx, DefaultContextLimits)
}

// BoundedContext truncates a prompt context deterministically. Mandatory
// entries (origin, goal, the dispatched Intent's own sources) are kept first;
// the remainder is filled newest-first so recent observations survive.
func BoundedContext(ctx PromptContext, limits ContextLimits) PromptContext {
	if limits.Facts <= 0 {
		limits.Facts = DefaultContextLimits.Facts
	}
	if limits.Intents <= 0 {
		limits.Intents = DefaultContextLimits.Intents
	}
	if limits.Hints <= 0 {
		limits.Hints = DefaultContextLimits.Hints
	}
	return PromptContext{
		Project: ctx.Project,
		Intent:  ctx.Intent,
		Facts:   boundedFacts(ctx, limits.Facts),
		Intents: boundedIntents(ctx, limits.Intents),
		Hints:   boundedHints(ctx, limits.Hints),
	}
}

func boundedFacts(ctx PromptContext, limit int) []core.Fact {
	byID := make(map[string]core.Fact, len(ctx.Facts))
	for _, fact := range ctx.Facts {
		byID[fact.ID] = fact
	}
	selected := make(map[string]struct{}, limit)
	ordered := make([]core.Fact, 0, limit)

	add := func(id string) {
		if len(ordered) >= limit {
			return
		}
		if _, ok := selected[id]; ok {
			return
		}
		fact, ok := byID[id]
		if !ok {
			return
		}
		selected[id] = struct{}{}
		ordered = append(ordered, fact)
	}
	add(ctx.Project.OriginFactID)
	add(ctx.Project.GoalFactID)
	for _, ref := range ctx.Intent.From {
		if ref.Kind == core.ReferenceFact {
			add(ref.ID)
		}
	}

	rest := make([]core.Fact, 0, len(ctx.Facts))
	for _, fact := range ctx.Facts {
		if _, ok := selected[fact.ID]; ok {
			continue
		}
		rest = append(rest, fact)
	}
	sort.Slice(rest, func(i, j int) bool {
		if !rest[i].CreatedAt.Equal(rest[j].CreatedAt) {
			return rest[i].CreatedAt.After(rest[j].CreatedAt)
		}
		return rest[i].ID < rest[j].ID
	})
	for _, fact := range rest {
		if len(ordered) >= limit {
			break
		}
		selected[fact.ID] = struct{}{}
		ordered = append(ordered, fact)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	return ordered
}

func boundedIntents(ctx PromptContext, limit int) []core.Intent {
	pending := make([]core.Intent, 0, len(ctx.Intents))
	other := make([]core.Intent, 0, len(ctx.Intents))
	for _, intent := range ctx.Intents {
		if intent.State == core.IntentOpen || intent.State == core.IntentClaimed {
			pending = append(pending, intent)
			continue
		}
		other = append(other, intent)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	sort.Slice(other, func(i, j int) bool { return other[i].ID < other[j].ID })
	ordered := append(pending, other...)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	return ordered
}

func boundedHints(ctx PromptContext, limit int) []core.Hint {
	active := make([]core.Hint, 0, len(ctx.Hints))
	for _, hint := range ctx.Hints {
		if hint.State == core.HintActive {
			active = append(active, hint)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	if len(active) > limit {
		active = active[:limit]
	}
	return active
}

// ReachableContext keeps the facts reachable from the Intent's sources within
// depth hops, where one hop is "fact used as an Intent source → the facts that
// Intent produced". Origin and goal are always retained. Intents that touch a
// retained fact are kept so the prompt can show how the neighbourhood was built.
//
// This is the pack-side slice: domain relevance, not a budget.
func ReachableContext(ctx PromptContext, depth int) PromptContext {
	if depth < 0 {
		depth = 0
	}
	known := make(map[string]core.Fact, len(ctx.Facts))
	for _, fact := range ctx.Facts {
		known[fact.ID] = fact
	}
	edges := make(map[string][]string, len(ctx.Intents)*2)
	for _, intent := range ctx.Intents {
		for _, ref := range intent.From {
			if ref.Kind != core.ReferenceFact {
				continue
			}
			for _, produced := range intent.ConclusionFactIDs {
				if _, ok := known[produced]; !ok {
					continue
				}
				edges[ref.ID] = append(edges[ref.ID], produced)
				edges[produced] = append(edges[produced], ref.ID)
			}
		}
	}

	keep := make(map[string]struct{}, len(known))
	frontier := make([]string, 0, len(ctx.Intent.From)+2)
	push := func(id string) {
		if _, ok := known[id]; !ok {
			return
		}
		if _, ok := keep[id]; ok {
			return
		}
		keep[id] = struct{}{}
		frontier = append(frontier, id)
	}
	push(ctx.Project.OriginFactID)
	push(ctx.Project.GoalFactID)
	for _, ref := range ctx.Intent.From {
		if ref.Kind == core.ReferenceFact {
			push(ref.ID)
		}
	}
	for step := 0; step < depth; step++ {
		next := make([]string, 0, len(frontier))
		for _, id := range frontier {
			for _, neighbour := range edges[id] {
				if _, ok := keep[neighbour]; ok {
					continue
				}
				keep[neighbour] = struct{}{}
				next = append(next, neighbour)
			}
		}
		frontier = next
		if len(frontier) == 0 {
			break
		}
	}

	facts := make([]core.Fact, 0, len(keep))
	for _, fact := range ctx.Facts {
		if _, ok := keep[fact.ID]; ok {
			facts = append(facts, fact)
		}
	}
	intents := make([]core.Intent, 0, len(ctx.Intents))
	for _, intent := range ctx.Intents {
		if intentTouches(intent, keep) || intent.ID == ctx.Intent.ID {
			intents = append(intents, intent)
		}
	}
	return PromptContext{Project: ctx.Project, Intent: ctx.Intent, Facts: facts, Intents: intents, Hints: ctx.Hints}
}

func intentTouches(intent core.Intent, keep map[string]struct{}) bool {
	for _, ref := range intent.From {
		if ref.Kind == core.ReferenceFact {
			if _, ok := keep[ref.ID]; ok {
				return true
			}
		}
	}
	for _, id := range intent.ConclusionFactIDs {
		if _, ok := keep[id]; ok {
			return true
		}
	}
	return false
}

func nilPack(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return reflected.IsNil()
	default:
		return false
	}
}
