package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

type n2Clock struct {
	mu  sync.Mutex
	now time.Time
}

func newN2Clock() *n2Clock {
	return &n2Clock{now: time.Unix(1_800_000_000, 0).UTC()}
}

func (c *n2Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *n2Clock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delta)
	c.mu.Unlock()
}

func n2Context(actor string, role protocol.Role) context.Context {
	return platformstore.WithPrincipal(context.Background(), platformstore.Principal{Actor: actor, Role: role})
}

func openN2Store(t *testing.T, clock *n2Clock, options ...StoreOption) (*Store, *Database, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "platform.db")
	database, err := OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	var counter atomic.Uint64
	generator := func(prefix string) string {
		return fmt.Sprintf("%s-%d", prefix, counter.Add(1))
	}
	options = append([]StoreOption{WithClock(clock.Now), WithIDGenerator(generator)}, options...)
	store, err := NewStore(database, options...)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, database, path
}

func n2Envelope(t *testing.T, typ protocol.CommandType, projectID, commandID string, body any) protocol.CommandEnvelope {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.CommandEnvelope{
		Type: typ, CommandID: commandID, ProjectID: projectID, Body: encoded,
	}
}

func n2CreateProject(t *testing.T, store *Store) string {
	t.Helper()
	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-create"},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "target-1", Description: "authorized lab", Metadata: json.RawMessage(`{"scope":"lab"}`)},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	result, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectCreate, "", "c-create", request))
	if err != nil {
		t.Fatal(err)
	}
	if result.ProjectID == "" || result.Revision != 1 || result.EventSeq != 1 {
		t.Fatalf("create result = %+v", result)
	}
	return result.ProjectID
}

func TestCreateProjectValidatesRegisteredPackBeforeWriting(t *testing.T) {
	clock := newN2Clock()
	resolver := platformstore.PackResolverFunc(func(ref domain.PackRef) error {
		if ref.ID == "synthetic" && ref.Version == "1" {
			return nil
		}
		return errors.New("pack is not registered")
	})
	store, database, _ := openN2Store(t, clock, WithPackResolver(resolver))

	knownProjectID := n2CreateProject(t, store)
	if knownProjectID == "" {
		t.Fatal("known pack did not create a project")
	}

	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-create-unknown"},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "target-2", Description: "authorized lab"},
		Pack:            protocol.Pack{ID: "unknown", Version: "1"},
	}
	_, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectCreate, "", "c-create-unknown", request))
	assertProtocolCode(t, err, protocol.ErrorInvalidArgument)

	projects, err := store.ListProjects(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].ID != knownProjectID {
		t.Fatalf("projects after rejected create = %+v, want only %s", projects, knownProjectID)
	}
	var rejectedEvents int
	if err := database.db.QueryRow(`SELECT count(*) FROM project_events WHERE command_id = ?`, "c-create-unknown").Scan(&rejectedEvents); err != nil {
		t.Fatal(err)
	}
	if rejectedEvents != 0 {
		t.Fatalf("rejected create wrote %d events", rejectedEvents)
	}
}

func n2CreateFact(t *testing.T, store *Store, projectID, commandID string) {
	t.Helper()
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "evidence", EvidenceRefs: []string{"evidence://1"}},
	}
	if _, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandFactCreate, projectID, commandID, request)); err != nil {
		t.Fatal(err)
	}
}

func n2CreateIntent(t *testing.T, store *Store, projectID, factID, commandID string) string {
	t.Helper()
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            []string{factID}, Kind: domain.IntentExplore, Action: "scan",
	}
	if _, err := store.Execute(n2Context("dispatcher", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, commandID, request)); err != nil {
		t.Fatal(err)
	}
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, intent := range projection.Intents {
		if intent.Action == "scan" {
			return intent.ID
		}
	}
	t.Fatal("created intent not found")
	return ""
}

func n2Claim(t *testing.T, store *Store, projectID, intentID, commandID, worker string, ttl int) protocol.WriteResult {
	t.Helper()
	request := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID, WorkerID: worker, TTLSeconds: ttl,
	}
	result, err := store.Execute(n2Context(worker, protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentClaim, projectID, commandID, request))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestStoreCompleteReopenHistoryAndVerify(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")
	factProjection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var findingID string
	for id, fact := range factProjection.Facts {
		if fact.Kind == domain.FactFinding {
			findingID = id
		}
	}
	if findingID == "" {
		t.Fatal("finding not projected")
	}

	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-complete"},
		CitedFacts:      []string{findingID}, Reason: "goal satisfied",
	}
	first, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandProjectComplete, projectID, "c-complete", complete))
	if err != nil {
		t.Fatal(err)
	}
	if first.EventSeq != 6 {
		t.Fatalf("complete event seq = %d, want 6", first.EventSeq)
	}
	completed, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Project.Status != domain.ProjectCompleted {
		t.Fatalf("status = %s", completed.Project.Status)
	}
	completionID := completed.Project.CompletionIntentID
	if completionID == "" || completed.Intents[completionID].State != domain.IntentConcluded {
		t.Fatalf("completion intent = %+v", completed.Intents[completionID])
	}
	historyBefore, err := store.Events(context.Background(), projectID, 0)
	if err != nil {
		t.Fatal(err)
	}

	reopen := protocol.ProjectReopenRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-reopen"},
		Feedback:        protocol.Feedback{Description: "counterexample", EvidenceRefs: []string{"evidence://2"}},
		Reason:          "external correction",
	}
	second, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandProjectReopen, projectID, "c-reopen", reopen))
	if err != nil {
		t.Fatal(err)
	}
	if second.EventSeq != 9 {
		t.Fatalf("reopen event seq = %d, want 9", second.EventSeq)
	}
	reopened, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Project.Status != domain.ProjectActive || reopened.Project.ReopenCount != 1 {
		t.Fatalf("reopened project = %+v", reopened.Project)
	}
	if reopened.Intents[completionID].State != domain.IntentSuperseded {
		t.Fatalf("completion state = %s", reopened.Intents[completionID].State)
	}
	historyAfter, err := store.Events(context.Background(), projectID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range historyBefore {
		if historyBefore[i].Hash != historyAfter[i].Hash {
			t.Fatalf("historical event %d changed", historyBefore[i].Seq)
		}
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
}

func TestStorePersistsIntentPriorityAcrossReopen(t *testing.T) {
	clock := newN2Clock()
	store, _, path := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	priority := 17
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-priority"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            domain.IntentExplore,
		Action:          "scan",
		Priority:        &priority,
	}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandIntentCreate, projectID, "c-priority", request)); err != nil {
		t.Fatal(err)
	}
	projection, err = store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var intentID string
	for id, intent := range projection.Intents {
		if intent.Action == "scan" {
			intentID = id
			if intent.Priority != priority {
				t.Fatalf("projected priority = %d, want %d", intent.Priority, priority)
			}
		}
	}
	if intentID == "" {
		t.Fatal("priority intent not found")
	}
	var storedPriority int
	if err := store.database.DB().QueryRow(`SELECT priority FROM intents WHERE id = ?`, intentID).Scan(&storedPriority); err != nil {
		t.Fatal(err)
	}
	if storedPriority != priority {
		t.Fatalf("stored priority = %d, want %d", storedPriority, priority)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(database, WithClock(clock.Now))
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	reloaded, err := reopened.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Intents[intentID].Priority; got != priority {
		t.Fatalf("reopened priority = %d, want %d", got, priority)
	}
}

func TestStoreCommandIdempotencyPrecedesValidation(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	first, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandFactCreate, projectID, "c-fact", protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-fact"},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "first"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	// The body is deliberately malformed and the role cannot write. Dedupe is
	// still required to return the first result.
	replay := protocol.CommandEnvelope{Type: protocol.CommandFactCreate, CommandID: "c-fact", ProjectID: projectID, Body: []byte(`{`)}
	second, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), replay)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Replayed || second.EventSeq != first.EventSeq || second.Revision != first.Revision {
		t.Fatalf("replay = %+v first=%+v", second, first)
	}
	events, err := store.Events(context.Background(), projectID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
}

func TestStoreStaleFenceStopResumeHeartbeatAndReap(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var factID string
	for id, fact := range projection.Facts {
		if fact.Kind == domain.FactFinding {
			factID = id
		}
	}
	intentID := n2CreateIntent(t, store, projectID, factID, "c-intent")
	claim := n2Claim(t, store, projectID, intentID, "c-claim", "worker-1", 5)
	claimEvent, err := store.Event(context.Background(), projectID, claim.EventSeq)
	if err != nil {
		t.Fatal(err)
	}
	var claimed domain.IntentClaimedPayload
	if err := json.Unmarshal(claimEvent.Payload, &claimed); err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Second)
	heartbeat := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-heartbeat"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken, Fence: claimed.Fence, TTLSeconds: 10,
	}
	if _, err := store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentHeartbeat, projectID, "c-heartbeat", heartbeat)); err != nil {
		t.Fatal(err)
	}
	projection, err = store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if !projection.Intents[intentID].ExpiresAt.After(clock.Now()) {
		t.Fatal("heartbeat did not extend lease")
	}

	stop := protocol.ProjectActionRequest{CommandMetadata: protocol.CommandMetadata{CommandID: "c-stop"}, Reason: "operator stop"}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectStop, projectID, "c-stop", stop)); err != nil {
		t.Fatal(err)
	}
	staleConclude := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-old-conclude"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken, Fence: claimed.Fence,
		Facts: []protocol.FactProposal{{Kind: domain.FactFinding, Description: "late"}}, Reason: "late result",
	}
	_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentConclude, projectID, "c-old-conclude", staleConclude))
	assertProtocolCode(t, err, protocol.ErrorStaleFence)
	resume := protocol.ProjectActionRequest{CommandMetadata: protocol.CommandMetadata{CommandID: "c-resume"}, Reason: "operator resume"}
	if _, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectResume, projectID, "c-resume", resume)); err != nil {
		t.Fatal(err)
	}
	staleConclude.CommandID = "c-old-conclude-2"
	_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentConclude, projectID, "c-old-conclude-2", staleConclude))
	assertProtocolCode(t, err, protocol.ErrorStaleFence)

	clock.Advance(20 * time.Second)
	count, err := store.Reap(context.Background(), projectID, "expired")
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("reaped = %d, want 1", count)
	}
	projection, err = store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Intents[intentID].State != domain.IntentOpen {
		t.Fatalf("intent state = %s", projection.Intents[intentID].State)
	}
}

func TestStoreConcurrentClaimHasOneWinner(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var factID string
	for id, fact := range projection.Facts {
		if fact.Kind == domain.FactFinding {
			factID = id
		}
	}
	intentID := n2CreateIntent(t, store, projectID, factID, "c-intent")

	const workers = 12
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			worker := fmt.Sprintf("worker-%d", i)
			request := protocol.IntentClaimRequest{
				CommandMetadata: protocol.CommandMetadata{CommandID: fmt.Sprintf("c-claim-%d", i)},
				IntentID:        intentID, WorkerID: worker, TTLSeconds: 30,
			}
			_, err := store.Execute(n2Context(worker, protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentClaim, projectID, fmt.Sprintf("c-claim-%d", i), request))
			if err == nil {
				successes.Add(1)
				return
			}
			assertProtocolCode(t, err, protocol.ErrorConflict)
		}(i)
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("successes = %d, want 1", successes.Load())
	}
}

func TestStoreVerifyDetectsChainAndProjectionTampering(t *testing.T) {
	clock := newN2Clock()
	store, database, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")

	if _, err := database.DB().Exec(`DROP TRIGGER project_events_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB().Exec(`UPDATE project_events SET payload = ? WHERE project_id = ? AND seq = 2`, []byte(`{"tampered":true}`), projectID); err != nil {
		t.Fatal(err)
	}
	err := store.Verify(context.Background(), projectID)
	assertProtocolCode(t, err, protocol.ErrorChainInvalid)

	// Restore a clean chain from a second database and prove projection-only
	// tampering is also detected.
	cleanClock := newN2Clock()
	clean, cleanDB, _ := openN2Store(t, cleanClock)
	cleanProject := n2CreateProject(t, clean)
	if _, err := cleanDB.DB().Exec(`UPDATE projects SET revision = revision + 10 WHERE id = ?`, cleanProject); err != nil {
		t.Fatal(err)
	}
	err = clean.Verify(context.Background(), cleanProject)
	assertProtocolCode(t, err, protocol.ErrorChainInvalid)

	missingClock := newN2Clock()
	missing, missingDB, _ := openN2Store(t, missingClock)
	missingProject := n2CreateProject(t, missing)
	n2CreateFact(t, missing, missingProject, "c-missing-fact")
	if _, err := missingDB.DB().Exec(`DROP TRIGGER project_events_no_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := missingDB.DB().Exec(`DELETE FROM project_events WHERE project_id = ? AND seq = 2`, missingProject); err != nil {
		t.Fatal(err)
	}
	err = missing.Verify(context.Background(), missingProject)
	assertProtocolCode(t, err, protocol.ErrorChainInvalid)
}

func TestStoreCrashMidCommandRollsBackJournalAndProjection(t *testing.T) {
	clock := newN2Clock()
	store, _, path := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var findingID string
	for id, fact := range projection.Facts {
		if fact.Kind == domain.FactFinding {
			findingID = id
		}
	}
	beforeHead := projection.HeadSeq
	store.afterEvent = func(event domain.Event) error {
		if event.Seq == beforeHead+2 {
			return errors.New("injected crash")
		}
		return nil
	}
	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "c-complete"},
		CitedFacts:      []string{findingID}, Reason: "goal satisfied",
	}
	if _, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandProjectComplete, projectID, "c-complete", complete)); err == nil {
		t.Fatal("injected crash was not returned")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedDB, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopenedDB.Close() }()
	reopened, err := NewStore(reopenedDB, WithClock(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	projection, err = reopened.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.HeadSeq != beforeHead || projection.Project.Status != domain.ProjectActive {
		t.Fatalf("partial transaction survived: head=%d status=%s", projection.HeadSeq, projection.Project.Status)
	}
	if err := reopened.Verify(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
}

func assertProtocolCode(t *testing.T, err error, code protocol.ErrorCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected protocol error %s", code)
	}
	got, ok := protocol.AsError(err)
	if !ok {
		t.Fatalf("error is not protocol.Error: %v", err)
	}
	if got.Code != code {
		t.Fatalf("error code = %s, want %s: %v", got.Code, code, err)
	}
}

func TestStoreExpectedRevisionIsCheckedBeforeMutation(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	wrong := projection.HeadSeq + 5
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-stale", ExpectedRevision: &wrong},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "stale"},
	}
	envelope := n2Envelope(t, protocol.CommandFactCreate, projectID, "fact-stale", request)
	envelope.ExpectedRevision = &wrong
	_, err = store.Execute(n2Context("consumer", protocol.RoleConsumer), envelope)
	assertProtocolCode(t, err, protocol.ErrorStaleRevision)
	after, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if after.HeadSeq != projection.HeadSeq {
		t.Fatalf("stale revision appended events: %d -> %d", projection.HeadSeq, after.HeadSeq)
	}
	current := projection.HeadSeq
	request.CommandID = "fact-current"
	request.ExpectedRevision = &current
	envelope = n2Envelope(t, protocol.CommandFactCreate, projectID, "fact-current", request)
	envelope.ExpectedRevision = &current
	if _, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), envelope); err != nil {
		t.Fatal(err)
	}
}

func TestStoreRestartRequeuesInFlightClaims(t *testing.T) {
	clock := newN2Clock()
	store, database, path := openN2Store(t, clock)
	projectID := n2CreateProject(t, store)
	n2CreateFact(t, store, projectID, "c-fact")
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	var factID string
	for id, fact := range projection.Facts {
		if fact.Kind == domain.FactFinding {
			factID = id
		}
	}
	intentID := n2CreateIntent(t, store, projectID, factID, "c-intent")
	claim := n2Claim(t, store, projectID, intentID, "c-claim", "worker-1", 60)
	claimEvent, err := store.Event(context.Background(), projectID, claim.EventSeq)
	if err != nil {
		t.Fatal(err)
	}
	var claimed domain.IntentClaimedPayload
	if err := json.Unmarshal(claimEvent.Payload, &claimed); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedDB, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(reopenedDB, WithClock(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	count, err := reopened.Recover(context.Background(), "server restart")
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("recovered = %d, want 1", count)
	}
	projection, err = reopened.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Intents[intentID].State != domain.IntentOpen {
		t.Fatalf("intent state = %s, want open", projection.Intents[intentID].State)
	}
	heartbeat := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "heartbeat-after-restart"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence, TTLSeconds: 30,
	}
	_, err = reopened.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentHeartbeat, projectID, "heartbeat-after-restart", heartbeat))
	assertProtocolCode(t, err, protocol.ErrorStaleFence)
}

func TestStoreRedactsRegisteredSecretsBeforePersistence(t *testing.T) {
	clock := newN2Clock()
	redactor := domain.NewRedactor("s3cr3t")
	store, database, _ := openN2Store(t, clock, WithRedactor(redactor))
	create := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create-redacted"},
		Origin:          protocol.Origin{Description: "origin s3cr3t"},
		Goal:            protocol.Goal{Description: "goal s3cr3t"},
		Target:          protocol.Target{ID: "target", Description: "target s3cr3t"},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	created, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectCreate, "", "create-redacted", create))
	if err != nil {
		t.Fatal(err)
	}
	fact := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-redacted"},
		FactProposal: protocol.FactProposal{
			Kind: domain.FactFinding, Description: "finding s3cr3t",
			Payload: json.RawMessage(`{"secret":"s3cr3t","deliverable":"flag{keep}"}`),
		},
	}
	if _, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandFactCreate, created.ProjectID, "fact-redacted", fact)); err != nil {
		t.Fatal(err)
	}
	hint := protocol.HintCreateRequest{CommandMetadata: protocol.CommandMetadata{CommandID: "hint-redacted"}, Body: "hint s3cr3t flag{keep}"}
	if _, err := store.Execute(n2Context("consumer", protocol.RoleConsumer), n2Envelope(t, protocol.CommandHintCreate, created.ProjectID, "hint-redacted", hint)); err != nil {
		t.Fatal(err)
	}
	rows, err := database.DB().Query(`SELECT payload FROM project_events WHERE project_id = ?`, created.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	var persisted []byte
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		persisted = append(persisted, payload...)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	var factText string
	if err := database.DB().QueryRow(`SELECT description FROM facts WHERE project_id = ? AND kind = 'finding'`, created.ProjectID).Scan(&factText); err != nil {
		t.Fatal(err)
	}
	persisted = append(persisted, []byte(factText)...)
	if strings.Contains(string(persisted), "s3cr3t") {
		t.Fatal("registered secret reached journal or projection")
	}
	if !strings.Contains(string(persisted), "flag{keep}") {
		t.Fatal("non-secret deliverable was redacted")
	}
}
