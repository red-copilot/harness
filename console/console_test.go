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

func TestHealthAndMetricsBypassAPIHandlers(t *testing.T) {
	unexpected := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("health or metrics request was forwarded to an API surface")
	})
	handler := New(Config{V6Handler: unexpected, LegacyHandler: unexpected, StaticFS: testStaticFS(t)})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"status\":\"ok\"}\n" {
		t.Fatalf("health status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("health content-type = %q", got)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "harness_uptime_seconds") {
		t.Fatalf("metrics status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain; version=0.0.4") {
		t.Fatalf("metrics content-type = %q", got)
	}

	for _, lookalike := range []string{"/healthz/extra", "/metrics/extra"} {
		recorder = httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, lookalike, nil))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "spa-index") {
			t.Fatalf("%s status=%d body=%q", lookalike, recorder.Code, recorder.Body.String())
		}
	}
}

func TestMetricsCountSurfaceAndStatusClassWithoutPathLabels(t *testing.T) {
	v6 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "forbidden") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	legacy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := New(Config{V6Handler: v6, LegacyHandler: legacy, StaticFS: testStaticFS(t)})

	paths := []string{
		"/v1/projects/forbidden?token=super-secret",
		"/v1/projects/fail?token=super-secret",
		"/api/runs?authorization=super-secret",
	}
	for _, path := range paths {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := recorder.Body.String()
	for _, want := range []string{
		`harness_http_requests_total{surface="v6",status_class="4xx"} 1`,
		`harness_http_requests_total{surface="v6",status_class="5xx"} 1`,
		`harness_http_requests_total{surface="legacy",status_class="2xx"} 1`,
		"harness_build_info{version=",
		"go_version=",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
	for _, secret := range []string{"secret-project", "super-secret", "token=", "authorization="} {
		if strings.Contains(body, secret) {
			t.Fatalf("metrics leaked %q:\n%s", secret, body)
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
