package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/platform/protocol"
	platformserver "github.com/red-copilot/harness/platform/server"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
)

const testAdminToken = "admin-secret"

func TestParseFlagsRequiresTokenFileAndAllowsEmptyWeb(t *testing.T) {
	var stderr bytes.Buffer
	cfg, err := parseFlags([]string{"--token-file", "tokens.json", "--web", ""}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.tokenFile != "tokens.json" || cfg.web != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if _, err := parseFlags(nil, &stderr); err == nil || !strings.Contains(err.Error(), "--token-file") {
		t.Fatalf("missing token file err = %v", err)
	}
}

func TestConsoleHandlerAuthLegacyAndStaticFallback(t *testing.T) {
	database, err := sqlitev6.OpenFresh(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	v6Server, err := platformserver.New(store, platformserver.WithToken(testAdminToken, platformstore.Principal{
		Actor: "admin-1", Role: protocol.RoleAdmin,
	}))
	if err != nil {
		t.Fatal(err)
	}

	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>spa</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyCalls := 0
	legacy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyCalls++
		if r.URL.Path != "/api/runs" {
			t.Fatalf("legacy path = %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := newConsoleHandler(v6Server, legacy, web, false, nil)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/projects", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1 status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"projects"`) {
		t.Fatalf("authenticated /v1 status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if recorder.Code != http.StatusNoContent || legacyCalls != 1 {
		t.Fatalf("/api status = %d calls=%d", recorder.Code, legacyCalls)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/projects/p-1/graph", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "spa") {
		t.Fatalf("SPA fallback status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestConsoleHandlerLegacyUnavailableReturns503(t *testing.T) {
	handler := newConsoleHandler(nil, nil, t.TempDir(), false, nil)
	for _, path := range []string{"/api", "/api/runs", "/v1", "/v1/projects"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", path, recorder.Code)
		}
	}
}

func TestOpenV6DatabaseCreatesThenReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	first, err := openV6Database(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := openV6Database(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}
