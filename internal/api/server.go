// Package api serves the HTTP view of the harness audit store. In its default
// mode every handler is a read-only journal projection. The explicit,
// authenticated control mode delegates all Run writes to workbench/kernel; it
// never exposes a second board or journal write path.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/internal/lease"
	"github.com/red-copilot/harness/internal/workbench/auth"
	workbenchstore "github.com/red-copilot/harness/internal/workbench/store"
	"github.com/red-copilot/harness/store/sqlite"
)

const (
	// maxListLimit bounds how many runs one listing may return.
	maxListLimit = 200
	// maxEventLimit bounds event/log pages.
	maxEventLimit = 2000
	// graph node caps keep a pathological Run from exhausting the response.
	defaultGraphNodes = 500
	maxGraphNodes     = 2000
)

// Server exposes the read-only or authenticated control API over a SQLite
// audit store.
type Server struct {
	store         *sqlite.Store
	dbPath        string
	origins       []string
	bridge        *sqlite.V4Bridge
	staticDir     string
	control       Controller
	authenticator *auth.Authenticator
	sessions      *auth.SessionManager
	secure        bool
	leasePath     string
	version       string
	authLimiter   *limiter
	writeLimiter  *limiter
	streamMu      sync.Mutex
	streams       map[string]int
}

// New returns a Server over an opened store. allowedOrigins limits which browser
// origins may read the API; an empty list falls back to the loopback origins a
// local operator UI uses. The caller owns the store's lifetime; New does not
// close it.
func New(store *sqlite.Store, dbPath string, allowedOrigins ...string) *Server {
	if len(allowedOrigins) == 0 {
		allowedOrigins = []string{
			"http://localhost:5173", "http://127.0.0.1:5173",
			"http://localhost:4173", "http://127.0.0.1:4173",
		}
	}
	return &Server{
		store: store, dbPath: dbPath, origins: allowedOrigins,
		bridge: sqlite.NewV4Bridge(store), version: "0.1.0", leasePath: dbPath + ".lock",
		streams: map[string]int{},
		// Login attempts are deliberately tight; authenticated writes are
		// bounded but generous enough for an operator UI's normal burst.
		authLimiter: newLimiter(10, 5), writeLimiter: newLimiter(240, 60),
	}
}

// WithStaticDir serves the built web assets at / with an SPA fallback. The
// directory is validated when the server starts, not per request.
func (s *Server) WithStaticDir(dir string) *Server {
	s.staticDir = dir
	return s
}

// Handler returns the routed HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/runs", s.handleRuns)
	mux.HandleFunc("/api/runs/", s.handleRunDetail)
	if s.authenticator != nil {
		mux.HandleFunc("/api/session", s.handleSession)
	}
	if s.control != nil {
		mux.HandleFunc("/api/targets", s.handleTargets)
		mux.HandleFunc("/api/targets/", s.handleTargetDetail)
		mux.HandleFunc("/api/presets", s.handlePresets)
		mux.HandleFunc("/api/audit", s.handleAudit)
	}
	var handler http.Handler = mux
	if s.staticDir != "" {
		handler = spaHandler(mux, s.staticDir)
	}
	return s.cors(s.security(handler))
}

// spaHandler serves files from a fixed root and falls back to index.html for
// unknown paths so client-side routing works. Requests are confined to root:
// the cleaned request path is re-joined under root and re-checked, and any path
// that would escape (dot segments, encoded traversal, absolute escapes) is
// answered with the SPA shell instead of a file read.
func spaHandler(apiMux *http.ServeMux, root string) http.Handler {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	indexPath := filepath.Join(absRoot, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			apiMux.ServeHTTP(w, r)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if clean == "/" {
			http.ServeFile(w, r, indexPath)
			return
		}
		candidate := filepath.Join(absRoot, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
		// Re-check containment after joining. A path that resolves outside the
		// static root must never be served, even if a symlink or a dot segment
		// slipped past path.Clean.
		rel, relErr := filepath.Rel(absRoot, candidate)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			http.ServeFile(w, r, indexPath)
			return
		}
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			http.ServeFile(w, r, candidate)
			return
		}
		http.ServeFile(w, r, indexPath)
	})
}

// cors answers preflight and echoes only an allow-listed Origin. Credentials
// are allowed explicitly; the wildcard is never used.
func (s *Server) cors(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(s.origins))
	for _, origin := range s.origins {
		allowed[origin] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			_, listed := allowed[origin]
			if listed || s.originAllowed(r, origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				methods := "GET, OPTIONS"
				headers := "Content-Type, Authorization, Last-Event-ID"
				if s.control != nil {
					methods = "GET, POST, PATCH, DELETE, OPTIONS"
					headers = "Content-Type, Authorization, X-CSRF-Token, Last-Event-ID, Idempotency-Key, If-Match"
				}
				w.Header().Set("Access-Control-Allow-Methods", methods)
				w.Header().Set("Access-Control-Allow-Headers", headers)
				w.Header().Set("Access-Control-Expose-Headers", "X-Next-Cursor, X-Has-More, X-Content-SHA256, ETag, Retry-After, X-Request-ID")
			} else if r.Method == http.MethodOptions || isWriteMethod(r.Method) {
				writeErrorCode(w, http.StatusForbidden, "forbidden", "request origin is not allowed")
				return
			}
		}
		if r.Method == http.MethodOptions {
			if origin == "" {
				writeErrorCode(w, http.StatusForbidden, "forbidden", "preflight origin is required")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	mode := "readonly"
	if s.control != nil {
		mode = "control"
	}
	leaseInfo := lease.Info{}
	if s.leasePath != "" {
		leaseInfo = lease.ReadInfo(s.leasePath)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "version": s.version, "mode": mode, "schema": 8,
		"db": s.dbPath, "database": s.dbPath, "lease": leaseInfo,
		"time": time.Now().UTC().Format(time.RFC3339),
	})
}

// runView is the list projection: identity, phase, outcome and board counts.
type runView struct {
	RunID      string `json:"run_id"`
	Phase      string `json:"phase"`
	Outcome    string `json:"outcome,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	TargetID   string `json:"target_id,omitempty"`
	PresetID   string `json:"preset_id,omitempty"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"created_at"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	Claims     int    `json:"claims"`
	Intents    int    `json:"intents"`
	Attempts   int    `json:"attempts"`
	Artifacts  int    `json:"artifacts"`
	Findings   int    `json:"findings"`
	Nodes      int    `json:"nodes"`
	GoalsMet   int    `json:"goals_met"`
	GoalsTotal int    `json:"goals_total"`
	Revision   uint64 `json:"revision"`
	HeadSeq    int64  `json:"head_seq"`
	DurationMS int64  `json:"duration_ms"`
	Live       bool   `json:"live"`
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.startRun(w, r)
		return
	}
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, "GET, POST")
		return
	}
	if s.authenticator != nil {
		if _, ok := requireScope(w, r, auth.ScopeRunsRead); !ok {
			return
		}
	}
	query := r.URL.Query()
	limit, ok := parseLimit(query.Get("limit"), 50, maxListLimit)
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 200")
		return
	}
	ctx := r.Context()
	page, err := s.store.ListRunsPage(ctx, limit, query.Get("cursor"), sqlite.RunFilter{
		Phase: query.Get("phase"), Outcome: query.Get("outcome"),
		TargetID: query.Get("target_id"), Query: query.Get("q"),
	})
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	ids := make([]string, len(page.Runs))
	for i, record := range page.Runs {
		ids[i] = record.ID
	}
	stats, err := s.store.RunStats(ctx, ids)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	views := make([]runView, 0, len(page.Runs))
	seen := make(map[string]struct{}, len(page.Runs))
	for _, record := range page.Runs {
		view := runViewFor(record, stats[record.ID])
		if s.control != nil {
			if sidecar := s.control.Sidecar(); sidecar != nil {
				if index, ok := sidecar.RunIndex(record.ID); ok {
					view.PresetID = index.PresetID
				}
			}
		}
		seen[record.ID] = struct{}{}
		views = append(views, view)
	}
	if s.control != nil && s.control.Sidecar() != nil && query.Get("cursor") == "" {
		for _, index := range s.control.Sidecar().AllRunIndex() {
			if index.Status != workbenchstore.IndexQueued {
				continue
			}
			if _, exists := seen[index.RunID]; exists {
				continue
			}
			view := queuedRunView(index)
			if matchesQueued(view, map[string][]string(query)) {
				views = append([]runView{view}, views...)
			}
		}
		sort.SliceStable(views, func(i, j int) bool { return views[i].CreatedAt > views[j].CreatedAt })
		if len(views) > limit {
			views = views[:limit]
			page.HasMore = true
		}
	}
	writeList(w, views, page.Next, page.HasMore)
}

func runViewFor(record core.RunRecord, stats sqlite.RunStats) runView {
	view := runView{
		RunID: record.ID, Phase: string(record.Phase), Outcome: string(record.Outcome),
		Error: record.Error, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339),
		Claims: stats.Claims, Intents: stats.Intents, Attempts: stats.Attempts,
		Artifacts: stats.Artifacts, Findings: stats.Findings,
		Nodes: stats.Nodes, GoalsMet: stats.GoalsMet, GoalsTotal: stats.GoalsTotal,
		Revision: stats.Revision, HeadSeq: stats.HeadSeq, Live: record.Phase != core.RunPhaseTerminal,
	}
	if record.StartedAt != nil {
		view.StartedAt = record.StartedAt.UTC().Format(time.RFC3339)
	}
	if record.FinishedAt != nil {
		view.FinishedAt = record.FinishedAt.UTC().Format(time.RFC3339)
	}
	if record.StartedAt != nil {
		end := time.Now().UTC()
		if record.FinishedAt != nil {
			end = record.FinishedAt.UTC()
		}
		if end.After(*record.StartedAt) {
			view.DurationMS = end.Sub(*record.StartedAt).Milliseconds()
		}
	}
	if len(record.Spec) > 0 {
		var descriptor struct {
			Task   struct{ ID string } `json:"task"`
			Target struct{ ID string } `json:"target"`
		}
		if err := json.Unmarshal(record.Spec, &descriptor); err == nil {
			view.TaskID, view.TargetID = descriptor.Task.ID, descriptor.Target.ID
		}
	}
	return view
}

// board reconstructs the full validated board, including graph nodes and edges.
// The v4 bridge owns the reconstruction query; this server only reads.
func (s *Server) board(ctx context.Context, runID string) (core.Board, error) {
	return s.bridge.Board(ctx, runID)
}

// handleRunDetail routes /api/runs/<id> and its sub-resources.
func (s *Server) handleRunDetail(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/runs/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "run id is required")
		return
	}
	parts := strings.Split(rest, "/")
	runID := parts[0]
	resource := "summary"
	if len(parts) > 1 {
		resource = parts[1]
	}
	if r.Method == http.MethodPost {
		s.handleRunAction(w, r, runID, resource)
		return
	}
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, "GET")
		return
	}
	if s.authenticator != nil {
		if _, ok := requireScope(w, r, auth.ScopeRunsRead); !ok {
			return
		}
	}
	ctx := r.Context()
	record, err := s.store.GetRun(ctx, runID)
	if err != nil {
		if s.control != nil && s.control.Sidecar() != nil {
			if index, ok := s.control.Sidecar().RunIndex(runID); ok && index.Status == workbenchstore.IndexQueued {
				if resource == "summary" {
					writeJSON(w, http.StatusOK, queuedRunView(index))
					return
				}
				writeErrorCode(w, http.StatusConflict, "run_not_live", "queued run has no journal yet")
				return
			}
		}
		writeErrorCode(w, http.StatusNotFound, codeNotFound, fmt.Sprintf("run %q not found", runID))
		return
	}
	switch resource {
	case "summary":
		stats, err := s.store.RunStats(ctx, []string{runID})
		if err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, runViewFor(record, stats[runID]))
	case "state":
		state, err := s.bridge.State(ctx, runID)
		if err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, state)
	case "graph":
		s.handleGraph(w, r, runID)
	case "board":
		board, err := s.board(ctx, runID)
		if err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, board)
	case "events":
		s.handleEvents(w, r, runID)
	case "logs":
		s.handleLogs(w, r, runID)
	case "verdict":
		verdict, err := s.store.GetVerdict(ctx, runID)
		if err != nil {
			// A run that never reached verification has no verdict row; that is
			// a normal state, not an error, so answer with null.
			writeJSON(w, http.StatusOK, nil)
			return
		}
		writeJSON(w, http.StatusOK, verdict)
	case "artifacts":
		s.handleArtifacts(w, r, runID, parts[1:])
	case "chain":
		s.handleChain(w, r, runID)
	case "report":
		s.handleReport(w, r, record)
	case "stream":
		s.handleStream(w, r, runID)
	case "provenance":
		s.handleProvenance(w, r, runID)
	case "audit":
		if s.control == nil {
			writeErrorCode(w, http.StatusNotFound, codeNotFound, "audit is unavailable")
			return
		}
		if _, ok := requireScope(w, r, auth.ScopeAuditRead); !ok {
			return
		}
		s.writeAuditPage(w, r, runID)
	default:
		writeErrorCode(w, http.StatusNotFound, codeNotFound, fmt.Sprintf("unknown resource %q", resource))
	}
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request, runID string) {
	board, err := s.board(r.Context(), runID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	maxNodes, ok := parseLimit(r.URL.Query().Get("max_nodes"), defaultGraphNodes, maxGraphNodes)
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "max_nodes must be between 1 and 2000")
		return
	}
	nodes := board.Nodes
	truncated := false
	if len(nodes) > maxNodes {
		nodes = nodes[:maxNodes]
		truncated = true
	}
	edges := board.Edges
	if truncated {
		present := make(map[string]struct{}, len(nodes))
		for _, node := range nodes {
			present[node.ID] = struct{}{}
		}
		kept := make([]core.Edge, 0, len(edges))
		for _, edge := range edges {
			if _, ok := present[edge.From]; !ok {
				continue
			}
			if _, ok := present[edge.To]; !ok {
				continue
			}
			kept = append(kept, edge)
		}
		edges = kept
	}
	goalsTotal := 0
	for _, node := range board.Nodes {
		if node.Kind == core.NodeGoal {
			goalsTotal++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": runID, "revision": board.Revision,
		"nodes": nodes, "edges": edges,
		"goals_met": board.GoalsMet(), "goals_total": goalsTotal, "truncated": truncated,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, runID string) {
	query := r.URL.Query()
	limit, ok := parseLimit(query.Get("limit"), 500, maxEventLimit)
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 2000")
		return
	}
	after := parseSequence(query.Get("after"))
	events, more, err := s.store.ListEventsPage(r.Context(), runID, after, limit)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	next := ""
	if more && len(events) > 0 {
		next = strconv.FormatInt(events[len(events)-1].Seq, 10)
	}
	writeList(w, events, next, more)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, runID string) {
	query := r.URL.Query()
	limit, ok := parseLimit(query.Get("limit"), 500, maxEventLimit)
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 2000")
		return
	}
	after := parseSequence(query.Get("after"))
	logs, more, err := s.store.ListLogsPage(r.Context(), runID, after, limit, query.Get("stream"))
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	next := ""
	if more && len(logs) > 0 {
		next = strconv.FormatInt(logs[len(logs)-1].Seq, 10)
	}
	writeList(w, logs, next, more)
}
