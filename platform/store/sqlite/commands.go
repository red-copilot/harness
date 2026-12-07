package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

type execution struct {
	store      *Store
	ctx        context.Context
	tx         *sql.Tx
	projectID  string
	commandID  string
	actor      string
	projection domain.Projection
	eventCount int
}

func (s *Store) createProject(ctx context.Context, tx *sql.Tx, envelope protocol.CommandEnvelope, request *protocol.ProjectCreateRequest, principal platformstore.Principal, now time.Time) (protocol.WriteResult, error) {
	if envelope.ProjectID != "" {
		return protocol.WriteResult{}, invalidError("projects.create must not carry project_id")
	}
	if envelope.ExpectedRevision != nil {
		return protocol.WriteResult{}, staleRevisionError(0)
	}
	pack, err := domain.NewPackRef(request.Pack.ID, request.Pack.Version)
	if err != nil {
		return protocol.WriteResult{}, invalidError(err.Error())
	}
	if s.packs != nil {
		if err := s.packs.ResolvePack(pack); err != nil {
			return protocol.WriteResult{}, invalidError(fmt.Sprintf("resolve project pack %s@%s: %v", pack.ID, pack.Version, err))
		}
	}
	target, err := s.sealTarget(request.Target)
	if err != nil {
		return protocol.WriteResult{}, invalidError(err.Error())
	}
	// Project IDs are server-authored; the target ID is an authorization
	// identity, not a Project primary key.
	projectID := s.newID("p")
	originID := s.newID("f")
	goalID := s.newID("f")
	origin := domain.Fact{
		ID: originID, ProjectID: projectID, Kind: domain.FactOrigin,
		Description: domain.SealText(s.redactor, request.Origin.Description),
		AssertedBy:  principal.Actor, CreatedAt: now,
	}
	goal := domain.Fact{
		ID: goalID, ProjectID: projectID, Kind: domain.FactGoal,
		Description: domain.SealText(s.redactor, request.Goal.Description),
		AssertedBy:  principal.Actor, CreatedAt: now,
	}
	project := domain.Project{
		ID: projectID, OriginFactID: originID, GoalFactID: goalID, Pack: pack,
		Target: target, Status: domain.ProjectActive, Revision: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := project.Validate(); err != nil {
		return protocol.WriteResult{}, invalidError(err.Error())
	}
	exec := &execution{
		store: s, ctx: ctx, tx: tx, projectID: projectID,
		commandID: envelope.CommandID, actor: principal.Actor,
		projection: domain.NewProjection(),
	}
	if _, err := exec.appendGenesis(now, domain.ProjectCreatedPayload{Project: project, OriginFact: origin, GoalFact: goal}); err != nil {
		return protocol.WriteResult{}, err
	}
	return protocol.WriteResult{ProjectID: projectID, EventSeq: 1, Revision: 1}, nil
}

func (s *Store) registerWorker(ctx context.Context, tx *sql.Tx, envelope protocol.CommandEnvelope, request *protocol.WorkerRegisterRequest, principal platformstore.Principal, now time.Time) (protocol.WriteResult, error) {
	workerID := strings.TrimSpace(request.WorkerID)
	if workerID == "" && principal.Role == protocol.RoleWorker {
		workerID = principal.Actor
	}
	if workerID == "" {
		workerID = s.newID("w")
	}
	if principal.Role == protocol.RoleWorker && workerID != principal.Actor {
		return protocol.WriteResult{}, forbiddenError("worker may only register its authenticated identity")
	}
	kind := s.redactor.Redact(request.Kind)
	capabilities := make([]string, len(request.Capabilities))
	for i, capability := range request.Capabilities {
		capabilities[i] = s.redactor.Redact(capability)
	}
	if envelope.ProjectID == "" {
		if err := upsertWorker(ctx, tx, workerID, kind, capabilities, now); err != nil {
			return protocol.WriteResult{}, err
		}
		return protocol.WriteResult{ProjectID: "server", EventSeq: 1, Revision: 1}, nil
	}
	projection, _, err := s.loadReplay(ctx, tx, envelope.ProjectID)
	if err != nil {
		return protocol.WriteResult{}, err
	}
	if err := checkExpectedRevision(envelope.ExpectedRevision, projection.HeadSeq); err != nil {
		return protocol.WriteResult{}, err
	}
	exec := &execution{
		store: s, ctx: ctx, tx: tx, projectID: envelope.ProjectID,
		commandID: envelope.CommandID, actor: principal.Actor, projection: projection,
	}
	if _, err := exec.appendEvent(domain.EventWorkerRegistered, now, domain.WorkerRegisteredPayload{
		WorkerID: workerID, Kind: kind, Capabilities: append([]string(nil), capabilities...),
	}); err != nil {
		return protocol.WriteResult{}, err
	}
	if err := upsertWorker(ctx, tx, workerID, kind, capabilities, now); err != nil {
		return protocol.WriteResult{}, err
	}
	return protocol.WriteResult{ProjectID: envelope.ProjectID, EventSeq: projection.HeadSeq, Revision: projection.HeadSeq}, nil
}

func (e *execution) projectAction(typ protocol.CommandType, request *protocol.ProjectActionRequest, now time.Time) error {
	reason := domain.SealText(e.store.redactor, request.Reason)
	switch typ {
	case protocol.CommandProjectStop:
		if e.projection.Project.Status != domain.ProjectActive && e.projection.Project.Status != domain.ProjectCompleted {
			return conflictError("project can only be stopped from active or completed", e.projection.HeadSeq)
		}
		_, err := e.appendEvent(domain.EventProjectStopped, now, domain.ProjectStatusPayload{Reason: reason, At: now})
		return err
	case protocol.CommandProjectResume:
		if e.projection.Project.Status != domain.ProjectStopped {
			return conflictError("only a stopped project can be resumed", e.projection.HeadSeq)
		}
		_, err := e.appendEvent(domain.EventProjectResumed, now, domain.ProjectStatusPayload{Reason: reason, At: now})
		return err
	default:
		return internalError("unknown project action")
	}
}

func (e *execution) stagnate(request *protocol.ProjectStagnateRequest, principal platformstore.Principal, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectActive {
		return conflictError("project is not active", e.projection.HeadSeq)
	}
	for _, id := range sortedIntentIDs(e.projection) {
		intent := e.projection.Intents[id]
		if intent.State == domain.IntentOpen || intent.State == domain.IntentClaimed {
			return conflictError("project still has open or claimed work", e.projection.HeadSeq)
		}
	}
	from := make([]domain.Reference, 0, len(request.From))
	for _, id := range request.From {
		if _, ok := e.projection.Facts[id]; !ok {
			return notFoundError("reason Intent source fact not found: " + id)
		}
		from = append(from, domain.Reference{Kind: domain.ReferenceFact, ID: id})
	}
	if _, err := e.appendEvent(domain.EventProjectStagnated, now, domain.ProjectStatusPayload{
		Reason: domain.SealText(e.store.redactor, request.Reason), At: now,
	}); err != nil {
		return err
	}
	intent := domain.Intent{
		ID: e.store.newID("i"), ProjectID: e.projectID, From: from,
		Kind: domain.IntentReason, Action: e.store.redactor.Redact(request.Action),
		State: domain.IntentOpen, Creator: principal.Actor,
	}
	_, err := e.appendEvent(domain.EventIntentCreated, now, domain.IntentCreatedPayload{Intent: intent})
	return err
}

func (e *execution) complete(request *protocol.ProjectCompleteRequest, principal platformstore.Principal, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectActive {
		return conflictError("project is not active", e.projection.HeadSeq)
	}
	// Only a non-worker consumer judgement is accepted. protocol.Allows already
	// excludes workers; this redundant check keeps the completion path explicit.
	if principal.Role != protocol.RoleConsumer && principal.Role != protocol.RoleAdmin {
		return forbiddenError("projects.complete requires consumer role")
	}
	citedFacts := make([]domain.Fact, 0, len(request.CitedFacts))
	from := make([]domain.Reference, 0, len(request.CitedFacts))
	for _, id := range request.CitedFacts {
		fact, ok := e.projection.Facts[id]
		if !ok {
			return notFoundError("cited fact not found: " + id)
		}
		citedFacts = append(citedFacts, fact)
		from = append(from, domain.Reference{Kind: domain.ReferenceFact, ID: id})
	}
	if err := e.store.goalRule.Accept(e.projection, citedFacts); err != nil {
		return invalidError("goal rule rejected completion: " + err.Error())
	}
	reason := domain.SealText(e.store.redactor, request.Reason)
	intentID := e.store.newID("i")
	intent := domain.Intent{
		ID: intentID, ProjectID: e.projectID, From: from,
		To:   &domain.Reference{Kind: domain.ReferenceFact, ID: e.projection.Project.GoalFactID},
		Kind: domain.IntentComplete, Action: "complete", State: domain.IntentOpen,
		Creator: principal.Actor, Fence: 0,
	}
	if _, err := e.appendEvent(domain.EventIntentCreated, now, domain.IntentCreatedPayload{Intent: intent}); err != nil {
		return err
	}
	leaseToken := e.store.newID("lease")
	fence := e.projection.Intents[intentID].Fence + 1
	expiresAt := now.Add(time.Second)
	if _, err := e.appendEvent(domain.EventIntentClaimed, now, domain.IntentClaimedPayload{
		IntentID: intentID, WorkerID: principal.Actor, LeaseToken: leaseToken,
		Fence: fence, ClaimedAt: now, ExpiresAt: expiresAt,
	}); err != nil {
		return err
	}
	conclusion := domain.Fact{
		ID: e.store.newID("f"), ProjectID: e.projectID, Kind: domain.FactKind("completion"),
		Description: domain.SealText(e.store.redactor, "consumer completion accepted"),
		AssertedBy:  principal.Actor, CreatedAt: now,
	}
	if _, err := e.appendEvent(domain.EventIntentConcluded, now, domain.IntentConcludedPayload{
		IntentID: intentID, WorkerID: principal.Actor, LeaseToken: leaseToken,
		Fence: fence, ConclusionFacts: []domain.Fact{conclusion}, Reason: reason, At: now,
	}); err != nil {
		return err
	}
	_, err := e.appendEvent(domain.EventProjectCompleted, now, domain.ProjectCompletedPayload{
		CompletionIntentID: intentID, CitedFactIDs: append([]string(nil), request.CitedFacts...),
		Reason: reason, At: now,
	})
	return err
}

func (e *execution) reopen(request *protocol.ProjectReopenRequest, principal platformstore.Principal, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectCompleted {
		return conflictError("only a completed project can be reopened", e.projection.HeadSeq)
	}
	if principal.Role != protocol.RoleConsumer && principal.Role != protocol.RoleAdmin {
		return forbiddenError("projects.reopen requires consumer or admin role")
	}
	reason := domain.SealText(e.store.redactor, request.Reason)
	feedbackFact := domain.Fact{
		ID: e.store.newID("f"), ProjectID: e.projectID, Kind: domain.FactExternalFeedback,
		Description:  domain.SealText(e.store.redactor, request.Feedback.Description),
		EvidenceRefs: e.redactStrings(request.Feedback.EvidenceRefs),
		AssertedBy:   principal.Actor, CreatedAt: now,
	}
	if _, err := e.appendEvent(domain.EventFactCreated, now, domain.FactCreatedPayload{Fact: feedbackFact}); err != nil {
		return err
	}
	completionID := e.projection.Project.CompletionIntentID
	if strings.TrimSpace(completionID) == "" {
		return conflictError("project has no completion intent", e.projection.HeadSeq)
	}
	correctionID := e.store.newID("i")
	correction := domain.Intent{
		ID: correctionID, ProjectID: e.projectID,
		From: []domain.Reference{
			{Kind: domain.ReferenceFact, ID: feedbackFact.ID},
			{Kind: domain.ReferenceIntent, ID: completionID},
		},
		Kind: domain.IntentCorrection, Action: "correct", State: domain.IntentOpen,
		Creator: principal.Actor,
	}
	if _, err := e.appendEvent(domain.EventIntentCreated, now, domain.IntentCreatedPayload{Intent: correction}); err != nil {
		return err
	}
	_, err := e.appendEvent(domain.EventProjectReopened, now, domain.ProjectReopenedPayload{
		FeedbackFactID: feedbackFact.ID, SupersededCompletionIntentID: completionID,
		CorrectionIntentID: correctionID, Reason: reason, At: now,
	})
	return err
}

func (e *execution) createFact(request *protocol.FactCreateRequest, principal platformstore.Principal, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectActive &&
		!(e.projection.Project.Status == domain.ProjectCompleted && request.Kind == domain.FactExternalFeedback) {
		return conflictError("facts.create requires an active project", e.projection.HeadSeq)
	}
	payload, err := e.sealOptionalJSON(request.Payload)
	if err != nil {
		return invalidError(err.Error())
	}
	fact := domain.Fact{
		ID: e.store.newID("f"), ProjectID: e.projectID, Kind: request.Kind,
		Description: domain.SealText(e.store.redactor, request.Description), Payload: payload,
		EvidenceRefs: e.redactStrings(request.EvidenceRefs), AssertedBy: principal.Actor, CreatedAt: now,
	}
	_, err = e.appendEvent(domain.EventFactCreated, now, domain.FactCreatedPayload{Fact: fact})
	return err
}

func (e *execution) createHint(request *protocol.HintCreateRequest, principal platformstore.Principal, now time.Time) error {
	hint := domain.Hint{
		ID: e.store.newID("h"), ProjectID: e.projectID, Author: principal.Actor,
		Body: domain.SealText(e.store.redactor, request.Body), State: domain.HintActive, CreatedAt: now,
	}
	_, err := e.appendEvent(domain.EventHintCreated, now, domain.HintCreatedPayload{Hint: hint})
	return err
}

func (e *execution) createIntent(request *protocol.IntentCreateRequest, principal platformstore.Principal, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectActive {
		return conflictError("intents.create requires an active project", e.projection.HeadSeq)
	}
	if request.Kind == domain.IntentComplete || request.Kind == domain.IntentCorrection {
		return invalidError("complete and correction intents are server-authored commands")
	}
	from := make([]domain.Reference, 0, len(request.From))
	for _, id := range request.From {
		if _, ok := e.projection.Facts[id]; !ok {
			return notFoundError("intent source fact not found: " + id)
		}
		from = append(from, domain.Reference{Kind: domain.ReferenceFact, ID: id})
	}
	payload, err := e.sealOptionalJSON(request.Payload)
	if err != nil {
		return invalidError(err.Error())
	}
	priority := 0
	if request.Priority != nil {
		priority = *request.Priority
	}
	intent := domain.Intent{
		ID: e.store.newID("i"), ProjectID: e.projectID, From: from,
		Kind: request.Kind, Action: e.store.redactor.Redact(request.Action), Priority: priority,
		Payload: payload, State: domain.IntentOpen, Creator: principal.Actor,
	}
	_, err = e.appendEvent(domain.EventIntentCreated, now, domain.IntentCreatedPayload{Intent: intent})
	return err
}

func (e *execution) claim(request *protocol.IntentClaimRequest, now time.Time) error {
	if e.projection.Project.Status != domain.ProjectActive {
		return conflictError("project is not active", e.projection.HeadSeq)
	}
	if err := e.authorizeWorker(request.WorkerID); err != nil {
		return err
	}
	intent, ok := e.projection.Intents[request.IntentID]
	if !ok {
		return notFoundError("intent not found")
	}
	if intent.State != domain.IntentOpen {
		return conflictError(fmt.Sprintf("intent is %s, not open", intent.State), e.projection.HeadSeq)
	}
	fence := intent.Fence + 1
	if fence == 0 {
		return internalError("intent fence overflow")
	}
	token := e.store.newID("lease")
	expires := now.Add(time.Duration(request.TTLSeconds) * time.Second)
	if _, err := e.appendEvent(domain.EventIntentClaimed, now, domain.IntentClaimedPayload{
		IntentID: intent.ID, WorkerID: request.WorkerID, LeaseToken: token,
		Fence: fence, ClaimedAt: now, ExpiresAt: expires,
	}); err != nil {
		return err
	}
	return nil
}

func (e *execution) heartbeat(request *protocol.IntentHeartbeatRequest, now time.Time) error {
	if err := e.authorizeWorker(request.WorkerID); err != nil {
		return err
	}
	if e.projection.Project.Status != domain.ProjectActive {
		return staleFenceError(e.projection.HeadSeq)
	}
	intent, ok := e.projection.Intents[request.IntentID]
	if !ok {
		return notFoundError("intent not found")
	}
	if intent.State != domain.IntentClaimed || intent.ClaimedBy != request.WorkerID ||
		intent.LeaseToken != request.LeaseToken || intent.Fence != request.Fence {
		return staleFenceError(e.projection.HeadSeq)
	}
	expires := now.Add(time.Duration(request.TTLSeconds) * time.Second)
	_, err := e.appendEvent(domain.EventIntentClaimed, now, domain.IntentClaimedPayload{
		IntentID: intent.ID, WorkerID: request.WorkerID, LeaseToken: request.LeaseToken,
		Fence: request.Fence, ClaimedAt: now, ExpiresAt: expires,
	})
	return err
}

func (e *execution) release(request *protocol.IntentReleaseRequest, now time.Time) error {
	if request.WorkerID != "" {
		if err := e.authorizeWorker(request.WorkerID); err != nil {
			return err
		}
	}
	if e.projection.Project.Status != domain.ProjectActive {
		return conflictError("project is not active", e.projection.HeadSeq)
	}
	intent, ok := e.projection.Intents[request.IntentID]
	if !ok {
		return notFoundError("intent not found")
	}
	if request.Target == domain.IntentOpen {
		if intent.State != domain.IntentClaimed || intent.ClaimedBy != request.WorkerID ||
			intent.LeaseToken != request.LeaseToken || intent.Fence != request.Fence {
			return staleFenceError(e.projection.HeadSeq)
		}
	} else if request.Target == domain.IntentReleased {
		if intent.State == domain.IntentClaimed &&
			(intent.ClaimedBy != request.WorkerID || intent.LeaseToken != request.LeaseToken || intent.Fence != request.Fence) {
			return staleFenceError(e.projection.HeadSeq)
		}
		if intent.State != domain.IntentOpen && intent.State != domain.IntentClaimed {
			return conflictError(fmt.Sprintf("intent is %s and cannot be released", intent.State), e.projection.HeadSeq)
		}
	}
	_, err := e.appendEvent(domain.EventIntentReleased, now, domain.IntentReleasedPayload{
		IntentID: request.IntentID, Target: request.Target, WorkerID: request.WorkerID,
		LeaseToken: request.LeaseToken, Fence: request.Fence,
		Reason: domain.SealText(e.store.redactor, request.Reason), At: now,
	})
	return err
}

func (e *execution) conclude(request *protocol.IntentConcludeRequest, now time.Time) error {
	if err := e.authorizeWorker(request.WorkerID); err != nil {
		return err
	}
	if e.projection.Project.Status != domain.ProjectActive {
		return staleFenceError(e.projection.HeadSeq)
	}
	intent, ok := e.projection.Intents[request.IntentID]
	if !ok {
		return notFoundError("intent not found")
	}
	if intent.State != domain.IntentClaimed || intent.ClaimedBy != request.WorkerID ||
		intent.LeaseToken != request.LeaseToken || intent.Fence != request.Fence {
		return staleFenceError(e.projection.HeadSeq)
	}
	principal, _ := platformstore.PrincipalFromContext(e.ctx)
	facts := make([]domain.Fact, 0, len(request.Facts))
	for _, proposal := range request.Facts {
		payload, err := e.sealOptionalJSON(proposal.Payload)
		if err != nil {
			return invalidError(err.Error())
		}
		assertedBy := principal.Actor
		if strings.TrimSpace(assertedBy) == "" {
			assertedBy = request.WorkerID
		}
		facts = append(facts, domain.Fact{
			ID: e.store.newID("f"), ProjectID: e.projectID, Kind: proposal.Kind,
			Description: domain.SealText(e.store.redactor, proposal.Description), Payload: payload,
			EvidenceRefs: e.redactStrings(proposal.EvidenceRefs), AssertedBy: assertedBy, CreatedAt: now,
		})
	}
	_, err := e.appendEvent(domain.EventIntentConcluded, now, domain.IntentConcludedPayload{
		IntentID: request.IntentID, WorkerID: request.WorkerID, LeaseToken: request.LeaseToken,
		Fence: request.Fence, ConclusionFacts: facts,
		Reason: domain.SealText(e.store.redactor, request.Reason), At: now,
	})
	return err
}

func (e *execution) authorizeWorker(workerID string) error {
	principal, ok := platformstore.PrincipalFromContext(e.ctx)
	if !ok {
		return forbiddenError("authenticated principal is required")
	}
	if principal.Role == protocol.RoleWorker && principal.Actor != workerID {
		return forbiddenError("worker_id must match the authenticated worker")
	}
	return nil
}

func (e *execution) reapExpired(now time.Time, reason string) (int, error) {
	if e.projection.Project.Status != domain.ProjectActive {
		return 0, nil
	}
	sealedReason := domain.SealText(e.store.redactor, reason)
	count := 0
	for _, id := range sortedIntentIDs(e.projection) {
		intent := e.projection.Intents[id]
		if intent.State != domain.IntentClaimed || intent.ExpiresAt == nil || intent.ExpiresAt.After(now) {
			continue
		}
		if _, err := e.appendEvent(domain.EventIntentReleased, now, domain.IntentReleasedPayload{
			IntentID: intent.ID, Target: domain.IntentOpen, WorkerID: intent.ClaimedBy,
			LeaseToken: intent.LeaseToken, Fence: intent.Fence, Reason: sealedReason, At: now,
		}); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func (e *execution) requeueClaims(now time.Time, reason string) (int, error) {
	if e.projection.Project.Status != domain.ProjectActive {
		return 0, nil
	}
	sealedReason := domain.SealText(e.store.redactor, reason)
	count := 0
	for _, id := range sortedIntentIDs(e.projection) {
		intent := e.projection.Intents[id]
		if intent.State != domain.IntentClaimed {
			continue
		}
		if _, err := e.appendEvent(domain.EventIntentReleased, now, domain.IntentReleasedPayload{
			IntentID: intent.ID, Target: domain.IntentOpen, WorkerID: intent.ClaimedBy,
			LeaseToken: intent.LeaseToken, Fence: intent.Fence, Reason: sealedReason, At: now,
		}); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func (e *execution) appendGenesis(now time.Time, payload domain.ProjectCreatedPayload) (domain.Event, error) {
	if e.projection.HasProject {
		return domain.Event{}, conflictError("project already exists", e.projection.HeadSeq)
	}
	event, err := domain.NewEvent(e.projectID, 1, domain.EventProjectCreated, now, e.commandID, e.actor, payload, payload.Project.Pack.Digest)
	if err != nil {
		return domain.Event{}, internalError("build genesis event: " + err.Error())
	}
	if err := e.projection.Apply(event); err != nil {
		return domain.Event{}, conflictError("apply project.created: "+err.Error(), 0)
	}
	if err := persistEvent(e.ctx, e.tx, event, e.projection, now); err != nil {
		return domain.Event{}, err
	}
	if err := insertEventRow(e.ctx, e.tx, event); err != nil {
		return domain.Event{}, err
	}
	e.eventCount++
	if e.store.afterEvent != nil {
		if err := e.store.afterEvent(event); err != nil {
			return domain.Event{}, err
		}
	}
	return event, nil
}

func (e *execution) appendEvent(typ domain.EventType, at time.Time, payload any) (domain.Event, error) {
	if !e.projection.HasProject {
		return domain.Event{}, internalError("cannot append to uninitialized project")
	}
	seq := e.projection.HeadSeq + 1
	event, err := domain.NewEvent(e.projectID, seq, typ, at, e.commandID, e.actor, payload, e.projection.HeadHash)
	if err != nil {
		return domain.Event{}, internalError("build event: " + err.Error())
	}
	if err := e.projection.Apply(event); err != nil {
		return domain.Event{}, conflictError(fmt.Sprintf("apply %s: %v", typ, err), e.projection.HeadSeq)
	}
	if err := insertEventRow(e.ctx, e.tx, event); err != nil {
		return domain.Event{}, err
	}
	if err := persistEvent(e.ctx, e.tx, event, e.projection, at); err != nil {
		return domain.Event{}, err
	}
	e.eventCount++
	if e.store.afterEvent != nil {
		if err := e.store.afterEvent(event); err != nil {
			return domain.Event{}, err
		}
	}
	return event, nil
}

func insertEventRow(ctx context.Context, tx *sql.Tx, event domain.Event) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO project_events(project_id, seq, type, schema_version, at, command_id, actor, payload, prev_hash, hash)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ProjectID, int64(event.Seq), string(event.Type), event.SchemaVersion,
		formatTime(event.At), event.CommandID, event.Actor, []byte(event.Payload),
		event.PrevHash, event.Hash,
	)
	if err != nil {
		return internalError("append project event: " + err.Error())
	}
	return nil
}

func upsertWorker(ctx context.Context, tx *sql.Tx, workerID, kind string, capabilities []string, now time.Time) error {
	encoded, err := json.Marshal(capabilities)
	if err != nil {
		return internalError("encode worker capabilities: " + err.Error())
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO workers(id, kind, capabilities_json, last_seen, status, updated_at)
		 VALUES (?, ?, ?, ?, 'active', ?)
		 ON CONFLICT(id) DO UPDATE SET kind = excluded.kind,
		 capabilities_json = excluded.capabilities_json, last_seen = excluded.last_seen,
		 status = 'active', updated_at = excluded.updated_at`,
		workerID, kind, encoded, formatTime(now), formatTime(now),
	)
	if err != nil {
		return internalError("register worker: " + err.Error())
	}
	return nil
}

func (s *Store) sealTarget(target protocol.Target) (domain.Target, error) {
	result := domain.Target{
		ID:          strings.TrimSpace(target.ID),
		Description: domain.SealText(s.redactor, target.Description),
	}
	if len(target.Metadata) > 0 {
		metadata, err := domain.SealJSON(s.redactor, target.Metadata)
		if err != nil {
			return domain.Target{}, fmt.Errorf("seal target metadata: %w", err)
		}
		result.Metadata = &metadata
	}
	if err := result.Validate(); err != nil {
		return domain.Target{}, err
	}
	return result, nil
}

func (e *execution) sealOptionalJSON(value json.RawMessage) (*domain.SealedJSON, error) {
	if len(value) == 0 {
		return nil, nil
	}
	sealed, err := domain.SealJSON(e.store.redactor, value)
	if err != nil {
		return nil, fmt.Errorf("seal json payload: %w", err)
	}
	return &sealed, nil
}

func (e *execution) redactStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = e.store.redactor.Redact(value)
	}
	return out
}
