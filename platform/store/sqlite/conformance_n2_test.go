package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	"github.com/red-copilot/harness/platform/store/conformance"
)

type storeConformanceHarness struct {
	store  *Store
	db     *Database
	path   string
	clock  *n2Clock
	reject *atomic.Bool
}

func (h *storeConformanceHarness) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	return h.store.Execute(ctx, envelope)
}

func (h *storeConformanceHarness) Projection(ctx context.Context, projectID string) (domain.Projection, error) {
	return h.store.Projection(ctx, projectID)
}

func (h *storeConformanceHarness) Events(ctx context.Context, projectID string, after uint64) ([]domain.Event, error) {
	return h.store.Events(ctx, projectID, after)
}

func (h *storeConformanceHarness) Verify(ctx context.Context, projectID string) error {
	return h.store.Verify(ctx, projectID)
}

func (h *storeConformanceHarness) TamperEvent(ctx context.Context, projectID string) error {
	if _, err := h.db.DB().ExecContext(ctx, `DROP TRIGGER IF EXISTS project_events_no_update`); err != nil {
		return err
	}
	_, err := h.db.DB().ExecContext(ctx,
		`UPDATE project_events SET payload = ? WHERE project_id = ? AND seq = 2`,
		[]byte(`{"tampered":true}`), projectID,
	)
	return err
}

func (h *storeConformanceHarness) RejectGoalRule(reject bool) { h.reject.Store(reject) }

func (h *storeConformanceHarness) ArmCrashAfterEvents(count int) {
	if count < 1 {
		count = 1
	}
	var head int64
	if err := h.db.DB().QueryRow(`SELECT coalesce(max(seq), 0) FROM project_events`).Scan(&head); err != nil {
		return
	}
	failSeq := head + int64(count) + 1
	_, _ = h.db.DB().Exec(`DROP TRIGGER IF EXISTS conformance_crash`)
	_, _ = h.db.DB().Exec(fmt.Sprintf(
		`CREATE TRIGGER conformance_crash BEFORE INSERT ON project_events
		 WHEN NEW.seq = %d BEGIN SELECT RAISE(ABORT, 'injected conformance crash'); END`, failSeq,
	))
}

func (h *storeConformanceHarness) Restart(ctx context.Context) (conformance.Harness, error) {
	_, _ = h.db.DB().ExecContext(ctx, `DROP TRIGGER IF EXISTS conformance_crash`)
	if err := h.store.Close(); err != nil {
		return nil, err
	}
	database, err := Open(h.path)
	if err != nil {
		return nil, err
	}
	store, err := NewStore(database,
		WithClock(h.clock.Now),
		WithGoalRule(platformstore.GoalRuleFunc(func(domain.Projection, []domain.Fact) error {
			if h.reject.Load() {
				return errors.New("rejected by conformance goal rule")
			}
			return nil
		})),
	)
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	return &storeConformanceHarness{store: store, db: database, path: h.path, clock: h.clock, reject: h.reject}, nil
}

func TestSQLiteStorePassesSharedConformance(t *testing.T) {
	factory := func() (conformance.Harness, error) {
		path := filepath.Join(t.TempDir(), "conformance.db")
		database, err := OpenFresh(path)
		if err != nil {
			return nil, err
		}
		clock := newN2Clock()
		reject := &atomic.Bool{}
		store, err := NewStore(database,
			WithClock(clock.Now),
			WithGoalRule(platformstore.GoalRuleFunc(func(domain.Projection, []domain.Fact) error {
				if reject.Load() {
					return errors.New("rejected by conformance goal rule")
				}
				return nil
			})),
		)
		if err != nil {
			_ = database.Close()
			return nil, err
		}
		return &storeConformanceHarness{store: store, db: database, path: path, clock: clock, reject: reject}, nil
	}
	if err := conformance.RunAll(context.Background(), factory); err != nil {
		t.Fatal(err)
	}
}
