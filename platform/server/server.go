package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	"gopkg.in/yaml.v3"
)

const maxCommandBody = 1 << 20

// Server is the authenticated v6 HTTP/JSON and SSE surface.
type Server struct {
	executor    *Executor
	credentials []credential
	packs       PackLister
	mux         *http.ServeMux
	ssePoll     time.Duration
}

// Option configures the server.
type Option func(*Server) error

// WithToken registers one bearer credential. Tokens are never logged.
func WithToken(token string, principal platformstore.Principal) Option {
	return func(server *Server) error {
		if err := validateCredential(token, principal); err != nil {
			return err
		}
		server.credentials = append(server.credentials, credential{
			token: []byte(token), principal: principal,
		})
		return nil
	}
}

// WithSSEPollInterval changes the journal polling interval used by SSE.
func WithSSEPollInterval(interval time.Duration) Option {
	return func(server *Server) error {
		if interval <= 0 {
			return errors.New("SSE poll interval must be positive")
		}
		server.ssePoll = interval
		return nil
	}
}

// New constructs the server and performs explicit crash recovery by requeuing
// claims left by a prior process.
func New(store platformstore.Store, options ...Option) (*Server, error) {
	executor, err := NewExecutor(store)
	if err != nil {
		return nil, err
	}
	server := &Server{
		executor: executor,
		mux:      http.NewServeMux(),
		ssePoll:  250 * time.Millisecond,
	}
	for _, option := range options {
		if option == nil {
			continue
		}
		if err := option(server); err != nil {
			return nil, err
		}
	}
	server.routes()
	if _, err := executor.Recover(context.Background(), "server startup recovered an interrupted lease"); err != nil {
		return nil, fmt.Errorf("recover server claims: %w", err)
	}
	return server, nil
}

// Executor returns the shared transport-neutral command executor.
func (s *Server) Executor() *Executor {
	if s == nil {
		return nil
	}
	return s.executor
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.securityHeaders(w)
	if !strings.HasPrefix(r.URL.Path, "/v1/") {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorNotFound, Message: "not found"})
		return
	}
	principal, ok := s.authenticate(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="harness-v6"`)
		writeProtocolErrorStatus(w, http.StatusUnauthorized, protocol.Error{Code: protocol.ErrorForbidden, Message: "authentication required"})
		return
	}
	ctx := platformstore.WithPrincipal(r.Context(), principal)
	s.mux.ServeHTTP(w, r.WithContext(ctx))
}

func (s *Server) securityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (s *Server) routes() {
	s.mux.HandleFunc("POST /v1/commands", s.handleCommand)
	s.mux.HandleFunc("POST /v1/projects/{projectID}/commands", s.handleProjectCommand)
	s.mux.HandleFunc("GET /v1/packs", s.handlePacks)
	s.mux.HandleFunc("GET /v1/projects", s.handleProjects)
	s.mux.HandleFunc("GET /v1/projects/{projectID}", s.handleProject)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/graph", s.handleGraph)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/facts", s.handleFacts)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/intents", s.handleIntents)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/hints", s.handleHints)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/events", s.handleEvents)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/events/stream", s.handleEventStream)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/verify", s.handleVerify)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/snapshot", s.handleSnapshot)
	s.mux.HandleFunc("GET /v1/projects/{projectID}/export", s.handleExport)
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	s.executeCommand(w, r, "")
}

func (s *Server) handleProjectCommand(w http.ResponseWriter, r *http.Request) {
	s.executeCommand(w, r, r.PathValue("projectID"))
}

func (s *Server) executeCommand(w http.ResponseWriter, r *http.Request, projectID string) {
	var envelope protocol.CommandEnvelope
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCommandBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		writeProtocolError(w, invalidError("decode command: "+err.Error()))
		return
	}
	if err := ensureEOF(decoder); err != nil {
		writeProtocolError(w, invalidError(err.Error()))
		return
	}
	if projectID != "" {
		if envelope.ProjectID != "" && envelope.ProjectID != projectID {
			writeProtocolError(w, invalidError("project_id does not match command path"))
			return
		}
		envelope.ProjectID = projectID
	}
	result, err := s.executor.Execute(r.Context(), envelope)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	if envelope.Type == protocol.CommandIntentClaim {
		claim, err := s.claimResult(r.Context(), envelope.ProjectID, result)
		if err != nil {
			writeProtocolError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, claim)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) claimResult(ctx context.Context, projectID string, result protocol.WriteResult) (protocol.ClaimResult, error) {
	event, err := s.executor.Event(ctx, projectID, result.EventSeq)
	if err != nil {
		return protocol.ClaimResult{}, err
	}
	if event.Type != domain.EventIntentClaimed {
		return protocol.ClaimResult{}, protocol.Error{Code: protocol.ErrorInternal, Message: "claim event is missing"}
	}
	var payload domain.IntentClaimedPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return protocol.ClaimResult{}, protocol.Error{Code: protocol.ErrorInternal, Message: "claim event is malformed"}
	}
	claim := protocol.ClaimResult{
		WriteResult: result, IntentID: payload.IntentID, Fence: payload.Fence,
		LeaseToken: payload.LeaseToken, ExpiresAt: payload.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	if err := claim.Validate(); err != nil {
		return protocol.ClaimResult{}, protocol.Error{Code: protocol.ErrorInternal, Message: "claim result is invalid"}
	}
	return claim, nil
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query().Get("limit"), 100, 1000)
	if err != nil {
		writeProtocolError(w, invalidError(err.Error()))
		return
	}
	projects, err := s.executor.ListProjects(r.Context(), limit)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	views := make([]protocol.ProjectView, 0, len(projects))
	for _, project := range projects {
		view, err := protocol.ProjectViewFromDomain(project)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
			return
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": views})
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	view, err := protocol.ProjectViewFromDomain(projection.Project)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleFacts(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	view, err := protocol.ProjectionViewFromDomain(projection)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
		return
	}
	writeJSON(w, http.StatusOK, view.Facts)
}

func (s *Server) handleIntents(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	view, err := protocol.ProjectionViewFromDomain(projection)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
		return
	}
	writeJSON(w, http.StatusOK, view.Intents)
}

func (s *Server) handleHints(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	view, err := protocol.ProjectionViewFromDomain(projection)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
		return
	}
	writeJSON(w, http.StatusOK, view.Hints)
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	view, err := protocol.ProjectionViewFromDomain(projection)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
		return
	}
	writeJSON(w, http.StatusOK, graphView(view))
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	after, err := parseSequence(r.URL.Query().Get("after"), 0)
	if err != nil {
		writeProtocolError(w, invalidError(err.Error()))
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"), 200, 1000)
	if err != nil {
		writeProtocolError(w, invalidError(err.Error()))
		return
	}
	events, err := s.executor.Events(r.Context(), projectID, after)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	page := protocol.EventPage{}
	for _, event := range events {
		wire, err := protocol.EventFromDomain(event)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "event projection is invalid"})
			return
		}
		page.Events = append(page.Events, wire)
		if len(page.Events) == limit {
			break
		}
	}
	if len(page.Events) > 0 {
		page.NextAfter = page.Events[len(page.Events)-1].Seq
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	if err := s.executor.Verify(r.Context(), projectID); err != nil {
		writeProtocolError(w, err)
		return
	}
	projection, err := s.executor.Projection(r.Context(), projectID)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project_id": projectID, "valid": true, "revision": projection.HeadSeq,
		"head_seq": projection.HeadSeq, "head_hash": projection.HeadHash,
	})
}

type snapshotView struct {
	ProjectID     string           `json:"project_id"`
	SchemaVersion int              `json:"schema_version"`
	Revision      uint64           `json:"revision"`
	HeadSeq       uint64           `json:"head_seq"`
	HeadHash      string           `json:"head_hash"`
	Digest        string           `json:"digest"`
	Events        []protocol.Event `json:"events"`
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	if err := s.executor.Verify(r.Context(), projectID); err != nil {
		writeProtocolError(w, err)
		return
	}
	projection, err := s.executor.Projection(r.Context(), projectID)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	events, err := s.executor.Events(r.Context(), projectID, 0)
	if err != nil {
		writeProtocolError(w, err)
		return
	}
	snapshot := snapshotView{
		ProjectID: projectID, SchemaVersion: domain.SchemaVersion, Revision: projection.HeadSeq,
		HeadSeq: projection.HeadSeq, HeadHash: projection.HeadHash,
	}
	for _, event := range events {
		wire, err := protocol.EventFromDomain(event)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "event projection is invalid"})
			return
		}
		snapshot.Events = append(snapshot.Events, wire)
	}
	snapshot.Digest, err = domain.CommandFingerprint(snapshot.Events)
	if err != nil {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "snapshot digest failed"})
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	projection, err := s.projection(w, r)
	if err != nil {
		return
	}
	format := protocol.ExportFormat(r.URL.Query().Get("format"))
	if format == "" {
		format = protocol.ExportJSON
	}
	switch format {
	case protocol.ExportJSON:
		view, err := protocol.ProjectionViewFromDomain(projection)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
			return
		}
		writeJSON(w, http.StatusOK, view)
	case protocol.ExportTimeline:
		events, err := s.executor.Events(r.Context(), projection.Project.ID, 0)
		if err != nil {
			writeProtocolError(w, err)
			return
		}
		page := protocol.EventPage{}
		for _, event := range events {
			wire, err := protocol.EventFromDomain(event)
			if err != nil {
				writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "event projection is invalid"})
				return
			}
			page.Events = append(page.Events, wire)
		}
		writeJSON(w, http.StatusOK, page)
	case protocol.ExportYAML:
		view, err := protocol.ProjectionViewFromDomain(projection)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "project projection is invalid"})
			return
		}
		encoded, err := yaml.Marshal(view)
		if err != nil {
			writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "encode yaml export"})
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encoded)
	default:
		writeProtocolError(w, invalidError("export format must be yaml, json or timeline"))
	}
}

func (s *Server) projection(w http.ResponseWriter, r *http.Request) (domain.Projection, error) {
	projection, err := s.executor.Projection(r.Context(), r.PathValue("projectID"))
	if err != nil {
		writeProtocolError(w, err)
		return domain.Projection{}, err
	}
	return projection, nil
}

func graphView(view protocol.ProjectionView) map[string]any {
	nodes := make([]map[string]any, 0, len(view.Facts)+len(view.Intents)+len(view.Hints))
	edges := make([]map[string]any, 0)
	for _, fact := range view.Facts {
		nodes = append(nodes, map[string]any{"id": fact.ID, "kind": "fact", "fact_kind": fact.Kind})
	}
	for _, hint := range view.Hints {
		nodes = append(nodes, map[string]any{"id": hint.ID, "kind": "hint", "state": hint.State})
	}
	for _, intent := range view.Intents {
		nodes = append(nodes, map[string]any{"id": intent.ID, "kind": "intent", "intent_kind": intent.Kind, "state": intent.State})
		for _, source := range intent.From {
			edges = append(edges, map[string]any{"from": source.ID, "to": intent.ID, "kind": "source"})
		}
		if intent.To != nil {
			edges = append(edges, map[string]any{"from": intent.ID, "to": intent.To.ID, "kind": "target"})
		}
	}
	return map[string]any{
		"project_id": view.Project.ID, "revision": view.Project.Revision,
		"head_seq": view.HeadSeq, "head_hash": view.HeadHash,
		"nodes": nodes, "edges": edges,
	}
}

func parseLimit(value string, fallback, maximum int) (int, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 || parsed > maximum {
		return 0, fmt.Errorf("limit must be between 1 and %d", maximum)
	}
	return parsed, nil
}

func parseSequence(value string, fallback uint64) (uint64, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, errors.New("after must be a non-negative integer")
	}
	return parsed, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("request must contain one JSON object")
		}
		return fmt.Errorf("decode trailing JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func invalidError(message string) error {
	return protocol.Error{Code: protocol.ErrorInvalidArgument, Message: message}
}

func writeProtocolError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	protocolErr, ok := protocol.AsError(err)
	if !ok {
		protocolErr = protocol.Error{Code: protocol.ErrorInternal, Message: "internal server error"}
	}
	switch protocolErr.Code {
	case protocol.ErrorInvalidArgument:
		status = http.StatusBadRequest
	case protocol.ErrorForbidden:
		status = http.StatusForbidden
	case protocol.ErrorNotFound:
		status = http.StatusNotFound
	case protocol.ErrorConflict, protocol.ErrorStaleFence, protocol.ErrorStaleRevision, protocol.ErrorIdempotentReplay:
		status = http.StatusConflict
	case protocol.ErrorChainInvalid:
		status = http.StatusUnprocessableEntity
	case protocol.ErrorInternal:
		status = http.StatusInternalServerError
		protocolErr = protocol.Error{Code: protocol.ErrorInternal, Message: "internal server error"}
	}
	writeProtocolErrorStatus(w, status, protocolErr)
}

func writeProtocolErrorStatus(w http.ResponseWriter, status int, protocolErr protocol.Error) {
	writeJSON(w, status, protocol.ErrorResponse{Error: protocolErr})
}
