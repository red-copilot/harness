package console

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"
)

// Config defines the API surfaces, static UI and operational composition used
// by the console.
//
// The v6 and legacy handlers are forwarded unchanged so their authentication,
// status codes and method semantics remain owned by those packages. StaticFS is
// served for GET/HEAD requests, with index.html used as the SPA fallback.
// Logger is optional; when set, one access record is emitted per request
// without headers, query strings or request bodies.
type Config struct {
	V6Handler     http.Handler
	LegacyHandler http.Handler
	StaticFS      fs.FS
	Control       bool
	Logger        *slog.Logger
}

// New returns the combined console handler.
func New(config Config) http.Handler {
	handler := &console{
		v6:      config.V6Handler,
		legacy:  config.LegacyHandler,
		static:  config.StaticFS,
		control: config.Control,
		logger:  config.Logger,
		metrics: newMetrics(),
	}
	var next http.Handler = handler
	if config.Logger != nil {
		next = withAccessLog(config.Logger, next)
	}
	return securityHeaders(next)
}

type console struct {
	v6      http.Handler
	legacy  http.Handler
	static  fs.FS
	control bool
	logger  *slog.Logger
	metrics *metrics
}

func (c *console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Harness-Mode", mode(c.control))
	recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	c.route(recorder, r)
	c.metrics.observe(requestSurface(r.URL.Path), recorder.status)
}

func (c *console) route(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/healthz":
		w.Header().Set("Cache-Control", "no-store")
		c.serveHealth(w, r)
	case r.URL.Path == "/metrics":
		w.Header().Set("Cache-Control", "no-store")
		c.serveMetrics(w, r)
	case hasPrefix(r.URL.Path, "/v1"):
		w.Header().Set("Cache-Control", "no-store")
		serveHandler(w, r, c.v6)
	case hasPrefix(r.URL.Path, "/api"):
		w.Header().Set("Cache-Control", "no-store")
		serveHandler(w, r, c.legacy)
	default:
		c.serveStatic(w, r)
	}
}

func (c *console) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if c.static == nil {
		http.NotFound(w, r)
		return
	}

	name := cleanStaticName(r.URL.Path)
	if name == "/" {
		c.serveIndex(w, r)
		return
	}
	info, err := fs.Stat(c.static, strings.TrimPrefix(name, "/"))
	if err == nil && !info.IsDir() {
		if strings.HasPrefix(name, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.FileServerFS(c.static).ServeHTTP(w, r)
		return
	}
	c.serveIndex(w, r)
}

func (c *console) serveIndex(w http.ResponseWriter, r *http.Request) {
	const index = "index.html"
	body, err := fs.ReadFile(c.static, index)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(c.static, index)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, index, info.ModTime(), bytes.NewReader(body))
}

func serveHandler(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	if handler == nil {
		http.Error(w, "surface unavailable", http.StatusServiceUnavailable)
		return
	}
	handler.ServeHTTP(w, r)
}

func withAccessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		logger.InfoContext(r.Context(), "console request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", recorder.status,
			"duration", time.Since(started),
		)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

// Flush keeps streaming handlers working when access logging is enabled.
func (w *statusWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach optional capabilities such as
// response deadlines on the original writer.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("X-Frame-Options", "DENY")
		headers.Set("Referrer-Policy", "no-referrer")
		headers.Set("Cross-Origin-Opener-Policy", "same-origin")
		headers.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func hasPrefix(value, prefix string) bool {
	return value == prefix || strings.HasPrefix(value, prefix+"/")
}

func cleanStaticName(urlPath string) string {
	return path.Clean("/" + strings.TrimPrefix(urlPath, "/"))
}

func mode(control bool) string {
	if control {
		return "control"
	}
	return "readonly"
}
