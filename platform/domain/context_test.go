package domain

import (
	"fmt"
	"testing"
	"time"

	core "github.com/red-copilot/harness/core/v6"
)

func testFact(id string, age time.Duration) core.Fact {
	return core.Fact{ID: id, Kind: core.FactFinding, CreatedAt: time.Unix(0, 0).Add(-age)}
}

func testContext(facts []core.Fact, intents []core.Intent, hints []core.Hint) PromptContext {
	return PromptContext{
		Project: core.Project{ID: "p-1", OriginFactID: "f-origin", GoalFactID: "f-goal"},
		Intent: core.Intent{
			ID: "i-current", ProjectID: "p-1",
			From: []core.Reference{{Kind: core.ReferenceFact, ID: "f-origin"}},
		},
		Facts: facts, Intents: intents, Hints: hints,
	}
}

// TestBoundedContextKeepsMandatoryFactsAndCapsSize pins the structural budget:
// prompt size does not grow with the journal.
func TestBoundedContextKeepsMandatoryFactsAndCapsSize(t *testing.T) {
	facts := []core.Fact{testFact("f-origin", 100*time.Hour), testFact("f-goal", 100*time.Hour)}
	for i := 0; i < 300; i++ {
		facts = append(facts, testFact(fmt.Sprintf("f-%03d", i), time.Duration(i)*time.Minute))
	}
	ctx := testContext(facts, nil, nil)
	bounded := BoundedContext(ctx, DefaultContextLimits)

	if len(bounded.Facts) != DefaultContextLimits.Facts {
		t.Fatalf("fact count = %d, want %d", len(bounded.Facts), DefaultContextLimits.Facts)
	}
	kept := make(map[string]bool, len(bounded.Facts))
	for _, fact := range bounded.Facts {
		kept[fact.ID] = true
	}
	for _, want := range []string{"f-origin", "f-goal"} {
		if !kept[want] {
			t.Fatalf("mandatory fact %s dropped", want)
		}
	}
	// Newest-first fill: f-000 is the newest remaining fact and must survive,
	// f-299 is the oldest and must not.
	if !kept["f-000"] {
		t.Fatal("newest remaining fact dropped")
	}
	if kept["f-299"] {
		t.Fatal("oldest fact kept while newer ones were dropped")
	}
	// Determinism: the same input yields the identical sequence.
	again := BoundedContext(ctx, DefaultContextLimits)
	for i := range bounded.Facts {
		if bounded.Facts[i].ID != again.Facts[i].ID {
			t.Fatalf("non-deterministic selection at %d: %s vs %s", i, bounded.Facts[i].ID, again.Facts[i].ID)
		}
	}
}

func TestBoundedContextPrefersPendingIntentsAndActiveHints(t *testing.T) {
	intents := []core.Intent{
		{ID: "i-a", State: core.IntentConcluded},
		{ID: "i-b", State: core.IntentOpen},
		{ID: "i-c", State: core.IntentClaimed},
		{ID: "i-d", State: core.IntentReleased},
	}
	hints := []core.Hint{
		{ID: "h-a", State: core.HintActive},
		{ID: "h-b", State: core.HintWithdrawn},
		{ID: "h-c", State: core.HintActive},
	}
	bounded := BoundedContext(testContext(nil, intents, hints), ContextLimits{Facts: 4, Intents: 2, Hints: 1})

	if len(bounded.Intents) != 2 || bounded.Intents[0].ID != "i-b" || bounded.Intents[1].ID != "i-c" {
		t.Fatalf("intent slice = %+v, want pending i-b/i-c", bounded.Intents)
	}
	if len(bounded.Hints) != 1 || bounded.Hints[0].ID != "h-a" {
		t.Fatalf("hint slice = %+v, want one active hint", bounded.Hints)
	}
}

// TestReachableContextFollowsProducedFacts pins the pack-side slice: relevance is
// the causal neighbourhood, not the whole graph.
func TestReachableContextFollowsProducedFacts(t *testing.T) {
	facts := []core.Fact{
		testFact("f-origin", 10*time.Hour),
		testFact("f-goal", 10*time.Hour),
		testFact("f-hop1", 9*time.Hour),
		testFact("f-hop2", 8*time.Hour),
		testFact("f-hop3", 7*time.Hour),
		testFact("f-unrelated", 6*time.Hour),
	}
	intents := []core.Intent{
		{
			ID: "i-1", State: core.IntentConcluded,
			From:              []core.Reference{{Kind: core.ReferenceFact, ID: "f-origin"}},
			ConclusionFactIDs: []string{"f-hop1"},
		},
		{
			ID: "i-2", State: core.IntentConcluded,
			From:              []core.Reference{{Kind: core.ReferenceFact, ID: "f-hop1"}},
			ConclusionFactIDs: []string{"f-hop2"},
		},
		{
			ID: "i-3", State: core.IntentOpen,
			From: []core.Reference{{Kind: core.ReferenceFact, ID: "f-hop2"}},
		},
		{
			ID: "i-unrelated", State: core.IntentOpen,
			From: []core.Reference{{Kind: core.ReferenceFact, ID: "f-unrelated"}},
		},
		{
			ID: "i-current", State: core.IntentClaimed,
			From: []core.Reference{{Kind: core.ReferenceFact, ID: "f-origin"}},
		},
	}
	ctx := testContext(facts, intents, nil)

	oneHop := ReachableContext(ctx, 1)
	kept := make(map[string]bool, len(oneHop.Facts))
	for _, fact := range oneHop.Facts {
		kept[fact.ID] = true
	}
	if !kept["f-hop1"] || kept["f-hop2"] {
		t.Fatalf("depth 1 kept = %v, want f-hop1 but not f-hop2", kept)
	}

	twoHop := ReachableContext(ctx, 2)
	kept = make(map[string]bool, len(twoHop.Facts))
	for _, fact := range twoHop.Facts {
		kept[fact.ID] = true
	}
	if !kept["f-hop2"] {
		t.Fatal("depth 2 dropped the second hop")
	}
	if kept["f-unrelated"] {
		t.Fatal("unreachable fact leaked into the slice")
	}
	if !kept["f-origin"] || !kept["f-goal"] {
		t.Fatal("mandatory facts dropped from the slice")
	}

	// Intents are kept only when they touch the slice; the current Intent is
	// always kept so the prompt can name it.
	touching := make(map[string]bool, len(twoHop.Intents))
	for _, intent := range twoHop.Intents {
		touching[intent.ID] = true
	}
	if !touching["i-3"] || !touching["i-current"] {
		t.Fatalf("intent slice = %v, want i-3 and i-current", touching)
	}
	if touching["i-unrelated"] {
		t.Fatal("intent outside the slice was kept")
	}
	// The producing Intents are kept too: they are the evidence chain for the
	// surviving facts.
	if !touching["i-1"] || !touching["i-2"] {
		t.Fatalf("producing intents dropped: %v", touching)
	}
}

func TestBoundedContextHandlesEmptyProject(t *testing.T) {
	bounded := BoundedContext(PromptContext{}, DefaultContextLimits)
	if len(bounded.Facts) != 0 || len(bounded.Intents) != 0 || len(bounded.Hints) != 0 {
		t.Fatalf("empty context produced %+v", bounded)
	}
}
