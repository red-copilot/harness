package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	"github.com/red-copilot/harness/platform/store/conformance"
	sqlitestore "github.com/red-copilot/harness/platform/store/sqlite"
)

type serverConformanceHarness struct {
	server *Server
	store  *sqlitestore.Store
	db     *sqlitestore.Database
	path   string
	reject *atomic.Bool
}

func (h *serverConformanceHarness) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	principal, ok := platformstore.PrincipalFromContext(ctx)
	if !ok {
		return protocol.WriteResult{}, errors.New("conformance principal is missing")
	}
	token := conformanceToken(principal.Role)
	if token == "" {
		return protocol.WriteResult{}, fmt.Errorf("no test token for role %s", principal.Role)
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return protocol.WriteResult{}, err
	}
	recorder, err := h.request(ctx, http.MethodPost, "/v1/commands", token, body)
	if err != nil {
		return protocol.WriteResult{}, err
	}
	if recorder.Code >= 400 {
		return protocol.WriteResult{}, decodeProtocolError(recorder.Code, recorder.Body.Bytes())
	}
	var result protocol.WriteResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		return protocol.WriteResult{}, err
	}
	return result, nil
}

func (h *serverConformanceHarness) request(ctx context.Context, method, path, token string, body []byte) (*httptest.ResponseRecorder, error) {
	req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.server.ServeHTTP(recorder, req)
	return recorder, nil
}

func (h *serverConformanceHarness) Projection(ctx context.Context, projectID string) (domain.Projection, error) {
	return h.store.Projection(ctx, projectID)
}

func (h *serverConformanceHarness) Events(ctx context.Context, projectID string, after uint64) ([]domain.Event, error) {
	path := fmt.Sprintf("/v1/projects/%s/events?after=%d&limit=1000", projectID, after)
	recorder, err := h.request(ctx, http.MethodGet, path, "conformance-admin-token", nil)
	if err != nil {
		return nil, err
	}
	if recorder.Code >= 400 {
		return nil, decodeProtocolError(recorder.Code, recorder.Body.Bytes())
	}
	var page protocol.EventPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		return nil, err
	}
	events := make([]domain.Event, 0, len(page.Events))
	for _, event := range page.Events {
		converted, err := event.ToDomain()
		if err != nil {
			return nil, err
		}
		events = append(events, converted)
	}
	return events, nil
}

func (h *serverConformanceHarness) Verify(ctx context.Context, projectID string) error {
	path := fmt.Sprintf("/v1/projects/%s/verify", projectID)
	recorder, err := h.request(ctx, http.MethodGet, path, "conformance-admin-token", nil)
	if err != nil {
		return err
	}
	if recorder.Code < 400 {
		return nil
	}
	return decodeProtocolError(recorder.Code, recorder.Body.Bytes())
}

func (h *serverConformanceHarness) TamperEvent(ctx context.Context, projectID string) error {
	if _, err := h.db.DB().ExecContext(ctx, `DROP TRIGGER IF EXISTS project_events_no_update`); err != nil {
		return err
	}
	_, err := h.db.DB().ExecContext(ctx,
		`UPDATE project_events SET payload = ? WHERE project_id = ? AND seq = 2`,
		[]byte(`{"tampered":true}`), projectID,
	)
	return err
}

func (h *serverConformanceHarness) RejectGoalRule(reject bool) { h.reject.Store(reject) }

func (h *serverConformanceHarness) ArmCrashAfterEvents(count int) {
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

func (h *serverConformanceHarness) Restart(ctx context.Context) (conformance.Harness, error) {
	_, _ = h.db.DB().ExecContext(ctx, `DROP TRIGGER IF EXISTS conformance_crash`)
	if err := h.store.Close(); err != nil {
		return nil, err
	}
	database, err := sqlitestore.Open(h.path)
	if err != nil {
		return nil, err
	}
	store, err := sqlitestore.NewStore(database, sqlitestore.WithGoalRule(platformstore.GoalRuleFunc(func(domain.Projection, []domain.Fact) error {
		if h.reject.Load() {
			return errors.New("rejected by conformance goal rule")
		}
		return nil
	})))
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	api, err := newConformanceServer(store)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	return &serverConformanceHarness{
		server: api, store: store, db: database,
		path: h.path, reject: h.reject,
	}, nil
}

func TestHTTPServerPassesSharedConformance(t *testing.T) {
	factory := func() (conformance.Harness, error) {
		path := filepath.Join(t.TempDir(), "server-conformance.db")
		database, err := sqlitestore.OpenFresh(path)
		if err != nil {
			return nil, err
		}
		reject := &atomic.Bool{}
		store, err := sqlitestore.NewStore(database, sqlitestore.WithGoalRule(platformstore.GoalRuleFunc(func(domain.Projection, []domain.Fact) error {
			if reject.Load() {
				return errors.New("rejected by conformance goal rule")
			}
			return nil
		})))
		if err != nil {
			_ = database.Close()
			return nil, err
		}
		api, err := newConformanceServer(store)
		if err != nil {
			_ = store.Close()
			return nil, err
		}
		return &serverConformanceHarness{
			server: api, store: store, db: database,
			path: path, reject: reject,
		}, nil
	}
	if err := conformance.RunAll(context.Background(), factory); err != nil {
		t.Fatal(err)
	}
}

func newConformanceServer(store platformstore.Store) (*Server, error) {
	return New(store,
		WithToken("conformance-admin-token", platformstore.Principal{Actor: "admin-1", Role: protocol.RoleAdmin}),
		WithToken("conformance-consumer-token", platformstore.Principal{Actor: "consumer-1", Role: protocol.RoleConsumer}),
		WithToken("conformance-worker-token", platformstore.Principal{Actor: "worker-1", Role: protocol.RoleWorker}),
		WithToken("conformance-read-token", platformstore.Principal{Actor: "read-1", Role: protocol.RoleRead}),
	)
}

func conformanceToken(role protocol.Role) string {
	switch role {
	case protocol.RoleAdmin:
		return "conformance-admin-token"
	case protocol.RoleConsumer:
		return "conformance-consumer-token"
	case protocol.RoleWorker:
		return "conformance-worker-token"
	case protocol.RoleRead:
		return "conformance-read-token"
	default:
		return ""
	}
}

func decodeProtocolError(status int, data []byte) error {
	var response protocol.ErrorResponse
	if err := json.Unmarshal(data, &response); err == nil && response.Error.Code.Valid() {
		return response.Error
	}
	return fmt.Errorf("HTTP %d: %s", status, string(data))
}
