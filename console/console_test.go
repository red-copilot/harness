package console

import (
	"bytes"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewRoutesSurfacesWithoutRewritingAPIResponses(t *testing.T) {
	static := testStaticFS(t)
	v6 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer v6-token" {
			t.Errorf("v6 authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"surface":"v6","path":"`+r.URL.Path+`"}`)
	})
	legacy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The console must not turn an API method failure into something else.
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = io.WriteString(w, "legacy 405")
	})
	handler := New(Config{V6Handler: v6, LegacyHandler: legacy, StaticFS: static, Control: true})

	request := httptest.NewRequest(http.MethodGet, "/v1/projects?limit=20", nil)
	request.Header.Set("Authorization", "Bearer v6-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("v6 status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("X-Harness-Mode"); got != "control" {
		t.Fatalf("mode header = %q", got)
	}
	if !strings.Contains(recorder.Body.String(), `"path":"/v1/projects"`) {
		t.Fatalf("v6 body = %s", recorder.Body.String())
	}
	assertSecurityHeaders(t, recorder.Header())
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("v6 cache control = %q", got)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader("{}"))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("legacy status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Body.String() != "legacy 405" {
		t.Fatalf("legacy body was rewritten: %q", recorder.Body.String())
	}
	assertSecurityHeaders(t, recorder.Header())
}

func TestNewDoesNotTreatLookalikePathsAsAPI(t *testing.T) {
	handler := New(Config{
		V6Handler:     http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected v6 route") }),
		LegacyHandler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected legacy route") }),
		StaticFS:      testStaticFS(t),
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/apiary", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "spa-index") {
		t.Fatalf("lookalike route status=%d body=%q", recorder.Code, recorder.Body.String())
	}
}

func TestStaticFilesAndSPAFallback(t *testing.T) {
	handler := New(Config{StaticFS: testStaticFS(t)})

	tests := []struct {
		path     string
		contains string
		cache    string
	}{
		{path: "/", contains: "spa-index", cache: "no-cache"},
		{path: "/projects/project-1/graph", contains: "spa-index", cache: "no-cache"},
		{path: "/assets/app-123.js", contains: "console.log('asset')", cache: "public, max-age=31536000, immutable"},
		{path: "/favicon.svg", contains: "<svg", cache: "no-cache"},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), test.contains) {
				t.Fatalf("body = %q, want %q", recorder.Body.String(), test.contains)
			}
			if got := recorder.Header().Get("Cache-Control"); got != test.cache {
				t.Fatalf("cache = %q, want %q", got, test.cache)
			}
		})
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/projects", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("static POST status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q", got)
	}
}

func TestNilHandlersFailClosed(t *testing.T) {
	handler := New(Config{StaticFS: testStaticFS(t)})
	for _, path := range []string{"/v1", "/v1/projects", "/api", "/api/runs"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", path, recorder.Code)
		}
	}
}

func TestAccessLogIsOptionalAndDoesNotLogQuery(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	handler := New(Config{
		V6Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
		Logger: logger,
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/projects?token=super-secret", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
	output := logs.String()
	if !strings.Contains(output, "path=/v1/projects") || !strings.Contains(output, "status=204") {
		t.Fatalf("log = %q", output)
	}
	if strings.Contains(output, "super-secret") || strings.Contains(output, "token=") {
		t.Fatalf("access log leaked query credentials: %q", output)
	}
}

func TestAccessLoggingPreservesFlusher(t *testing.T) {
	var logs bytes.Buffer
	handler := New(Config{
		V6Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Fatal("logged response does not implement http.Flusher")
			}
			_, _ = io.WriteString(w, "event: ping\n\n")
			flusher.Flush()
		}),
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/projects/p/events/stream", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "event: ping\n\n" {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
}

func testStaticFS(t *testing.T) fs.FS {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"index.html":          "<!doctype html><title>spa-index</title>",
		"favicon.svg":         "<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>",
		"assets/app-123.js":   "console.log('asset')",
		"nested/ignored.html": "not the fallback",
	}
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return os.DirFS(root)
}

func assertSecurityHeaders(t *testing.T, headers http.Header) {
	t.Helper()
	want := map[string]string{
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Referrer-Policy":            "no-referrer",
		"Cross-Origin-Opener-Policy": "same-origin",
	}
	for name, value := range want {
		if got := headers.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}
