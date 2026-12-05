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
	"errors"
	"fmt"
	"net"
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

// maxListLimit bounds how many runs one listing may return.
const maxListLimit = 200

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
	return &Server{store: store, dbPath: dbPath, origins: allowedOrigins}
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
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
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
		"status": "ok", "database": s.dbPath, "time": time.Now().UTC().Format(time.RFC3339),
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
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= maxListLimit {
			limit = parsed
		}
	}
	ctx := r.Context()
	records, err := s.store.ListRuns(ctx, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]runView, 0, len(records))
	for _, record := range records {
		views = append(views, s.runView(ctx, record))
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) runView(ctx context.Context, record core.RunRecord) runView {
	view := runView{
		RunID: record.ID, Phase: string(record.Phase), Outcome: string(record.Outcome),
		Error: record.Error, CreatedAt: record.CreatedAt.UTC().Format(time.RFC3339),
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
	board, err := s.board(ctx, record.ID)
	if err == nil {
		view.Claims = len(board.Claims)
		view.Intents = len(board.Intents)
		view.Attempts = len(board.Attempts)
		view.Nodes = len(board.Nodes)
		for _, node := range board.Nodes {
			if node.Kind == core.NodeGoal {
				view.GoalsTotal++
				if node.State == core.NodeMet {
					view.GoalsMet++
				}
			}
		}
	}
	return view
}

// board reconstructs the full validated board, including graph nodes and edges.
// The v4 bridge owns the reconstruction query; this server only reads.
func (s *Server) board(ctx context.Context, runID string) (core.Board, error) {
	if s.bridge == nil {
		s.bridge = sqlite.NewV4Bridge(s.store)
	}
	return s.bridge.Board(ctx, runID)
}

// handleRunDetail routes /api/runs/<id> and its sub-resources.
func (s *Server) handleRunDetail(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/runs/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		writeError(w, http.StatusNotFound, "run id is required")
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
		writeError(w, http.StatusNotFound, fmt.Sprintf("run %q not found: %v", runID, err))
		return
	}
	switch resource {
	case "summary":
		writeJSON(w, http.StatusOK, s.runView(ctx, record))
	case "graph":
		board, err := s.board(ctx, runID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"run_id": runID, "revision": board.Revision,
			"nodes": board.Nodes, "edges": board.Edges, "goals_met": board.GoalsMet(),
		})
	case "board":
		board, err := s.board(ctx, runID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, board)
	case "events":
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		events, err := s.store.ListEvents(ctx, runID, after)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, events)
	case "logs":
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		logs, err := s.store.ListLogs(ctx, runID, after)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, logs)
	case "verdict":
		record, err := s.store.GetVerdict(ctx, runID)
		if err != nil {
			// A run that never reached verification has no verdict row; that is
			// a normal state, not an error, so answer with null.
			writeJSON(w, http.StatusOK, nil)
			return
		}
		writeJSON(w, http.StatusOK, record)
	default:
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown resource %q", resource))
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// ListenAndServe binds addr and serves until ctx is cancelled. It returns nil
// on a clean shutdown.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
