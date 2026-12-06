// Package api serves a read-only HTTP view of the harness audit store so an
// operator UI can inspect Runs without opening SQLite directly. It never
// mutates a Run: every handler is a projection of journal state, and the only
// side effect is the read model query itself.
//
// The server deliberately exposes no write endpoint. A Run is advanced by the
// kernel alone; a web UI that could write would be a second control plane for
// the board, which the architecture forbids.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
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

// Server exposes the read-only API over a SQLite audit store.
type Server struct {
	store     *sqlite.Store
	dbPath    string
	origins   []string
	bridge    *sqlite.V4Bridge
	staticDir string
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
	return &Server{store: store, dbPath: dbPath, origins: allowedOrigins, bridge: sqlite.NewV4Bridge(store)}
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
	var handler http.Handler = mux
	if s.staticDir != "" {
		handler = spaHandler(mux, s.staticDir)
	}
	return s.cors(handler)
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

// cors answers preflight and echoes only an allow-listed Origin. The API is
// read-only, but a wildcard would let any page in the operator's browser read
// run data, so the origin set is explicit.
func (s *Server) cors(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(s.origins))
	for _, origin := range s.origins {
		allowed[origin] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			if _, ok := allowed[origin]; ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Last-Event-ID")
				w.Header().Set("Access-Control-Expose-Headers", "X-Next-Cursor, X-Has-More, X-Content-SHA256, ETag")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "read-only API")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "mode": "readonly", "schema": 8,
		"database": s.dbPath, "time": time.Now().UTC().Format(time.RFC3339),
	})
}

// runView is the list projection: identity, phase, outcome and board counts.
type runView struct {
	RunID      string `json:"run_id"`
	Phase      string `json:"phase"`
	Outcome    string `json:"outcome,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	TargetID   string `json:"target_id,omitempty"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"created_at"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
	Claims     int    `json:"claims"`
	Intents    int    `json:"intents"`
	Attempts   int    `json:"attempts"`
	Nodes      int    `json:"nodes"`
	GoalsMet   int    `json:"goals_met"`
	GoalsTotal int    `json:"goals_total"`
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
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
	for _, record := range page.Runs {
		views = append(views, runViewFor(record, stats[record.ID]))
	}
	writeList(w, views, page.Next, page.HasMore)
}

func runViewFor(record core.RunRecord, stats sqlite.RunStats) runView {
	view := runView{
		RunID: record.ID, Phase: string(record.Phase), Outcome: string(record.Outcome),
		Error: record.Error, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339),
		Claims: stats.Claims, Intents: stats.Intents, Attempts: stats.Attempts,
		Nodes: stats.Nodes, GoalsMet: stats.GoalsMet, GoalsTotal: stats.GoalsTotal,
	}
	if record.StartedAt != nil {
		view.StartedAt = record.StartedAt.UTC().Format(time.RFC3339)
	}
	if record.FinishedAt != nil {
		view.FinishedAt = record.FinishedAt.UTC().Format(time.RFC3339)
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
	ctx := r.Context()
	record, err := s.store.GetRun(ctx, runID)
	if err != nil {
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
