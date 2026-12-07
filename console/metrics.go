package console

import (
	"fmt"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"
)

const (
	surfaceV6 = iota
	surfaceLegacy
	surfaceStatic
	surfaceHealth
	surfaceMetrics
	surfaceCount
)

const statusClassCount = 5

var surfaceNames = [...]string{
	surfaceV6:      "v6",
	surfaceLegacy:  "legacy",
	surfaceStatic:  "static",
	surfaceHealth:  "health",
	surfaceMetrics: "metrics",
}

var statusClassNames = [...]string{"1xx", "2xx", "3xx", "4xx", "5xx"}

type metrics struct {
	started time.Time
	counts  [surfaceCount][statusClassCount]atomic.Uint64
}

func newMetrics() *metrics {
	return &metrics{started: time.Now()}
}

func (m *metrics) observe(surface, status int) {
	if m == nil {
		return
	}
	class := statusClass(status)
	if class < 0 {
		return
	}
	m.counts[surface][class].Add(1)
}

func requestSurface(path string) int {
	switch {
	case path == "/healthz":
		return surfaceHealth
	case path == "/metrics":
		return surfaceMetrics
	case hasPrefix(path, "/v1"):
		return surfaceV6
	case hasPrefix(path, "/api"):
		return surfaceLegacy
	default:
		return surfaceStatic
	}
}

func statusClass(status int) int {
	if status < 100 || status > 599 {
		return -1
	}
	return status/100 - 1
}

func (c *console) serveHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
}

func (c *console) serveMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(c.metrics.render(currentBuildInfo())))
}

func (m *metrics) render(build buildInfo) string {
	var out strings.Builder
	out.WriteString("# HELP harness_http_requests_total Total HTTP requests by surface and response status class.\n")
	out.WriteString("# TYPE harness_http_requests_total counter\n")
	for surface := 0; surface < surfaceCount; surface++ {
		for class := 0; class < statusClassCount; class++ {
			count := m.counts[surface][class].Load()
			if count == 0 {
				continue
			}
			fmt.Fprintf(&out, "harness_http_requests_total{surface=%s,status_class=%s} %d\n",
				promQuote(surfaceNames[surface]), promQuote(statusClassNames[class]), count)
		}
	}
	out.WriteString("# HELP harness_uptime_seconds Process uptime in seconds.\n")
	out.WriteString("# TYPE harness_uptime_seconds gauge\n")
	fmt.Fprintf(&out, "harness_uptime_seconds %.3f\n", time.Since(m.started).Seconds())
	out.WriteString("# HELP harness_build_info Build information for the running harnessd process.\n")
	out.WriteString("# TYPE harness_build_info gauge\n")
	fmt.Fprintf(&out, "harness_build_info{version=%s,revision=%s,go_version=%s} 1\n",
		promQuote(build.Version), promQuote(build.Revision), promQuote(build.GoVersion))
	return out.String()
}

type buildInfo struct {
	Version   string
	Revision  string
	GoVersion string
}

func currentBuildInfo() buildInfo {
	info := buildInfo{Version: "devel", Revision: "unknown", GoVersion: runtime.Version()}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	if version := strings.TrimSpace(bi.Main.Version); version != "" && version != "(devel)" {
		info.Version = version
	}
	for _, setting := range bi.Settings {
		if setting.Key == "vcs.revision" && strings.TrimSpace(setting.Value) != "" {
			info.Revision = setting.Value
			break
		}
	}
	return info
}

func promQuote(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\"", "\\\"")
	return `"` + replacer.Replace(value) + `"`
}
