package sqlite

import (
	"context"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	packdomain "github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestStoreStagnateAppendsEventAndReasonIntent(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	before, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.ProjectStagnateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-stagnate"},
		From:            []string{before.Project.OriginFactID, before.Project.GoalFactID},
		Action:          packdomain.ActionReason,
		Reason:          "no revision change",
	}
	result, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectStagnate, projectID, "c-stagnate", request))
	if err != nil {
		t.Fatal(err)
	}
	if result.EventSeq != before.HeadSeq+2 {
		t.Fatalf("stagnate head = %d, want %d", result.EventSeq, before.HeadSeq+2)
	}
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Project.Status != domain.ProjectActive {
		t.Fatalf("status = %s", after.Project.Status)
	}
	events, err := store.Events(context.Background(), projectID, before.HeadSeq)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != domain.EventProjectStagnated || events[1].Type != domain.EventIntentCreated {
		t.Fatalf("stagnation events = %+v", events)
	}
	reasonIntentID := ""
	for id, intent := range after.Intents {
		if intent.Kind == domain.IntentReason {
			reasonIntentID = id
		}
	}
	if reasonIntentID == "" || after.Intents[reasonIntentID].State != domain.IntentOpen {
		t.Fatalf("reason intent = %+v", after.Intents[reasonIntentID])
	}
}

func TestStoreRejectsStagnationWithOpenWork(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intent := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-intent"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            domain.IntentExplore,
		Action:          "scan",
	}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-intent", intent)); err != nil {
		t.Fatal(err)
	}
	request := protocol.ProjectStagnateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-stagnate"},
		From:            []string{projection.Project.OriginFactID},
		Action:          packdomain.ActionReason,
		Reason:          "no revision change",
	}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectStagnate, projectID, "c-stagnate", request)); err == nil {
		t.Fatal("stagnation with open work accepted")
	}
}
