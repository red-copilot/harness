package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/store/sqlite"
)

func newStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	return api.New(newStore(t), "test.db").Handler()
}

func get(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestHealthIsOK(t *testing.T) {
	rec := get(t, newTestServer(t), "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %v", body)
	}
	if _, leaked := body["error"]; leaked {
		t.Fatalf("unexpected error field: %v", body)
	}
}

func TestRunsEmptyList(t *testing.T) {
	rec := get(t, newTestServer(t), "/api/runs")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var runs []any
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("runs = %v, want empty", runs)
	}
}

func TestUnknownRunReturns404(t *testing.T) {
	rec := get(t, newTestServer(t), "/api/runs/missing-run")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestWriteMethodsAreRejected(t *testing.T) {
	handler := newTestServer(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := httptest.NewRequest(method, "/api/runs", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405", method, rec.Code)
		}
	}
}

func TestCORSOnlyEchoesAllowedOrigin(t *testing.T) {
	handler := newTestServer(t)
	allowed := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	allowed.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, allowed)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("allow-origin = %q", got)
	}

	denied := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	denied.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, denied)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("untrusted origin was echoed: %q", got)
	}
}

func TestStaticHandlerServesIndexAndAssets(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>shell</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte("console.log(1)"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := api.New(newStore(t), "test.db").WithStaticDir(root).Handler()

	if rec := get(t, handler, "/app.js"); !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("asset not served: %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, handler, "/unknown/route"); !strings.Contains(rec.Body.String(), "shell") {
		t.Fatalf("SPA fallback missing: %d %s", rec.Code, rec.Body)
	}
}

func TestStaticHandlerConfinesTraversal(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "web")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("shell"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := api.New(newStore(t), "test.db").WithStaticDir(root).Handler()

	for _, attempt := range []string{
		"/../secret.txt",
		"/%2e%2e/secret.txt",
		"/..%2fsecret.txt",
	} {
		rec := get(t, handler, attempt)
		if strings.Contains(rec.Body.String(), "TOP-SECRET") {
			t.Fatalf("traversal %q leaked a file outside the static root", attempt)
		}
	}
}
