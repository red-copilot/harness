package v6

import (
	"testing"
	"time"
)

func TestCompleteReopenLifecycleReplaysConsistently(t *testing.T) {
	chain := newTestChain(t)
	finding := chain.addFinding("f-finding", "service is exposed")

	goal := Reference{Kind: ReferenceFact, ID: chain.project.GoalFactID}
	completion := chain.addIntent(
		"i-complete",
		[]Reference{{Kind: ReferenceFact, ID: finding.ID}},
		IntentComplete,
		"complete",
		&goal,
	)
	chain.claimIntent(completion.ID, "server", "lease-complete", 1)
	proof := Fact{
		ID: "f-completion-proof", ProjectID: chain.project.ID, Kind: FactFinding,
		Description: SealText(chain.redactor, "completion proof"), AssertedBy: "server", CreatedAt: chain.at,
	}
	chain.concludeIntent(completion.ID, "server", "lease-complete", 1, proof)
	chain.append(EventProjectCompleted, "c-complete", "consumer", ProjectCompletedPayload{
		CompletionIntentID: completion.ID,
		CitedFactIDs:       []string{finding.ID},
		Reason:             SealText(chain.redactor, "goal condition satisfied"),
	})

	projection := mustReplay(t, chain.events)
	if projection.Project.Status != ProjectCompleted {
		t.Fatalf("status = %q, want completed", projection.Project.Status)
	}
	if projection.Project.CompletionIntentID != completion.ID {
		t.Fatalf("completion intent = %q, want %q", projection.Project.CompletionIntentID, completion.ID)
	}

	feedbackAt := chain.nextAt()
	feedback := Fact{
		ID: "f-feedback", ProjectID: chain.project.ID, Kind: FactExternalFeedback,
		Description: SealText(chain.redactor, "external correction"), AssertedBy: "consumer", CreatedAt: feedbackAt,
	}
	chain.append(EventFactCreated, "c-reopen", "consumer", FactCreatedPayload{Fact: feedback})
	correction := chain.addIntent(
		"i-correction",
		[]Reference{
			{Kind: ReferenceFact, ID: feedback.ID},
			{Kind: ReferenceIntent, ID: completion.ID},
		},
		IntentCorrection,
		"correct",
		nil,
	)
	chain.append(EventIntentSuperseded, "c-reopen", "consumer", IntentSupersededPayload{
		IntentID: completion.ID,
		Reason:   SealText(chain.redactor, "external feedback superseded completion"),
	})
	chain.append(EventProjectReopened, "c-reopen", "consumer", ProjectReopenedPayload{
		FeedbackFactID:               feedback.ID,
		SupersededCompletionIntentID: completion.ID,
		CorrectionIntentID:           correction.ID,
		Reason:                       SealText(chain.redactor, "consumer reopened search"),
	})

	if err := VerifyProjectChain(chain.events); err != nil {
		t.Fatalf("verify chain: %v", err)
	}
	replayed := mustReplay(t, chain.events)
	if replayed.Project.Status != ProjectActive {
		t.Fatalf("reopened status = %q, want active", replayed.Project.Status)
	}
	if replayed.Project.ReopenCount != 1 {
		t.Fatalf("reopen count = %d, want 1", replayed.Project.ReopenCount)
	}
	if replayed.Intents[completion.ID].State != IntentSuperseded {
		t.Fatalf("old completion state = %q, want superseded", replayed.Intents[completion.ID].State)
	}
	if replayed.Intents[correction.ID].State != IntentOpen {
		t.Fatalf("correction state = %q, want open", replayed.Intents[correction.ID].State)
	}

	online := NewProjection()
	for i, event := range chain.events {
		if err := online.Apply(event); err != nil {
			t.Fatalf("apply %d: %v", i, err)
		}
	}
	onlineDigest, err := online.Digest()
	if err != nil {
		t.Fatal(err)
	}
	replayDigest, err := replayed.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if onlineDigest != replayDigest {
		t.Fatalf("online digest %s != replay digest %s", onlineDigest, replayDigest)
	}
}

func TestStopBumpsInflightFence(t *testing.T) {
	chain := newTestChain(t)
	intent := chain.addIntent(
		"i-explore",
		[]Reference{{Kind: ReferenceFact, ID: chain.project.OriginFactID}},
		IntentExplore,
		"scan",
		nil,
	)
	chain.claimIntent(intent.ID, "worker-1", "lease-1", 1)
	chain.append(EventProjectStopped, "c-stop", "admin", ProjectStatusPayload{
		Reason: SealText(chain.redactor, "operator stop"),
	})
	projection := mustReplay(t, chain.events)
	stopped := projection.Intents[intent.ID]
	if stopped.State != IntentClaimed || stopped.Fence != 2 {
		t.Fatalf("stopped intent = state %q fence %d, want claimed/2", stopped.State, stopped.Fence)
	}
}

func TestProjectCompletionRequiresMatchingCitedFacts(t *testing.T) {
	chain := newTestChain(t)
	finding := chain.addFinding("f-finding", "finding")
	goal := Reference{Kind: ReferenceFact, ID: chain.project.GoalFactID}
	completion := chain.addIntent(
		"i-complete",
		[]Reference{{Kind: ReferenceFact, ID: finding.ID}},
		IntentComplete,
		"complete",
		&goal,
	)
	chain.claimIntent(completion.ID, "server", "lease", 1)
	proof := Fact{
		ID: "f-proof", ProjectID: chain.project.ID, Kind: FactFinding,
		Description: SealText(chain.redactor, "proof"), AssertedBy: "server", CreatedAt: chain.at,
	}
	chain.concludeIntent(completion.ID, "server", "lease", 1, proof)
	bad := chain.append(EventProjectCompleted, "c-complete", "consumer", ProjectCompletedPayload{
		CompletionIntentID: completion.ID,
		CitedFactIDs:       []string{chain.project.GoalFactID},
		Reason:             SealText(chain.redactor, "bad completion"),
	})
	projection := NewProjection()
	for _, event := range chain.events[:len(chain.events)-1] {
		if err := projection.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	if err := projection.Apply(bad); err == nil {
		t.Fatal("completion with mismatched cited facts was accepted")
	}
}

func TestHeartbeatRenewsClaimedLeaseWithoutChangingFence(t *testing.T) {
	chain := newTestChain(t)
	intent := chain.addIntent(
		"i-explore",
		[]Reference{{Kind: ReferenceFact, ID: chain.project.OriginFactID}},
		IntentExplore,
		"scan",
		nil,
	)
	chain.claimIntent(intent.ID, "worker-1", "lease-1", 1)
	at := chain.nextAt()
	newExpiry := at.Add(5 * time.Minute)
	chain.append(EventIntentClaimed, "c-heartbeat", "worker-1", IntentClaimedPayload{
		IntentID: intent.ID, WorkerID: "worker-1", LeaseToken: "lease-1",
		Fence: 1, ClaimedAt: at, ExpiresAt: newExpiry,
	})
	projection := mustReplay(t, chain.events)
	claimed := projection.Intents[intent.ID]
	if claimed.State != IntentClaimed || claimed.Fence != 1 {
		t.Fatalf("heartbeat changed claim state/fence: %+v", claimed)
	}
	if claimed.HeartbeatAt == nil || !claimed.HeartbeatAt.Equal(at) {
		t.Fatalf("heartbeat = %v, want %v", claimed.HeartbeatAt, at)
	}
	if claimed.ExpiresAt == nil || !claimed.ExpiresAt.Equal(newExpiry) {
		t.Fatalf("expiry = %v, want %v", claimed.ExpiresAt, newExpiry)
	}
}

func TestIntentPriorityDefaultsAndRoundTripsThroughEvents(t *testing.T) {
	chain := newTestChain(t)
	from := []Reference{{Kind: ReferenceFact, ID: chain.project.OriginFactID}}
	zero := chain.addIntent("i-zero", from, IntentExplore, "scan", nil)
	prioritized := chain.addIntentWithPriority("i-priority", from, IntentExplore, "scan", nil, 42)

	projection := mustReplay(t, chain.events)
	if got := projection.Intents[zero.ID].Priority; got != 0 {
		t.Fatalf("default priority = %d, want 0", got)
	}
	if got := projection.Intents[prioritized.ID].Priority; got != 42 {
		t.Fatalf("round-tripped priority = %d, want 42", got)
	}

	bad := prioritized
	bad.ID = "i-negative"
	bad.Priority = -1
	if err := bad.Validate(); err == nil {
		t.Fatal("negative intent priority was accepted")
	}
}
