package v6

import (
	"testing"
	"time"
)

type testChain struct {
	t        *testing.T
	redactor *Redactor
	at       time.Time
	project  Project
	facts    map[string]Fact
	events   []Event
}

func newTestChain(t *testing.T) *testChain {
	t.Helper()
	at := time.Unix(1_800_000_000, 0).UTC()
	redactor := NewRedactor("secret-value")
	pack, err := NewPackRef("pentest", "1")
	if err != nil {
		t.Fatal(err)
	}
	origin := Fact{
		ID: "f-origin", ProjectID: "p-1", Kind: FactOrigin,
		Description: SealText(redactor, "authorized origin"), AssertedBy: "consumer", CreatedAt: at,
	}
	goal := Fact{
		ID: "f-goal", ProjectID: "p-1", Kind: FactGoal,
		Description: SealText(redactor, "goal condition"), AssertedBy: "consumer", CreatedAt: at,
	}
	project := Project{
		ID: "p-1", OriginFactID: origin.ID, GoalFactID: goal.ID, Pack: pack,
		Target: Target{ID: "target-1", Description: SealText(redactor, "authorized target")},
		Status: ProjectActive, Revision: 1, CreatedAt: at, UpdatedAt: at,
	}
	event := mustEvent(t, "p-1", 1, EventProjectCreated, at, "c-create", "consumer", ProjectCreatedPayload{
		Project: project, OriginFact: origin, GoalFact: goal,
	}, pack.Digest)
	return &testChain{
		t: t, redactor: redactor, at: at, project: project,
		facts:  map[string]Fact{origin.ID: origin, goal.ID: goal},
		events: []Event{event},
	}
}

func (c *testChain) nextAt() time.Time {
	c.at = c.at.Add(time.Second)
	return c.at
}

func (c *testChain) append(typ EventType, commandID, actor string, payload any) Event {
	c.t.Helper()
	at := c.nextAt()
	if statusPayload, ok := payload.(ProjectStatusPayload); ok {
		statusPayload.At = at
		payload = statusPayload
	}
	if completed, ok := payload.(ProjectCompletedPayload); ok {
		completed.At = at
		payload = completed
	}
	if reopened, ok := payload.(ProjectReopenedPayload); ok {
		reopened.At = at
		payload = reopened
	}
	if released, ok := payload.(IntentReleasedPayload); ok {
		released.At = at
		payload = released
	}
	if concluded, ok := payload.(IntentConcludedPayload); ok {
		concluded.At = at
		payload = concluded
	}
	if superseded, ok := payload.(IntentSupersededPayload); ok {
		superseded.At = at
		payload = superseded
	}
	if withdrawn, ok := payload.(HintWithdrawnPayload); ok {
		withdrawn.At = at
		payload = withdrawn
	}
	prev := c.events[len(c.events)-1].Hash
	event := mustEvent(c.t, "p-1", uint64(len(c.events)+1), typ, at, commandID, actor, payload, prev)
	c.events = append(c.events, event)
	return event
}

func (c *testChain) addFinding(id, description string) Fact {
	c.t.Helper()
	at := c.nextAt()
	fact := Fact{
		ID: id, ProjectID: "p-1", Kind: FactFinding,
		Description: SealText(c.redactor, description), AssertedBy: "worker-1", CreatedAt: at,
	}
	c.append(EventFactCreated, "c-"+id, "worker-1", FactCreatedPayload{Fact: fact})
	c.facts[id] = fact
	return fact
}

func (c *testChain) addIntent(id string, from []Reference, kind IntentKind, action string, to *Reference) Intent {
	c.t.Helper()
	return c.addIntentWithPriority(id, from, kind, action, to, 0)
}

func (c *testChain) addIntentWithPriority(id string, from []Reference, kind IntentKind, action string, to *Reference, priority int) Intent {
	c.t.Helper()
	intent := Intent{
		ID: id, ProjectID: "p-1", From: append([]Reference(nil), from...), To: to,
		Kind: kind, Action: action, Priority: priority, State: IntentOpen, Creator: "consumer",
	}
	c.append(EventIntentCreated, "c-"+id, "consumer", IntentCreatedPayload{Intent: intent})
	return intent
}

func (c *testChain) claimIntent(id, worker, token string, fence uint64) {
	c.t.Helper()
	at := c.nextAt()
	c.append(EventIntentClaimed, "c-claim-"+id, worker, IntentClaimedPayload{
		IntentID: id, WorkerID: worker, LeaseToken: token, Fence: fence,
		ClaimedAt: at, ExpiresAt: at.Add(time.Minute),
	})
}

func (c *testChain) concludeIntent(id, worker, token string, fence uint64, fact Fact) {
	c.t.Helper()
	at := c.nextAt()
	c.append(EventIntentConcluded, "c-conclude-"+id, worker, IntentConcludedPayload{
		IntentID: id, WorkerID: worker, LeaseToken: token, Fence: fence,
		ConclusionFacts: []Fact{fact}, Reason: SealText(c.redactor, "completed action"), At: at,
	})
	c.facts[fact.ID] = fact
}

func mustEvent(t *testing.T, projectID string, seq uint64, typ EventType, at time.Time, commandID, actor string, payload any, prev string) Event {
	t.Helper()
	event, err := NewEvent(projectID, seq, typ, at, commandID, actor, payload, prev)
	if err != nil {
		t.Fatalf("new %s event: %v", typ, err)
	}
	return event
}

func mustReplay(t *testing.T, events []Event) Projection {
	t.Helper()
	projection, err := Replay(events)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	return projection
}
