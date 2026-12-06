package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/internal/workbench"
	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
	"github.com/red-copilot/harness/store/sqlite"
)

type fakeControl struct {
	sidecar     *store.FileStore
	start       workbench.StartRequest
	starts      int
	cancelled   string
	resumed     string
	hint        string
	interrupted string
}

func (f *fakeControl) Start(_ context.Context, _ auth.Principal, request workbench.StartRequest) (workbench.StartResult, error) {
	f.start = request
	f.starts++
	return workbench.StartResult{RunID: "run-1", Phase: "queued", StreamURL: "/api/runs/run-1/stream"}, nil
}
func (f *fakeControl) Cancel(_ context.Context, runID string) error {
	f.cancelled = runID
	return nil
}
func (f *fakeControl) Resume(_ context.Context, runID, presetID string) error {
	f.resumed = runID + "/" + presetID
	return nil
}
func (f *fakeControl) InjectHint(_ context.Context, runID, text string) error {
	f.hint = runID + "/" + text
	return nil
}
func (f *fakeControl) InterruptRun(_ context.Context, runID string) error {
	f.interrupted = runID
	return nil
}
func (f *fakeControl) Sidecar() *store.FileStore { return f.sidecar }

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func controlHandler(t *testing.T) (http.Handler, *fakeControl, *store.FileStore) {
	t.Helper()
	dir := t.TempDir()
	sidecar, err := store.Open(filepath.Join(dir, "workbench"))
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(dir, "tokens.yaml")
	data := "operators:\n" +
		"  - {name: op, role: operator, token_sha256: " + tokenHash("operator-token-123") + "}\n" +
		"  - {name: viewer, role: viewer, token_sha256: " + tokenHash("viewer-token-1234") + "}\n" +
		"  - {name: admin, role: admin, token_sha256: " + tokenHash("admin-token-123456") + "}\n"
	if err := os.WriteFile(tokenFile, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	authenticator, err := auth.LoadTokenFile(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager(time.Hour, time.Minute, false)
	if err != nil {
		t.Fatal(err)
	}
	controller := &fakeControl{sidecar: sidecar}
	dbStore, err := sqlite.Open(filepath.Join(dir, "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })
	server, err := api.New(dbStore, "test.db").WithControl(controller, api.ControlOptions{
		Authenticator: authenticator, Sessions: sessions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return server.Handler(), controller, sidecar
}

func jsonRequest(method, path string, body any) *http.Request {
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	return req
}

type sessionCookies struct {
	session *http.Cookie
	csrf    *http.Cookie
	token   string
}

func login(t *testing.T, handler http.Handler, token string) sessionCookies {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/session", map[string]string{"token": token}))
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body)
	}
	var body struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var session, csrf *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		switch cookie.Name {
		case auth.SessionCookie:
			session = cookie
		case auth.CSRFCookie:
			csrf = cookie
		}
	}
	if session == nil || csrf == nil || body.CSRF == "" {
		t.Fatalf("missing session cookies: %v body=%s", rec.Result().Cookies(), rec.Body)
	}
	return sessionCookies{session: session, csrf: csrf, token: body.CSRF}
}

func (c sessionCookies) add(req *http.Request, csrf bool) {
	req.AddCookie(c.session)
	req.AddCookie(c.csrf)
	if csrf {
		req.Header.Set("X-CSRF-Token", c.token)
	}
}

func TestControlRequiresAuthenticationAndEnforcesCSRF(t *testing.T) {
	handler, controller, _ := controlHandler(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", rec.Code)
	}

	cookies := login(t, handler, "operator-token-123")
	body := map[string]any{
		"preset_id": "preset-1", "target_id": "target-1",
		"task": map[string]string{"objective": "find the flag"},
	}
	noCSRF := jsonRequest(http.MethodPost, "/api/runs", body)
	noCSRF.AddCookie(cookies.session)
	noCSRF.AddCookie(cookies.csrf)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, noCSRF)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d body=%s", rec.Code, rec.Body)
	}

	withCSRF := jsonRequest(http.MethodPost, "/api/runs", body)
	withCSRF.AddCookie(cookies.session)
	withCSRF.AddCookie(cookies.csrf)
	withCSRF.Header.Set("X-CSRF-Token", cookies.token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, withCSRF)
	if rec.Code != http.StatusCreated || controller.starts != 1 {
		t.Fatalf("start status=%d starts=%d body=%s", rec.Code, controller.starts, rec.Body)
	}
	if controller.start.PresetID != "preset-1" {
		t.Fatalf("start request = %+v", controller.start)
	}
}

func TestControlRejectsExecutionConfigAndViewerWrites(t *testing.T) {
	handler, controller, _ := controlHandler(t)
	viewer := login(t, handler, "viewer-token-1234")
	req := jsonRequest(http.MethodPost, "/api/runs", map[string]any{
		"preset_id": "p", "target_id": "t",
		"task": map[string]string{"objective": "x"}, "image": "evil",
	})
	viewer.add(req, true)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || controller.starts != 0 {
		t.Fatalf("viewer status=%d starts=%d body=%s", rec.Code, controller.starts, rec.Body)
	}

	operator := login(t, handler, "operator-token-123")
	req = jsonRequest(http.MethodPost, "/api/runs", map[string]any{
		"preset_id": "p", "target_id": "t",
		"task": map[string]string{"objective": "x"}, "image": "evil",
	})
	operator.add(req, true)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || controller.starts != 0 {
		t.Fatalf("unknown execution field status=%d starts=%d body=%s", rec.Code, controller.starts, rec.Body)
	}
}

func TestBearerWritesBypassCSRFAndTargetCRUDIsAudited(t *testing.T) {
	handler, _, sidecar := controlHandler(t)
	req := jsonRequest(http.MethodPost, "/api/targets", map[string]any{
		"id": "target-1", "name": "Lab", "addresses": []string{"10.0.0.1:80"},
	})
	req.Header.Set("Authorization", "Bearer operator-token-123")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create target status=%d body=%s", rec.Code, rec.Body)
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("missing target ETag")
	}
	if err := sidecar.VerifyAudit(); err != nil {
		t.Fatal(err)
	}
	got := sidecar.ListAudit(store.AuditFilter{Limit: 10})
	if len(got) != 2 || got[0].Action != "target.create" || got[0].Outcome != "requested" ||
		got[1].Action != "target.create" || got[1].Outcome != "success" {
		t.Fatalf("audit = %+v", got)
	}
}

func TestReadOnlyServerStillRejectsWrites(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer(t).ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/runs", map[string]any{}))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("read-only status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestQueuedRunsAppearBeforeJournalCreation(t *testing.T) {
	handler, _, sidecar := controlHandler(t)
	payload, _ := json.Marshal(workbench.QueuedRequest{
		Request: workbench.StartRequest{PresetID: "default", TargetID: "target-1", Task: workbench.StartTask{ID: "task-1", Objective: "queued"}},
		Actor:   "operator", ActorRole: "operator", TaskID: "task-1",
	})
	if err := sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: "queued-run", PresetID: "default", TargetID: "target-1", Actor: "operator",
		Status: store.IndexQueued, Request: payload,
	}); err != nil {
		t.Fatal(err)
	}
	cookies := login(t, handler, "viewer-token-1234")
	req := httptest.NewRequest(http.MethodGet, "/api/runs/queued-run", nil)
	req.AddCookie(cookies.session)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("queued summary status=%d body=%s", rec.Code, rec.Body)
	}
	var view struct {
		RunID  string `json:"run_id"`
		Phase  string `json:"phase"`
		TaskID string `json:"task_id"`
		Live   bool   `json:"live"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.RunID != "queued-run" || view.Phase != "queued" || view.TaskID != "task-1" || !view.Live {
		t.Fatalf("queued view = %+v", view)
	}
}

func TestLoginRateLimitRejectsRepeatedFailures(t *testing.T) {
	handler, _, _ := controlHandler(t)
	for attempt := 0; attempt < 5; attempt++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/session", map[string]string{"token": "wrong"}))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d", attempt, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/session", map[string]string{"token": "wrong"}))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limited status = %d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestTargetStoreErrorsUseDocumentedStatuses(t *testing.T) {
	handler, _, sidecar := controlHandler(t)
	create := func(body map[string]any) *httptest.ResponseRecorder {
		req := jsonRequest(http.MethodPost, "/api/targets", body)
		req.Header.Set("Authorization", "Bearer operator-token-123")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	valid := map[string]any{"id": "target-1", "name": "Lab", "addresses": []string{"10.0.0.1:80"}}
	if rec := create(valid); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body)
	}
	if rec := create(valid); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d body=%s", rec.Code, rec.Body)
	}
	if rec := create(map[string]any{"id": "target-2", "name": "", "addresses": []string{"10.0.0.2:80"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("validation status = %d body=%s", rec.Code, rec.Body)
	}

	if err := sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: "run-1", PresetID: "default", TargetID: "target-1", Actor: "op", Status: store.IndexQueued,
	}); err != nil {
		t.Fatal(err)
	}
	del := httptest.NewRequest(http.MethodDelete, "/api/targets/target-1", nil)
	del.Header.Set("Authorization", "Bearer operator-token-123")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, del)
	if rec.Code != http.StatusConflict {
		t.Fatalf("referenced delete status = %d body=%s", rec.Code, rec.Body)
	}
}
