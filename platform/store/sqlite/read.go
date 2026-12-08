package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
)

func eventsTx(ctx context.Context, tx *sql.Tx, projectID string, after uint64) ([]domain.Event, error) {
	return eventsQuery(ctx, tx, projectID, after)
}

func eventsQuery(ctx context.Context, db queryer, projectID string, after uint64) ([]domain.Event, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT project_id, seq, type, schema_version, at, command_id, actor, payload, prev_hash, hash
		 FROM project_events WHERE project_id = ? AND seq > ? ORDER BY seq ASC`,
		projectID, int64(after),
	)
	if err != nil {
		return nil, internalError("read project events: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	var events []domain.Event
	for rows.Next() {
		var event domain.Event
		var typ, at string
		var seq, schemaVersion int64
		var payload []byte
		if err := rows.Scan(&event.ProjectID, &seq, &typ, &schemaVersion, &at,
			&event.CommandID, &event.Actor, &payload, &event.PrevHash, &event.Hash); err != nil {
			return nil, internalError("scan project event: " + err.Error())
		}
		event.Seq = uint64(seq)
		event.Type = domain.EventType(typ)
		event.SchemaVersion = int(schemaVersion)
		event.Payload = append(json.RawMessage(nil), payload...)
		event.At, err = parseTime(at)
		if err != nil {
			return nil, chainError("event timestamp is malformed")
		}
		if err := event.Validate(); err != nil {
			return nil, chainError(err.Error())
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, internalError("iterate project events: " + err.Error())
	}
	if len(events) == 0 {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM projects WHERE id = ?`, projectID).Scan(&exists); err != nil {
			return nil, internalError("check project events: " + err.Error())
		}
		if exists == 0 {
			return nil, notFoundError("project not found")
		}
	}
	return events, nil
}

func (s *Store) loadOnlineProjection(ctx context.Context, db queryer, projectID string) (domain.Projection, error) {
	project, err := loadProject(ctx, db, projectID)
	if err != nil {
		return domain.Projection{}, err
	}
	projection := domain.NewProjection()
	projection.Project = project
	projection.HasProject = true
	if err := loadFacts(ctx, db, projectID, &projection); err != nil {
		return domain.Projection{}, err
	}
	if err := loadIntents(ctx, db, projectID, &projection); err != nil {
		return domain.Projection{}, err
	}
	if err := loadHints(ctx, db, projectID, &projection); err != nil {
		return domain.Projection{}, err
	}
	var headSeq int64
	var headHash string
	if err := db.QueryRowContext(ctx,
		`SELECT seq, hash FROM project_events WHERE project_id = ? ORDER BY seq DESC LIMIT 1`,
		projectID,
	).Scan(&headSeq, &headHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Projection{}, chainError("project event chain is empty")
		}
		return domain.Projection{}, internalError("read project head: " + err.Error())
	}
	projection.HeadSeq = uint64(headSeq)
	projection.HeadHash = headHash
	if projection.Project.Revision != projection.HeadSeq {
		return domain.Projection{}, chainError(fmt.Sprintf("project revision %d does not match event head %d", projection.Project.Revision, projection.HeadSeq))
	}
	if err := projection.Validate(); err != nil {
		return domain.Projection{}, chainError(err.Error())
	}
	return projection, nil
}

func loadProject(ctx context.Context, db queryer, projectID string) (domain.Project, error) {
	var project domain.Project
	var status, createdAt, updatedAt string
	var targetJSON []byte
	var revision, reopenCount int64
	err := db.QueryRowContext(ctx,
		`SELECT id, origin_fact_id, goal_fact_id, pack_id, pack_version, pack_digest,
		 target_json, status, completion_intent_id, revision, reopen_count, created_at, updated_at
		 FROM projects WHERE id = ?`, projectID,
	).Scan(
		&project.ID, &project.OriginFactID, &project.GoalFactID, &project.Pack.ID,
		&project.Pack.Version, &project.Pack.Digest, &targetJSON, &status,
		&project.CompletionIntentID, &revision, &reopenCount, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, notFoundError("project not found")
	}
	if err != nil {
		return domain.Project{}, internalError("read project projection: " + err.Error())
	}
	if err := json.Unmarshal(targetJSON, &project.Target); err != nil {
		return domain.Project{}, chainError("project target projection is invalid")
	}
	project.Status = domain.ProjectStatus(status)
	project.Revision = uint64(revision)
	project.ReopenCount = uint64(reopenCount)
	project.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return domain.Project{}, chainError("project created_at is malformed")
	}
	project.UpdatedAt, err = parseTime(updatedAt)
	if err != nil {
		return domain.Project{}, chainError("project updated_at is malformed")
	}
	scope, err := loadProjectScope(ctx, db, projectID)
	if err != nil {
		return domain.Project{}, err
	}
	project.Scope = scope
	return project, nil
}

func loadProjectScope(ctx context.Context, db queryer, projectID string) (*domain.ScopeManifest, error) {
	var payload []byte
	err := db.QueryRowContext(ctx,
		`SELECT payload FROM project_events WHERE project_id = ? AND seq = 1 AND type = ?`,
		projectID, string(domain.EventProjectCreated),
	).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, chainError("project genesis event is missing")
	}
	if err != nil {
		return nil, internalError("read project genesis: " + err.Error())
	}
	var created domain.ProjectCreatedPayload
	if err := json.Unmarshal(payload, &created); err != nil {
		return nil, chainError("project genesis payload is invalid")
	}
	if created.Project.ID != projectID {
		return nil, chainError("project genesis identity does not match projection")
	}
	return created.Project.Scope, nil
}

func loadFacts(ctx context.Context, db queryer, projectID string, projection *domain.Projection) error {
	rows, err := db.QueryContext(ctx,
		`SELECT id, project_id, kind, description, payload, evidence_refs_json, asserted_by, created_at
		 FROM facts WHERE project_id = ? ORDER BY created_at, id`, projectID,
	)
	if err != nil {
		return internalError("read facts projection: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var fact domain.Fact
		var kind, description, assertedBy, createdAt string
		var payload, evidence []byte
		if err := rows.Scan(&fact.ID, &fact.ProjectID, &kind, &description, &payload, &evidence, &assertedBy, &createdAt); err != nil {
			return internalError("scan fact projection: " + err.Error())
		}
		fact.Kind = domain.FactKind(kind)
		fact.Description = restoredText(description)
		if len(payload) > 0 {
			sealed, err := restoredJSON(payload)
			if err != nil {
				return chainError("fact payload is invalid")
			}
			fact.Payload = &sealed
		}
		if err := json.Unmarshal(evidence, &fact.EvidenceRefs); err != nil {
			return chainError("fact evidence refs are invalid")
		}
		fact.AssertedBy = assertedBy
		fact.CreatedAt, err = parseTime(createdAt)
		if err != nil {
			return chainError("fact timestamp is malformed")
		}
		projection.Facts[fact.ID] = fact
	}
	if err := rows.Err(); err != nil {
		return internalError("iterate facts projection: " + err.Error())
	}
	return nil
}

func loadIntents(ctx context.Context, db queryer, projectID string, projection *domain.Projection) error {
	rows, err := db.QueryContext(ctx,
		`SELECT id, project_id, to_kind, to_id, kind, action, priority, payload, state, creator,
		 claimed_by, lease_token, fence, heartbeat_at, expires_at, concluded_at, reason
		 FROM intents WHERE project_id = ? ORDER BY created_at, id`, projectID,
	)
	if err != nil {
		return internalError("read intents projection: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var intent domain.Intent
		var toKind, toID sql.NullString
		var kind, action, state, creator, claimedBy, leaseToken, reason string
		var payload []byte
		var priority, fence int64
		var heartbeatAt, expiresAt, concludedAt sql.NullString
		if err := rows.Scan(&intent.ID, &intent.ProjectID, &toKind, &toID, &kind, &action,
			&priority, &payload, &state, &creator, &claimedBy, &leaseToken, &fence,
			&heartbeatAt, &expiresAt, &concludedAt, &reason); err != nil {
			return internalError("scan intent projection: " + err.Error())
		}
		if toKind.Valid || toID.Valid {
			if !toKind.Valid || !toID.Valid {
				return chainError("intent target is incomplete")
			}
			intent.To = &domain.Reference{Kind: domain.ReferenceKind(toKind.String), ID: toID.String}
		}
		intent.Kind = domain.IntentKind(kind)
		intent.Action = action
		intent.Priority = int(priority)
		if len(payload) > 0 {
			sealed, err := restoredJSON(payload)
			if err != nil {
				return chainError("intent payload is invalid")
			}
			intent.Payload = &sealed
		}
		intent.State = domain.IntentState(state)
		intent.Creator = creator
		intent.ClaimedBy = claimedBy
		intent.LeaseToken = leaseToken
		intent.Fence = uint64(fence)
		if intent.HeartbeatAt, err = restoredTime(heartbeatAt); err != nil {
			return chainError("intent heartbeat timestamp is malformed")
		}
		if intent.ExpiresAt, err = restoredTime(expiresAt); err != nil {
			return chainError("intent expiry timestamp is malformed")
		}
		if intent.ConcludedAt, err = restoredTime(concludedAt); err != nil {
			return chainError("intent conclusion timestamp is malformed")
		}
		if reason != "" {
			restored := restoredText(reason)
			intent.Reason = &restored
		}
		projection.Intents[intent.ID] = intent
	}
	if err := rows.Err(); err != nil {
		return internalError("iterate intents projection: " + err.Error())
	}
	if err := rows.Close(); err != nil {
		return internalError("close intents projection: " + err.Error())
	}
	if err := loadIntentRefs(ctx, db, projectID, projection); err != nil {
		return err
	}
	return loadIntentConclusionFacts(ctx, db, projectID, projection)
}

func loadIntentRefs(ctx context.Context, db queryer, projectID string, projection *domain.Projection) error {
	rows, err := db.QueryContext(ctx,
		`SELECT intent_id, source_kind, source_id FROM intent_from
		 WHERE project_id = ? ORDER BY intent_id, ordinal`, projectID)
	if err != nil {
		return internalError("read intent sources: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var intentID, kind, id string
		if err := rows.Scan(&intentID, &kind, &id); err != nil {
			return internalError("scan intent source: " + err.Error())
		}
		intent, ok := projection.Intents[intentID]
		if !ok {
			return chainError("intent source references missing intent")
		}
		intent.From = append(intent.From, domain.Reference{Kind: domain.ReferenceKind(kind), ID: id})
		projection.Intents[intentID] = intent
	}
	if err := rows.Err(); err != nil {
		return internalError("iterate intent sources: " + err.Error())
	}
	return nil
}

func loadIntentConclusionFacts(ctx context.Context, db queryer, projectID string, projection *domain.Projection) error {
	rows, err := db.QueryContext(ctx,
		`SELECT intent_id, fact_id FROM intent_conclusion_facts
		 WHERE project_id = ? ORDER BY intent_id, ordinal`, projectID)
	if err != nil {
		return internalError("read intent conclusion facts: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var intentID, factID string
		if err := rows.Scan(&intentID, &factID); err != nil {
			return internalError("scan intent conclusion fact: " + err.Error())
		}
		intent, ok := projection.Intents[intentID]
		if !ok {
			return chainError("conclusion fact references missing intent")
		}
		intent.ConclusionFactIDs = append(intent.ConclusionFactIDs, factID)
		projection.Intents[intentID] = intent
	}
	if err := rows.Err(); err != nil {
		return internalError("iterate intent conclusion facts: " + err.Error())
	}
	return nil
}

func loadHints(ctx context.Context, db queryer, projectID string, projection *domain.Projection) error {
	rows, err := db.QueryContext(ctx,
		`SELECT id, project_id, author, body, state, created_at, withdrawn_at, reason
		 FROM hints WHERE project_id = ? ORDER BY created_at, id`, projectID,
	)
	if err != nil {
		return internalError("read hints projection: " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hint domain.Hint
		var author, body, state, createdAt, reason string
		var withdrawnAt sql.NullString
		if err := rows.Scan(&hint.ID, &hint.ProjectID, &author, &body, &state, &createdAt, &withdrawnAt, &reason); err != nil {
			return internalError("scan hint projection: " + err.Error())
		}
		hint.Author = author
		hint.Body = restoredText(body)
		hint.State = domain.HintState(state)
		hint.CreatedAt, err = parseTime(createdAt)
		if err != nil {
			return chainError("hint timestamp is malformed")
		}
		if hint.WithdrawnAt, err = restoredTime(withdrawnAt); err != nil {
			return chainError("hint withdrawal timestamp is malformed")
		}
		if reason != "" {
			restored := restoredText(reason)
			hint.Reason = &restored
		}
		projection.Hints[hint.ID] = hint
	}
	if err := rows.Err(); err != nil {
		return internalError("iterate hints projection: " + err.Error())
	}
	return nil
}

func restoredText(value string) domain.SealedText {
	data, _ := json.Marshal(value)
	var result domain.SealedText
	_ = json.Unmarshal(data, &result)
	return result
}

func restoredJSON(value []byte) (domain.SealedJSON, error) {
	var result domain.SealedJSON
	if err := json.Unmarshal(value, &result); err != nil {
		return domain.SealedJSON{}, err
	}
	return result, nil
}

func restoredTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid || value.String == "" {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
