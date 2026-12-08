package sqlite

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func n2IntentByID(t *testing.T, store *Store, projectID, intentID string) domain.Intent {
	t.Helper()
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intent, ok := projection.Intents[intentID]
	if !ok {
		t.Fatalf("intent %s not projected", intentID)
	}
	return intent
}

func n2ReleaseToOpen(t *testing.T, store *Store, projectID string, intent domain.Intent, commandID string) {
	t.Helper()
	request := protocol.IntentReleaseRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intent.ID,
		WorkerID:        intent.ClaimedBy,
		LeaseToken:      intent.LeaseToken,
		Fence:           intent.Fence,
		Target:          domain.IntentOpen,
		Reason:          "worker asked to retry",
	}
	if _, err := store.Execute(n2Context(intent.ClaimedBy, protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentRelease, projectID, commandID, request)); err != nil {
		t.Fatal(err)
	}
}

func n2CreateFactOfKind(t *testing.T, store *Store, projectID, commandID string, kind domain.FactKind) string {
	t.Helper()
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		FactProposal:    protocol.FactProposal{Kind: kind, Description: string(kind) + " fact", EvidenceRefs: []string{"evidence://1"}},
	}
	before, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandFactCreate, projectID, commandID, request)); err != nil {
		t.Fatal(err)
	}
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for id, fact := range after.Facts {
		if _, existed := before.Facts[id]; !existed && fact.Kind == kind {
			return id
		}
	}
	t.Fatalf("created %s fact not projected", kind)
	return ""
}

// TestStoreRequeueCapAbandonsIntent pins the server-side retry cap: one Intent
// may be requeued MaxIntentRequeues times, after which the single writer turns
// the requeue into an abandonment. A client cannot keep an Intent alive.
func TestStoreRequeueCapAbandonsIntent(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")

	for attempt := 0; attempt < domain.MaxIntentRequeues; attempt++ {
		n2Claim(t, store, projectID, intentID, fmt.Sprintf("c-claim-%d", attempt), "worker-1", 30)
		intent := n2IntentByID(t, store, projectID, intentID)
		n2ReleaseToOpen(t, store, projectID, intent, fmt.Sprintf("c-release-%d", attempt))
		after := n2IntentByID(t, store, projectID, intentID)
		if after.State != domain.IntentOpen {
			t.Fatalf("requeue %d left state %s, want open", attempt+1, after.State)
		}
	}

	n2Claim(t, store, projectID, intentID, "c-claim-final", "worker-1", 30)
	intent := n2IntentByID(t, store, projectID, intentID)
	n2ReleaseToOpen(t, store, projectID, intent, "c-release-final")
	final := n2IntentByID(t, store, projectID, intentID)
	if final.State != domain.IntentReleased {
		t.Fatalf("state after cap = %s, want released", final.State)
	}
	if final.Reason == nil || !strings.Contains(final.Reason.String(), "requeue limit") {
		t.Fatalf("cap reason = %v", final.Reason)
	}
}

// TestStoreReapHonoursRequeueCap pins that lease expiry follows the same cap as
// an explicit release, so an unreachable worker cannot loop an Intent forever.
func TestStoreReapHonoursRequeueCap(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")

	for attempt := 0; attempt < domain.MaxIntentRequeues; attempt++ {
		n2Claim(t, store, projectID, intentID, fmt.Sprintf("c-claim-%d", attempt), "worker-1", 30)
		clock.Advance(31 * time.Second)
		if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentReap, projectID, fmt.Sprintf("c-reap-%d", attempt), protocol.IntentReapRequest{
			CommandMetadata: protocol.CommandMetadata{CommandID: fmt.Sprintf("c-reap-%d", attempt)},
			Reason:          "lease expired",
		})); err != nil {
			t.Fatal(err)
		}
		if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentOpen {
			t.Fatalf("reap %d left state %s, want open", attempt+1, after.State)
		}
	}

	n2Claim(t, store, projectID, intentID, "c-claim-final", "worker-1", 30)
	clock.Advance(31 * time.Second)
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentReap, projectID, "c-reap-final", protocol.IntentReapRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-reap-final"},
		Reason:          "lease expired",
	})); err != nil {
		t.Fatal(err)
	}
	final := n2IntentByID(t, store, projectID, intentID)
	if final.State != domain.IntentReleased {
		t.Fatalf("state after reap cap = %s, want released", final.State)
	}
}

// TestStoreRejectsIntentFromNonAuthoritativeFacts pins the structural
// precondition validation: a refuted premise or a worker's self-reported goal
// candidate can never anchor a new direction.
func TestStoreRejectsIntentFromNonAuthoritativeFacts(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)

	for _, tc := range []struct {
		name string
		kind domain.FactKind
	}{
		{"negative", domain.FactNegative},
		{"goal candidate", domain.FactGoalCandidate},
		{"plan", domain.FactPlan},
	} {
		factID := n2CreateFactOfKind(t, store, projectID, "c-fact-"+strings.ReplaceAll(tc.name, " ", "-"), tc.kind)
		request := protocol.IntentCreateRequest{
			CommandMetadata: protocol.CommandMetadata{CommandID: "c-intent-" + string(tc.kind)},
			From:            []string{factID},
			Kind:            domain.IntentExplore,
			Action:          "scan",
		}
		_, err := store.Execute(n2Context("dispatcher", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-intent-"+string(tc.kind), request))
		assertProtocolCode(t, err, protocol.ErrorInvalidArgument)
	}

	findingID := n2CreateFactOfKind(t, store, projectID, "c-fact-finding", domain.FactFinding)
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-intent-ok"},
		From:            []string{findingID},
		Kind:            domain.IntentExplore,
		Action:          "scan",
	}
	if _, err := store.Execute(n2Context("dispatcher", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-intent-ok", request)); err != nil {
		t.Fatalf("finding anchored intent rejected: %v", err)
	}
}

// TestStoreAbandonOnlyAcceptsOpenIntent pins the boundary between policy and
// lease: admins abandon directions nobody claimed; a claimed intent still belongs
// to its worker.
func TestStoreAbandonOnlyAcceptsOpenIntent(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	claimableID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent-1")

	abandon := func(intentID, commandID string) error {
		request := protocol.IntentAbandonRequest{
			CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
			IntentID:        intentID,
			Reason:          "premise refuted",
		}
		_, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentAbandon, projectID, commandID, request))
		return err
	}

	n2Claim(t, store, projectID, claimableID, "c-claim", "worker-1", 30)
	assertProtocolCode(t, abandon(claimableID, "c-abandon-claimed"), protocol.ErrorConflict)
	released := n2IntentByID(t, store, projectID, claimableID)
	if released.State != domain.IntentClaimed {
		t.Fatalf("claimed intent state = %s, want claimed", released.State)
	}

	create := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-intent-2"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            domain.IntentExplore,
		Action:          "second",
	}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-intent-2", create)); err != nil {
		t.Fatal(err)
	}
	var openID string
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for id, intent := range after.Intents {
		if intent.Action == "second" {
			openID = id
		}
	}
	if openID == "" {
		t.Fatal("second intent not projected")
	}
	if err := abandon(openID, "c-abandon-open"); err != nil {
		t.Fatalf("abandon open intent: %v", err)
	}
	abandoned := n2IntentByID(t, store, projectID, openID)
	if abandoned.State != domain.IntentReleased {
		t.Fatalf("abandoned state = %s, want released", abandoned.State)
	}
	if abandoned.Reason == nil || abandoned.Reason.String() != "premise refuted" {
		t.Fatalf("abandon reason = %v", abandoned.Reason)
	}
	assertProtocolCode(t, abandon(openID, "c-abandon-again"), protocol.ErrorConflict)
}
