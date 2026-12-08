package sqlite

import (
	"context"
	"fmt"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func n2Propose(t *testing.T, store *Store, projectID, commandID string, from []string, kind domain.IntentKind, action string) error {
	t.Helper()
	request := protocol.IntentProposeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            from,
		Kind:            kind,
		Action:          action,
	}
	_, err := store.Execute(n2Context("planner-1", protocol.RolePlanner), n2Envelope(t, protocol.CommandIntentPropose, projectID, commandID, request))
	return err
}

// TestStorePlannerRoleIsProposeOnly pins the store-side role isolation: a
// planner can only append a direction proposal, never execute, conclude, or
// write Facts.
func TestStorePlannerRoleIsProposeOnly(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	planner := n2Context("planner-1", protocol.RolePlanner)

	claim := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-claim"},
		IntentID:        "i-1", WorkerID: "planner-1", TTLSeconds: 30,
	}
	_, err = store.Execute(planner, n2Envelope(t, protocol.CommandIntentClaim, projectID, "c-claim", claim))
	assertProtocolCode(t, err, protocol.ErrorForbidden)

	fact := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-fact"},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "forged"},
	}
	_, err = store.Execute(planner, n2Envelope(t, protocol.CommandFactCreate, projectID, "c-fact", fact))
	assertProtocolCode(t, err, protocol.ErrorForbidden)

	other, err := store.Execute(n2Context("planner-1", protocol.RolePlanner), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-create", protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-create"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            domain.IntentReason,
		Action:          "reason",
	}))
	assertProtocolCode(t, err, protocol.ErrorForbidden)
	if other.ProjectID != "" {
		t.Fatalf("forbidden command returned a result: %+v", other)
	}

	if err := n2Propose(t, store, projectID, "c-propose-ok", []string{projection.Project.OriginFactID}, domain.IntentReason, "reason"); err != nil {
		t.Fatalf("planner proposal rejected: %v", err)
	}
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, intent := range after.Intents {
		if intent.Creator == "planner-1" && intent.State == domain.IntentOpen {
			found = true
		}
	}
	if !found {
		t.Fatalf("planner proposal not projected: %+v", after.Intents)
	}
}

// TestStorePlannerProposalDeduplicatesPendingDirections pins the structural
// alternative to a similarity threshold: the same source set, kind and action
// cannot be pending twice.
func TestStorePlannerProposalDeduplicatesPendingDirections(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	findingID := n2CreateFactOfKind(t, store, projectID, "c-fact", domain.FactFinding)
	originID := projection.Project.OriginFactID

	if err := n2Propose(t, store, projectID, "c-propose-1", []string{originID, findingID}, domain.IntentExplore, "scan"); err != nil {
		t.Fatal(err)
	}
	err = n2Propose(t, store, projectID, "c-propose-2", []string{originID, findingID}, domain.IntentExplore, "scan")
	assertProtocolCode(t, err, protocol.ErrorConflict)
	err = n2Propose(t, store, projectID, "c-propose-3", []string{findingID, originID}, domain.IntentExplore, "scan")
	assertProtocolCode(t, err, protocol.ErrorConflict)
	if err := n2Propose(t, store, projectID, "c-propose-4", []string{originID, findingID}, domain.IntentExplore, "bruteforce"); err != nil {
		t.Fatalf("different action rejected: %v", err)
	}

	// A concluded direction is no longer pending, so it may be proposed again.
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var scanID string
	for id, intent := range after.Intents {
		if intent.Action == "scan" {
			scanID = id
		}
	}
	n2Claim(t, store, projectID, scanID, "c-claim", "worker-1", 30)
	claimed := n2IntentByID(t, store, projectID, scanID)
	conclude := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-conclude"},
		IntentID:        scanID,
		WorkerID:        claimed.ClaimedBy,
		LeaseToken:      claimed.LeaseToken,
		Fence:           claimed.Fence,
		Facts:           []protocol.FactProposal{{Kind: domain.FactFinding, Description: "done", EvidenceRefs: []string{"evidence://1"}}},
		Reason:          "concluded",
	}
	if _, err := store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentConclude, projectID, "c-conclude", conclude)); err != nil {
		t.Fatal(err)
	}
	if err := n2Propose(t, store, projectID, "c-propose-5", []string{originID, findingID}, domain.IntentExplore, "scan"); err != nil {
		t.Fatalf("re-proposal after conclusion rejected: %v", err)
	}
}

// TestStorePlannerPriorityCapIsEnforced pins that the cap is a wire rule, so a
// planner cannot outrank an operator decision even by crafting a raw envelope.
func TestStorePlannerPriorityCapIsEnforced(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	over := domain.MaxPlannerPriority + 1
	request := protocol.IntentProposeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-propose-over"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            domain.IntentExplore,
		Action:          fmt.Sprintf("scan-%d", over),
		Priority:        &over,
	}
	_, err = store.Execute(n2Context("planner-1", protocol.RolePlanner), n2Envelope(t, protocol.CommandIntentPropose, projectID, "c-propose-over", request))
	assertProtocolCode(t, err, protocol.ErrorInvalidArgument)
}
