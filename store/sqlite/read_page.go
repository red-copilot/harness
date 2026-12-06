package sqlite

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
)

// RunFilter narrows a run listing. Empty fields do not filter.
type RunFilter struct {
	Phase    string
	Outcome  string
	TargetID string
	Query    string
}

// RunPage is one keyset page of runs plus the cursor for the next page.
type RunPage struct {
	Runs    []core.RunRecord
	Next    string
	HasMore bool
}

type runCursor struct {
	CreatedAt string `json:"created_at"`
	ID        string `json:"id"`
}

// ListRunsPage lists runs newest first using a keyset cursor instead of an
// offset. A malformed cursor is an error, never silently ignored.
func (s *Store) ListRunsPage(ctx context.Context, limit int, cursor string, filter RunFilter) (RunPage, error) {
	if limit <= 0 {
		limit = 50
	}
	where := []string{"1=1"}
	var args []any
	if filter.Phase != "" {
		where = append(where, "phase = ?")
		args = append(args, filter.Phase)
	}
	if filter.Outcome != "" {
		where = append(where, "outcome = ?")
		args = append(args, filter.Outcome)
	}
	if filter.TargetID != "" {
		where = append(where, "json_extract(CAST(spec AS TEXT), '$.target.id') = ?")
		args = append(args, filter.TargetID)
	}
	if filter.Query != "" {
		pattern := "%" + filter.Query + "%"
		where = append(where, "(id LIKE ? OR CAST(spec AS TEXT) LIKE ?)")
		args = append(args, pattern, pattern)
	}
	if cursor != "" {
		decoded, err := decodeRunCursor(cursor)
		if err != nil {
			return RunPage{}, err
		}
		where = append(where, "(created_at < ? OR (created_at = ? AND id < ?))")
		args = append(args, decoded.CreatedAt, decoded.CreatedAt, decoded.ID)
	}
	args = append(args, limit+1)
	query := `SELECT id,phase,outcome,spec,result,error,metadata,created_at,started_at,finished_at
		FROM runs WHERE ` + strings.Join(where, " AND ") + ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return RunPage{}, fmt.Errorf("list runs page: %w", err)
	}
	defer rows.Close()
	var records []core.RunRecord
	for rows.Next() {
		record, err := scanRun(rows)
		if err != nil {
			return RunPage{}, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return RunPage{}, err
	}
	page := RunPage{Runs: records}
	if len(records) > limit {
		page.HasMore = true
		page.Runs = records[:limit]
	}
	if page.HasMore && len(page.Runs) > 0 {
		last := page.Runs[len(page.Runs)-1]
		page.Next = encodeRunCursor(runCursor{
			CreatedAt: last.CreatedAt.UTC().Format(time.RFC3339Nano),
			ID:        last.ID,
		})
	}
	return page, nil
}

func encodeRunCursor(cursor runCursor) string {
	data, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeRunCursor(value string) (runCursor, error) {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return runCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	var cursor runCursor
	if err := json.Unmarshal(data, &cursor); err != nil || cursor.CreatedAt == "" || cursor.ID == "" {
		return runCursor{}, fmt.Errorf("invalid cursor")
	}
	return cursor, nil
}

// ListEventsPage returns up to limit events after the sequence cursor. hasMore
// reports whether another page exists.
func (s *Store) ListEventsPage(ctx context.Context, runID string, after int64, limit int) ([]core.Event, bool, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq,schema_version,run_id,session_id,source,type,time,data,raw
		FROM events WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?`, runID, after, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out, err := scanEvents(rows)
	if err != nil {
		return nil, false, err
	}
	if len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}

func scanEvents(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]core.Event, error) {
	var out []core.Event
	for rows.Next() {
		var event core.Event
		var tm string
		var data, raw []byte
		if err := rows.Scan(&event.Seq, &event.SchemaVersion, &event.RunID, &event.SessionID, &event.Source, &event.Type, &tm, &data, &raw); err != nil {
			return nil, err
		}
		event.Time = parseTime(tm)
		event.Data = data
		event.Raw = raw
		out = append(out, event)
	}
	return out, rows.Err()
}

// ListLogsPage returns up to limit log records after the sequence cursor,
// optionally filtered by stream. hasMore reports whether another page exists.
func (s *Store) ListLogsPage(ctx context.Context, runID string, after int64, limit int, stream string) ([]core.LogRecord, bool, error) {
	if limit <= 0 {
		limit = 500
	}
	query := `SELECT seq,run_id,session_id,stream,time,text FROM logs WHERE run_id=? AND seq>?`
	args := []any{runID, after}
	if stream != "" {
		query += ` AND stream=?`
		args = append(args, stream)
	}
	query += ` ORDER BY seq LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []core.LogRecord
	for rows.Next() {
		var record core.LogRecord
		var tm string
		if err := rows.Scan(&record.Seq, &record.RunID, &record.SessionID, &record.Stream, &tm, &record.Text); err != nil {
			return nil, false, err
		}
		record.Time = parseTime(tm)
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}
