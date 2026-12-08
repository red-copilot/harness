package dispatch

import (
	"context"
	"fmt"
	"testing"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

func intPtr(value int) *int { return &value }

// TestIntentPreferredOrdersFrontier pins the deterministic scheduling tuple:
// kind tier, then premise evidence, then prior claims, then the operator hint,
// then creation order.
func TestIntentPreferredOrdersFrontier(t *testing.T) {
	facts := map[string]core.Fact{
		"f-evidence": {ID: "f-evidence", Kind: core.FactFinding, EvidenceRefs: []string{"evidence://1"}},
		"f-bare":     {ID: "f-bare", Kind: core.FactFinding},
	}
	created := map[string]uint64{
		"i-reason":     1,
		"i-explore":    2,
		"i-retry":      3,
		"i-evidence":   4,
		"i-priority-a": 5,
		"i-priority-b": 6,
	}
	fromBare := []core.Reference{{Kind: core.ReferenceFact, ID: "f-bare"}}
	fromEvidence := []core.Reference{{Kind: core.ReferenceFact, ID: "f-evidence"}}

	cases := []struct {
		name  string
		left  core.Intent
		right core.Intent
	}{
		{
			name:  "explore outranks reason regardless of priority",
			left:  core.Intent{ID: "i-explore", Kind: core.IntentExplore, From: fromBare, Priority: 0},
			right: core.Intent{ID: "i-reason", Kind: core.IntentReason, From: fromBare, Priority: 100},
		},
		{
			name:  "evidence-backed premise outranks bare premise",
			left:  core.Intent{ID: "i-evidence", Kind: core.IntentExplore, From: fromEvidence},
			right: core.Intent{ID: "i-explore", Kind: core.IntentExplore, From: fromBare},
		},
		{
			name:  "fewer prior claims outrank a retried direction",
			left:  core.Intent{ID: "i-explore", Kind: core.IntentExplore, From: fromBare, Fence: 1},
			right: core.Intent{ID: "i-retry", Kind: core.IntentExplore, From: fromBare, Fence: 3, Priority: 50},
		},
		{
			name:  "priority hint outranks creation order",
			left:  core.Intent{ID: "i-priority-b", Kind: core.IntentExplore, From: fromBare, Priority: 10},
			right: core.Intent{ID: "i-priority-a", Kind: core.IntentExplore, From: fromBare, Priority: 1},
		},
		{
			name:  "creation order breaks a full tie",
			left:  core.Intent{ID: "i-explore", Kind: core.IntentExplore, From: fromBare},
			right: core.Intent{ID: "i-evidence", Kind: core.IntentExplore, From: fromBare},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !intentPreferred(tc.left, tc.right, created, facts) {
				t.Fatalf("%s should sort before %s", tc.left.ID, tc.right.ID)
			}
			if intentPreferred(tc.right, tc.left, created, facts) {
				t.Fatalf("%s should not sort before %s", tc.right.ID, tc.left.ID)
			}
		})
	}
}

// TestDispatcherKindTierBeatsPriorityHint pins the integration behaviour: with a
// single slot, an explore Intent is claimed before a higher-priority reason.
func TestDispatcherKindTierBeatsPriorityHint(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	fixture.createIntentWithPriority(t, "reason", core.IntentReason, domain.ActionReason, intPtr(100))
	exploreID := fixture.createIntentWithPriority(t, "explore", core.IntentExplore, "scan", intPtr(0))

	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "worker-1", Capabilities: []string{"http", "reason"},
		Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	tasks := mock.Tasks()
	if len(tasks) != 1 || tasks[0].IntentID != exploreID {
		t.Fatalf("claimed tasks = %+v, want explore intent %s", tasks, exploreID)
	}
}

type recordingPack struct {
	syntheticPack
	factCount int
	intents   int
	hints     int
}

func (p *recordingPack) RenderPrompt(action string, context domain.PromptContext) (string, error) {
	p.factCount = len(context.Facts)
	p.intents = len(context.Intents)
	p.hints = len(context.Hints)
	return p.syntheticPack.RenderPrompt(action, context)
}

// TestDispatcherBoundsPromptContext pins Q3: the prompt is a slice, not the
// journal. Two hundred facts must not produce two hundred facts in the prompt.
func TestDispatcherBoundsPromptContext(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	for i := 0; i < 150; i++ {
		commandID := fmt.Sprintf("fact-%d", i)
		request := protocol.FactCreateRequest{
			CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
			FactProposal: protocol.FactProposal{
				Kind:         core.FactFinding,
				Description:  fmt.Sprintf("observation %d", i),
				EvidenceRefs: []string{fmt.Sprintf("evidence://%d", i)},
			},
		}
		if _, err := fixture.admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandFactCreate, fixture.project, commandID, request)); err != nil {
			t.Fatal(err)
		}
	}
	fixture.createIntent(t, "scan", core.IntentExplore, "scan")

	pack := &recordingPack{}
	registry := domain.NewRegistry()
	if err := registry.Register(pack); err != nil {
		t.Fatal(err)
	}
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, registry, []Worker{{
		ID: "worker-1", Capabilities: []string{"http"},
		Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mock.Tasks()) == 0 {
		t.Fatal("no task dispatched")
	}
	if pack.factCount > domain.DefaultContextLimits.Facts {
		t.Fatalf("prompt carried %d facts, cap is %d", pack.factCount, domain.DefaultContextLimits.Facts)
	}
	// Origin, goal and the dispatched Intent's own source must survive the cut.
	if pack.factCount < 3 {
		t.Fatalf("prompt carried %d facts, expected the mandatory minimum", pack.factCount)
	}
}
