package sqlite

import (
	"context"
	"errors"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

// TestStoreWorkerCannotAbandonOpenIntent pins the policy boundary: an execution
// role cannot terminate a direction nobody claimed; that is an admin decision.
func TestStoreWorkerCannotAbandonOpenIntent(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")

	request := protocol.IntentReleaseRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-release"},
		IntentID:        intentID,
		Target:          domain.IntentReleased,
		Reason:          "kill it",
	}
	_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentRelease, projectID, "c-release", request))
	assertProtocolCode(t, err, protocol.ErrorForbidden)

	if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentOpen {
		t.Fatalf("open intent changed to %s", after.State)
	}
}

// TestStoreSystemRequeueDoesNotConsumeRetryBudget pins that crash recovery is not
// a failed attempt: system requeues must not push an Intent toward abandonment.
func TestStoreSystemRequeueDoesNotConsumeRetryBudget(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")

	for attempt := 0; attempt < 5; attempt++ {
		n2Claim(t, store, projectID, intentID, "c-claim-recover", "worker-1", 30)
		if _, err := store.Recover(context.Background(), "process restart"); err != nil {
			t.Fatal(err)
		}
		if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentOpen {
			t.Fatalf("recovery %d left state %s, want open", attempt+1, after.State)
		}
	}

	n2Claim(t, store, projectID, intentID, "c-claim-real", "worker-1", 30)
	intent := n2IntentByID(t, store, projectID, intentID)
	n2ReleaseToOpen(t, store, projectID, intent, "c-release-real")
	if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentOpen {
		t.Fatalf("first real requeue after five recoveries left state %s, want open", after.State)
	}
}

// TestStoreProposeRejectsReservedAction pins that a planner cannot re-use the
// server-authored action vocabulary.
func TestStoreProposeRejectsReservedAction(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"bootstrap", "correct", "complete"} {
		err := n2Propose(t, store, projectID, "c-propose-"+action, []string{projection.Project.OriginFactID}, domain.IntentExplore, action)
		assertProtocolCode(t, err, protocol.ErrorInvalidArgument)
	}
}

type rejectingPolicy struct{ err error }

func (p rejectingPolicy) CheckIntent(domain.PackRef, domain.Intent) error { return p.err }

func (p rejectingPolicy) CheckConclusion(domain.PackRef, []domain.Fact) error { return p.err }

// TestStoreClaimEnforcesIntentPolicy pins that pack policy runs in the claim
// transaction: a client talking to the store directly cannot skip the check the
// dispatcher performs.
func TestStoreClaimEnforcesIntentPolicy(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")

	store.intentPolicy = rejectingPolicy{err: errors.New("policy says no")}
	claim := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-claim"},
		IntentID:        intentID, WorkerID: "worker-1", TTLSeconds: 30,
	}
	_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentClaim, projectID, "c-claim", claim))
	assertProtocolCode(t, err, protocol.ErrorInvalidArgument)

	store.intentPolicy = nil
	n2Claim(t, store, projectID, intentID, "c-claim-ok", "worker-1", 30)
	if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentClaimed {
		t.Fatalf("claim after policy removal left state %s", after.State)
	}
}

// TestStoreConcludeEnforcesEvidencePolicy pins that evidence rules run in the
// conclude transaction, not only in the dispatcher: a worker with a direct client
// cannot land an unevidenced finding.
func TestStoreConcludeEnforcesEvidencePolicy(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-intent")
	n2Claim(t, store, projectID, intentID, "c-claim", "worker-1", 30)
	claimed := n2IntentByID(t, store, projectID, intentID)

	store.intentPolicy = rejectingPolicy{err: errors.New("evidence required")}
	conclude := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-conclude"},
		IntentID:        intentID, WorkerID: claimed.ClaimedBy,
		LeaseToken: claimed.LeaseToken, Fence: claimed.Fence,
		Facts:  []protocol.FactProposal{{Kind: domain.FactFinding, Description: "no evidence"}},
		Reason: "looks done",
	}
	_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentConclude, projectID, "c-conclude", conclude))
	assertProtocolCode(t, err, protocol.ErrorInvalidArgument)
	if after := n2IntentByID(t, store, projectID, intentID); after.State != domain.IntentClaimed {
		t.Fatalf("rejected conclusion changed state to %s", after.State)
	}
}
