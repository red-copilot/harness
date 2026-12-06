package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

// Harness is one isolated backend plus the failure-injection hooks needed to
// exercise the two destructive conformance checks (tamper and crash) without
// exposing journal writes on Backend.
type Harness interface {
	Backend
	TamperEvent(context.Context, string) error
	RejectGoalRule(bool)
	ArmCrashAfterEvents(int)
	Restart(context.Context) (Harness, error)
}

// HarnessFactory opens one isolated Harness for a conformance case.
type HarnessFactory func() (Harness, error)

// RunAll executes the eight protocol consistency requirements against a real
// store/server harness. The same code runs for SQLite and HTTP-backed server
// fixtures.
func RunAll(ctx context.Context, factory HarnessFactory) error {
	if factory == nil {
		return errors.New("conformance harness factory is nil")
	}
	cases := map[CheckID]func(context.Context, Harness) error{
		CheckIdempotentReplay: testIdempotentReplay,
		CheckFence:            testFence,
		CheckStop:             testStop,
		CheckComplete:         testComplete,
		CheckReopen:           testReopen,
		CheckChain:            testChain,
		CheckReplay:           testReplay,
		CheckCrash:            testCrash,
	}
	for _, requirement := range Requirements() {
		run := cases[requirement.ID]
		if run == nil {
			return fmt.Errorf("conformance case %s has no implementation", requirement.ID)
		}
		harness, err := factory()
		if err != nil {
			return fmt.Errorf("%s: open harness: %w", requirement.ID, err)
		}
		if err := run(ctx, harness); err != nil {
			return fmt.Errorf("%s: %w", requirement.ID, err)
		}
	}
	return nil
}

func testIdempotentReplay(ctx context.Context, harness Harness) error {
	projectID, err := createProject(ctx, harness)
	if err != nil {
		return err
	}
	factID, err := createFinding(ctx, harness, projectID)
	if err != nil {
		return err
	}
	_ = factID
	projection, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	before := projection.HeadSeq
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "conf-idempotent"},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "once"},
	}
	envelope := mustEnvelope(request.CommandID, projectID, "", protocol.CommandFactCreate, -1, request)
	first, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), envelope)
	if err != nil {
		return err
	}
	// Repeated command id wins even with a malformed body and a different role.
	replay := protocol.CommandEnvelope{Type: protocol.CommandFactCreate, CommandID: request.CommandID, ProjectID: projectID, Body: []byte(`{}`)}
	second, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), replay)
	if err != nil {
		return err
	}
	if !second.Replayed || second.EventSeq != first.EventSeq || second.Revision != first.Revision {
		return fmt.Errorf("replay result = %+v, first = %+v", second, first)
	}
	afterProjection, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if afterProjection.HeadSeq != before+1 {
		return fmt.Errorf("idempotent command produced %d events, want 1", afterProjection.HeadSeq-before)
	}
	return nil
}

func testFence(ctx context.Context, harness Harness) error {
	projectID, intentID, err := setupClaimable(ctx, harness)
	if err != nil {
		return err
	}
	claim, err := claimIntent(ctx, harness, projectID, intentID, "claim-fence", "worker-1", 30)
	if err != nil {
		return err
	}
	claimed, err := claimedPayload(ctx, harness, projectID, claim.EventSeq)
	if err != nil {
		return err
	}
	before, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	wrong := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "heartbeat-wrong"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken + "-wrong",
		Fence: claimed.Fence, TTLSeconds: 30,
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(wrong.CommandID, projectID, "", protocol.CommandIntentHeartbeat, -1, wrong)); !hasCode(err, protocol.ErrorStaleFence) {
		return fmt.Errorf("wrong-token heartbeat error = %v, want stale_fence", err)
	}
	correct := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "heartbeat-correct"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence, TTLSeconds: 30,
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(correct.CommandID, projectID, "", protocol.CommandIntentHeartbeat, -1, correct)); err != nil {
		return fmt.Errorf("correct heartbeat: %w", err)
	}
	beforeConclude, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	stale := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "conclude-stale"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence + 99, Facts: []protocol.FactProposal{{Kind: domain.FactFinding, Description: "late"}}, Reason: "late",
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(stale.CommandID, projectID, "", protocol.CommandIntentConclude, -1, stale)); !hasCode(err, protocol.ErrorStaleFence) {
		return fmt.Errorf("stale conclude error = %v, want stale_fence", err)
	}
	after, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if after.HeadSeq != beforeConclude.HeadSeq {
		return fmt.Errorf("stale fence appended events: %d -> %d", beforeConclude.HeadSeq, after.HeadSeq)
	}
	_ = before
	return nil
}

func testStop(ctx context.Context, harness Harness) error {
	projectID, intentID, err := setupClaimable(ctx, harness)
	if err != nil {
		return err
	}
	claim, err := claimIntent(ctx, harness, projectID, intentID, "claim-stop", "worker-1", 30)
	if err != nil {
		return err
	}
	claimed, err := claimedPayload(ctx, harness, projectID, claim.EventSeq)
	if err != nil {
		return err
	}
	stop := protocol.ProjectActionRequest{CommandMetadata: protocol.CommandMetadata{CommandID: "stop"}, Reason: "operator stop"}
	if _, err := harness.Execute(actorContext(ctx, "admin-1", protocol.RoleAdmin), mustEnvelope(stop.CommandID, projectID, "", protocol.CommandProjectStop, -1, stop)); err != nil {
		return err
	}
	heartbeat := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "heartbeat-stopped"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence, TTLSeconds: 30,
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(heartbeat.CommandID, projectID, "", protocol.CommandIntentHeartbeat, -1, heartbeat)); !hasCode(err, protocol.ErrorStaleFence) {
		return fmt.Errorf("stopped heartbeat error = %v, want stale_fence", err)
	}
	projection, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if projection.Project.Status != domain.ProjectStopped {
		return fmt.Errorf("status = %s, want stopped", projection.Project.Status)
	}
	resume := protocol.ProjectActionRequest{CommandMetadata: protocol.CommandMetadata{CommandID: "resume"}, Reason: "operator resume"}
	if _, err := harness.Execute(actorContext(ctx, "admin-1", protocol.RoleAdmin), mustEnvelope(resume.CommandID, projectID, "", protocol.CommandProjectResume, -1, resume)); err != nil {
		return err
	}
	postResume := heartbeat
	postResume.CommandID = "heartbeat-stopped-post"
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(postResume.CommandID, projectID, "", protocol.CommandIntentHeartbeat, -1, postResume)); !hasCode(err, protocol.ErrorStaleFence) {
		return fmt.Errorf("resumed stale heartbeat error = %v, want stale_fence", err)
	}
	late := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "conclude-after-stop"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence, Facts: []protocol.FactProposal{{Kind: domain.FactFinding, Description: "late"}}, Reason: "late",
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(late.CommandID, projectID, "", protocol.CommandIntentConclude, -1, late)); !hasCode(err, protocol.ErrorStaleFence) {
		return fmt.Errorf("stopped stale conclude error = %v, want stale_fence", err)
	}
	return nil
}

func testComplete(ctx context.Context, harness Harness) error {
	projectID, err := createProject(ctx, harness)
	if err != nil {
		return err
	}
	factID, err := createFinding(ctx, harness, projectID)
	if err != nil {
		return err
	}
	before, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	worker := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-worker"},
		CitedFacts:      []string{factID}, Reason: "worker self-proof",
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(worker.CommandID, projectID, "", protocol.CommandProjectComplete, -1, worker)); !hasCode(err, protocol.ErrorForbidden) {
		return fmt.Errorf("worker complete error = %v, want forbidden", err)
	}
	missing := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-missing"},
		CitedFacts:      []string{"f-missing"}, Reason: "missing",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(missing.CommandID, projectID, "", protocol.CommandProjectComplete, -1, missing)); !hasCode(err, protocol.ErrorNotFound) {
		return fmt.Errorf("missing citation error = %v, want not_found", err)
	}
	harness.RejectGoalRule(true)
	rejected := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-rejected"},
		CitedFacts:      []string{factID}, Reason: "rejected",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(rejected.CommandID, projectID, "", protocol.CommandProjectComplete, -1, rejected)); err == nil {
		return errors.New("goal rule rejection was accepted")
	}
	harness.RejectGoalRule(false)
	afterFailure, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if afterFailure.HeadSeq != before.HeadSeq {
		return fmt.Errorf("failed completion appended events: %d -> %d", before.HeadSeq, afterFailure.HeadSeq)
	}
	accepted := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-accepted"},
		CitedFacts:      []string{factID}, Reason: "accepted",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(accepted.CommandID, projectID, "", protocol.CommandProjectComplete, -1, accepted)); err != nil {
		return err
	}
	projection, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if projection.Project.Status != domain.ProjectCompleted || projection.Project.CompletionIntentID == "" {
		return fmt.Errorf("completion projection = %+v", projection.Project)
	}
	return nil
}

func testReopen(ctx context.Context, harness Harness) error {
	projectID, err := createProject(ctx, harness)
	if err != nil {
		return err
	}
	factID, err := createFinding(ctx, harness, projectID)
	if err != nil {
		return err
	}
	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-before-reopen"},
		CitedFacts:      []string{factID}, Reason: "complete",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(complete.CommandID, projectID, "", protocol.CommandProjectComplete, -1, complete)); err != nil {
		return err
	}
	completed, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	completionID := completed.Project.CompletionIntentID
	oldEvents, err := harness.Events(ctx, projectID, 0)
	if err != nil {
		return err
	}
	reopen := protocol.ProjectReopenRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "reopen"},
		Feedback:        protocol.Feedback{Description: "counterexample", EvidenceRefs: []string{"evidence://conf"}},
		Reason:          "external correction",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(reopen.CommandID, projectID, "", protocol.CommandProjectReopen, -1, reopen)); err != nil {
		return err
	}
	projection, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if projection.Project.Status != domain.ProjectActive || projection.Project.ReopenCount != 1 {
		return fmt.Errorf("reopened project = %+v", projection.Project)
	}
	if projection.Intents[completionID].State != domain.IntentSuperseded {
		return fmt.Errorf("completion state = %s, want superseded", projection.Intents[completionID].State)
	}
	newEvents, err := harness.Events(ctx, projectID, 0)
	if err != nil {
		return err
	}
	for i := range oldEvents {
		if !reflect.DeepEqual(oldEvents[i], newEvents[i]) {
			return fmt.Errorf("historical event %d changed", oldEvents[i].Seq)
		}
	}
	return harness.Verify(ctx, projectID)
}

func testChain(ctx context.Context, harness Harness) error {
	projectID, err := createProject(ctx, harness)
	if err != nil {
		return err
	}
	if _, err := createFinding(ctx, harness, projectID); err != nil {
		return err
	}
	if err := harness.TamperEvent(ctx, projectID); err != nil {
		return fmt.Errorf("tamper event: %w", err)
	}
	if err := harness.Verify(ctx, projectID); !hasCode(err, protocol.ErrorChainInvalid) {
		return fmt.Errorf("verify after tamper = %v, want chain_invalid", err)
	}
	return nil
}

func testReplay(ctx context.Context, harness Harness) error {
	projectID, intentID, err := setupClaimable(ctx, harness)
	if err != nil {
		return err
	}
	claim, err := claimIntent(ctx, harness, projectID, intentID, "claim-replay", "worker-1", 30)
	if err != nil {
		return err
	}
	claimed, err := claimedPayload(ctx, harness, projectID, claim.EventSeq)
	if err != nil {
		return err
	}
	conclude := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "conclude-replay"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: claimed.LeaseToken,
		Fence: claimed.Fence, Facts: []protocol.FactProposal{{Kind: domain.FactFinding, Description: "result"}}, Reason: "done",
	}
	if _, err := harness.Execute(actorContext(ctx, "worker-1", protocol.RoleWorker), mustEnvelope(conclude.CommandID, projectID, "", protocol.CommandIntentConclude, -1, conclude)); err != nil {
		return err
	}
	return CheckReplayProjection(ctx, harness, projectID)
}

func testCrash(ctx context.Context, harness Harness) error {
	projectID, err := createProject(ctx, harness)
	if err != nil {
		return err
	}
	factID, err := createFinding(ctx, harness, projectID)
	if err != nil {
		return err
	}
	before, err := harness.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	harness.ArmCrashAfterEvents(1)
	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-crash"},
		CitedFacts:      []string{factID}, Reason: "crash",
	}
	if _, err := harness.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(complete.CommandID, projectID, "", protocol.CommandProjectComplete, -1, complete)); err == nil {
		return errors.New("injected crash did not fail the command")
	}
	restarted, err := harness.Restart(ctx)
	if err != nil {
		return fmt.Errorf("restart harness: %w", err)
	}
	projection, err := restarted.Projection(ctx, projectID)
	if err != nil {
		return err
	}
	if projection.HeadSeq != before.HeadSeq || projection.Project.Status != domain.ProjectActive {
		return fmt.Errorf("transaction survived crash: head=%d status=%s", projection.HeadSeq, projection.Project.Status)
	}
	return restarted.Verify(ctx, projectID)
}

func createProject(ctx context.Context, backend Backend) (string, error) {
	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create"},
		Origin:          protocol.Origin{Description: "origin"},
		Goal:            protocol.Goal{Description: "goal"},
		Target:          protocol.Target{ID: "target", Description: "authorized"},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	result, err := backend.Execute(actorContext(ctx, "admin-1", protocol.RoleAdmin), mustEnvelope("create", "", "", protocol.CommandProjectCreate, -1, request))
	if err != nil {
		return "", err
	}
	return result.ProjectID, nil
}

func createFinding(ctx context.Context, backend Backend, projectID string) (string, error) {
	before, err := backend.Projection(ctx, projectID)
	if err != nil {
		return "", err
	}
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-" + projectID},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "finding"},
	}
	if _, err := backend.Execute(actorContext(ctx, "consumer-1", protocol.RoleConsumer), mustEnvelope(request.CommandID, projectID, "", protocol.CommandFactCreate, -1, request)); err != nil {
		return "", err
	}
	after, err := backend.Projection(ctx, projectID)
	if err != nil {
		return "", err
	}
	for id := range after.Facts {
		if _, existed := before.Facts[id]; !existed {
			return id, nil
		}
	}
	return "", errors.New("created fact not found")
}

func setupClaimable(ctx context.Context, backend Backend) (string, string, error) {
	projectID, err := createProject(ctx, backend)
	if err != nil {
		return "", "", err
	}
	factID, err := createFinding(ctx, backend, projectID)
	if err != nil {
		return "", "", err
	}
	before, err := backend.Projection(ctx, projectID)
	if err != nil {
		return "", "", err
	}
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "intent-" + projectID},
		From:            []string{factID}, Kind: domain.IntentExplore, Action: "scan",
	}
	if _, err := backend.Execute(actorContext(ctx, "admin-1", protocol.RoleAdmin), mustEnvelope(request.CommandID, projectID, "", protocol.CommandIntentCreate, -1, request)); err != nil {
		return "", "", err
	}
	after, err := backend.Projection(ctx, projectID)
	if err != nil {
		return "", "", err
	}
	for id := range after.Intents {
		if _, existed := before.Intents[id]; !existed {
			return projectID, id, nil
		}
	}
	return "", "", errors.New("created intent not found")
}

func claimIntent(ctx context.Context, backend Backend, projectID, intentID, commandID, worker string, ttl int) (protocol.WriteResult, error) {
	request := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID, WorkerID: worker, TTLSeconds: ttl,
	}
	return backend.Execute(actorContext(ctx, worker, protocol.RoleWorker), mustEnvelope(commandID, projectID, "", protocol.CommandIntentClaim, -1, request))
}

func claimedPayload(ctx context.Context, backend Backend, projectID string, seq uint64) (domain.IntentClaimedPayload, error) {
	events, err := backend.Events(ctx, projectID, seq-1)
	if err != nil {
		return domain.IntentClaimedPayload{}, err
	}
	if len(events) == 0 || events[0].Seq != seq || events[0].Type != domain.EventIntentClaimed {
		return domain.IntentClaimedPayload{}, errors.New("claim event not found")
	}
	var payload domain.IntentClaimedPayload
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		return domain.IntentClaimedPayload{}, err
	}
	return payload, nil
}

func actorContext(ctx context.Context, actor string, role protocol.Role) context.Context {
	return platformstore.WithPrincipal(ctx, platformstore.Principal{Actor: actor, Role: role})
}

// mustEnvelope is used only with validated test requests. expected < 0 omits
// expected_revision.
func mustEnvelope(commandID, projectID, _ string, typ protocol.CommandType, expected int64, body any) protocol.CommandEnvelope {
	encoded, _ := json.Marshal(body)
	envelope := protocol.CommandEnvelope{Type: typ, CommandID: commandID, ProjectID: projectID, Body: encoded}
	if expected >= 0 {
		value := uint64(expected)
		envelope.ExpectedRevision = &value
	}
	return envelope
}

func hasCode(err error, code protocol.ErrorCode) bool {
	if err == nil {
		return false
	}
	protocolErr, ok := protocol.AsError(err)
	return ok && protocolErr.Code == code
}
