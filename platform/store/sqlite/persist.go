package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
)

func persistEvent(ctx context.Context, tx *sql.Tx, event domain.Event, projection domain.Projection, at time.Time) error {
	switch event.Type {
	case domain.EventProjectCreated:
		var payload domain.ProjectCreatedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode project.created projection: " + err.Error())
		}
		if err := insertProjectRow(ctx, tx, payload.Project); err != nil {
			return err
		}
		if err := insertFactRow(ctx, tx, payload.OriginFact); err != nil {
			return err
		}
		return insertFactRow(ctx, tx, payload.GoalFact)
	case domain.EventFactCreated:
		var payload domain.FactCreatedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode fact.created projection: " + err.Error())
		}
		if err := insertFactRow(ctx, tx, payload.Fact); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventIntentCreated:
		var payload domain.IntentCreatedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode intent.created projection: " + err.Error())
		}
		if err := insertIntentRow(ctx, tx, payload.Intent, at); err != nil {
			return err
		}
		for ordinal, ref := range payload.Intent.From {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO intent_from(project_id, intent_id, ordinal, source_kind, source_id)
				 VALUES (?, ?, ?, ?, ?)`,
				payload.Intent.ProjectID, payload.Intent.ID, ordinal, string(ref.Kind), ref.ID,
			); err != nil {
				return internalError("insert intent source: " + err.Error())
			}
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventIntentClaimed:
		var payload domain.IntentClaimedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode intent.claimed projection: " + err.Error())
		}
		intent, ok := projection.Intents[payload.IntentID]
		if !ok {
			return internalError("claimed intent missing from projection")
		}
		if err := updateIntentRow(ctx, tx, intent, at); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventIntentReleased:
		var payload domain.IntentReleasedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode intent.released projection: " + err.Error())
		}
		intent, ok := projection.Intents[payload.IntentID]
		if !ok {
			return internalError("released intent missing from projection")
		}
		if err := updateIntentRow(ctx, tx, intent, at); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventIntentConcluded:
		var payload domain.IntentConcludedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode intent.concluded projection: " + err.Error())
		}
		for _, fact := range payload.ConclusionFacts {
			if err := insertFactRow(ctx, tx, fact); err != nil {
				return err
			}
		}
		intent, ok := projection.Intents[payload.IntentID]
		if !ok {
			return internalError("concluded intent missing from projection")
		}
		if err := updateIntentRow(ctx, tx, intent, at); err != nil {
			return err
		}
		for ordinal, factID := range intent.ConclusionFactIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO intent_conclusion_facts(project_id, intent_id, fact_id, ordinal)
				 VALUES (?, ?, ?, ?)`, intent.ProjectID, intent.ID, factID, ordinal,
			); err != nil {
				return internalError("insert intent conclusion fact: " + err.Error())
			}
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventIntentSuperseded:
		var payload domain.IntentSupersededPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode intent.superseded projection: " + err.Error())
		}
		intent, ok := projection.Intents[payload.IntentID]
		if !ok {
			return internalError("superseded intent missing from projection")
		}
		if err := updateIntentRow(ctx, tx, intent, at); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventProjectCompleted:
		return updateProjectRow(ctx, tx, projection.Project)
	case domain.EventProjectReopened:
		if err := updateProjectRow(ctx, tx, projection.Project); err != nil {
			return err
		}
		var payload domain.ProjectReopenedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode project.reopened projection: " + err.Error())
		}
		intent, ok := projection.Intents[payload.SupersededCompletionIntentID]
		if !ok {
			return internalError("reopened completion intent missing from projection")
		}
		return updateIntentRow(ctx, tx, intent, at)
	case domain.EventProjectStopped, domain.EventProjectResumed:
		if err := updateProjectRow(ctx, tx, projection.Project); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM intents WHERE project_id = ? AND state = 'claimed'`, event.ProjectID)
		if err != nil {
			return internalError("read fenced intents: " + err.Error())
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return internalError("scan fenced intent: " + err.Error())
			}
			ids = append(ids, id)
		}
		if err := rows.Close(); err != nil {
			return internalError("close fenced intent rows: " + err.Error())
		}
		for _, id := range ids {
			intent, ok := projection.Intents[id]
			if !ok {
				return internalError("fenced intent missing from projection")
			}
			if err := updateIntentRow(ctx, tx, intent, at); err != nil {
				return err
			}
		}
		return nil
	case domain.EventProjectStagnated:
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventHintCreated:
		var payload domain.HintCreatedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode hint.created projection: " + err.Error())
		}
		if err := insertHintRow(ctx, tx, payload.Hint); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventHintWithdrawn:
		var payload domain.HintWithdrawnPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode hint.withdrawn projection: " + err.Error())
		}
		hint, ok := projection.Hints[payload.HintID]
		if !ok {
			return internalError("withdrawn hint missing from projection")
		}
		if err := updateHintRow(ctx, tx, hint); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	case domain.EventWorkerRegistered:
		var payload domain.WorkerRegisteredPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return internalError("decode worker.registered projection: " + err.Error())
		}
		if err := upsertWorker(ctx, tx, payload.WorkerID, payload.Kind, payload.Capabilities, at); err != nil {
			return err
		}
		return touchProjectRow(ctx, tx, projection.Project)
	default:
		return internalError(fmt.Sprintf("unsupported projection event %q", event.Type))
	}
}

func insertProjectRow(ctx context.Context, tx *sql.Tx, project domain.Project) error {
	target, err := json.Marshal(project.Target)
	if err != nil {
		return internalError("encode project target: " + err.Error())
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO projects(id, origin_fact_id, goal_fact_id, pack_id, pack_version, pack_digest,
		 target_json, status, completion_intent_id, revision, reopen_count, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		project.ID, project.OriginFactID, project.GoalFactID, project.Pack.ID, project.Pack.Version,
		project.Pack.Digest, target, string(project.Status), project.CompletionIntentID,
		int64(project.Revision), int64(project.ReopenCount), formatTime(project.CreatedAt), formatTime(project.UpdatedAt),
	)
	if err != nil {
		return internalError("insert project projection: " + err.Error())
	}
	return nil
}

func updateProjectRow(ctx context.Context, tx *sql.Tx, project domain.Project) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE projects SET status = ?, completion_intent_id = ?, revision = ?,
		 reopen_count = ?, updated_at = ? WHERE id = ?`,
		string(project.Status), project.CompletionIntentID, int64(project.Revision),
		int64(project.ReopenCount), formatTime(project.UpdatedAt), project.ID,
	)
	if err != nil {
		return internalError("update project projection: " + err.Error())
	}
	return nil
}

func touchProjectRow(ctx context.Context, tx *sql.Tx, project domain.Project) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE projects SET revision = ?, updated_at = ? WHERE id = ?`,
		int64(project.Revision), formatTime(project.UpdatedAt), project.ID,
	)
	if err != nil {
		return internalError("touch project projection: " + err.Error())
	}
	return nil
}

func insertFactRow(ctx context.Context, tx *sql.Tx, fact domain.Fact) error {
	evidence, err := json.Marshal(fact.EvidenceRefs)
	if err != nil {
		return internalError("encode fact evidence: " + err.Error())
	}
	var payload any
	if fact.Payload != nil {
		payload = fact.Payload.Bytes()
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO facts(id, project_id, kind, description, payload, evidence_refs_json, asserted_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		fact.ID, fact.ProjectID, string(fact.Kind), fact.Description.String(), payload,
		evidence, fact.AssertedBy, formatTime(fact.CreatedAt),
	)
	if err != nil {
		return internalError("insert fact projection: " + err.Error())
	}
	return nil
}

func insertIntentRow(ctx context.Context, tx *sql.Tx, intent domain.Intent, at time.Time) error {
	var toKind, toID any
	if intent.To != nil {
		toKind = string(intent.To.Kind)
		toID = intent.To.ID
	}
	var payload any
	if intent.Payload != nil {
		payload = intent.Payload.Bytes()
	}
	reason := ""
	if intent.Reason != nil {
		reason = intent.Reason.String()
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO intents(id, project_id, to_kind, to_id, kind, action, priority, payload, state, creator,
		 claimed_by, lease_token, fence, heartbeat_at, expires_at, concluded_at, reason, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		intent.ID, intent.ProjectID, toKind, toID, string(intent.Kind), intent.Action, int64(intent.Priority), payload,
		string(intent.State), intent.Creator, intent.ClaimedBy, intent.LeaseToken, int64(intent.Fence),
		nullableTime(intent.HeartbeatAt), nullableTime(intent.ExpiresAt), nullableTime(intent.ConcludedAt),
		reason, formatTime(at), formatTime(at),
	)
	if err != nil {
		return internalError("insert intent projection: " + err.Error())
	}
	return nil
}

func updateIntentRow(ctx context.Context, tx *sql.Tx, intent domain.Intent, at time.Time) error {
	var toKind, toID any
	if intent.To != nil {
		toKind = string(intent.To.Kind)
		toID = intent.To.ID
	}
	var payload any
	if intent.Payload != nil {
		payload = intent.Payload.Bytes()
	}
	reason := ""
	if intent.Reason != nil {
		reason = intent.Reason.String()
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE intents SET to_kind = ?, to_id = ?, kind = ?, action = ?, priority = ?, payload = ?,
		 state = ?, creator = ?, claimed_by = ?, lease_token = ?, fence = ?, heartbeat_at = ?,
		 expires_at = ?, concluded_at = ?, reason = ?, updated_at = ? WHERE id = ? AND project_id = ?`,
		toKind, toID, string(intent.Kind), intent.Action, int64(intent.Priority), payload, string(intent.State), intent.Creator,
		intent.ClaimedBy, intent.LeaseToken, int64(intent.Fence), nullableTime(intent.HeartbeatAt),
		nullableTime(intent.ExpiresAt), nullableTime(intent.ConcludedAt), reason, formatTime(at),
		intent.ID, intent.ProjectID,
	)
	if err != nil {
		return internalError("update intent projection: " + err.Error())
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return internalError("intent update result: " + err.Error())
	}
	if rows != 1 {
		return internalError("intent projection row is missing")
	}
	return nil
}

func insertHintRow(ctx context.Context, tx *sql.Tx, hint domain.Hint) error {
	reason := ""
	if hint.Reason != nil {
		reason = hint.Reason.String()
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO hints(id, project_id, author, body, state, created_at, withdrawn_at, reason)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		hint.ID, hint.ProjectID, hint.Author, hint.Body.String(), string(hint.State),
		formatTime(hint.CreatedAt), nullableTime(hint.WithdrawnAt), reason,
	)
	if err != nil {
		return internalError("insert hint projection: " + err.Error())
	}
	return nil
}

func updateHintRow(ctx context.Context, tx *sql.Tx, hint domain.Hint) error {
	reason := ""
	if hint.Reason != nil {
		reason = hint.Reason.String()
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE hints SET state = ?, withdrawn_at = ?, reason = ? WHERE id = ? AND project_id = ?`,
		string(hint.State), nullableTime(hint.WithdrawnAt), reason, hint.ID, hint.ProjectID,
	)
	if err != nil {
		return internalError("update hint projection: " + err.Error())
	}
	return nil
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}
