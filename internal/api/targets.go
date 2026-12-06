package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
)

type targetRequest struct {
	ID        string   `json:"id,omitempty"`
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Notes     string   `json:"notes,omitempty"`
}

func (s *Server) handleTargets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := requireScope(w, r, auth.ScopeTargetsRead); !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.control.Sidecar().ListTargets())
	case http.MethodPost:
		principal, ok := requireScope(w, r, auth.ScopeTargetWrite)
		if !ok {
			return
		}
		var request targetRequest
		if handleDecodeError(w, decodeBody(w, r, &request)) {
			return
		}
		target := store.Target{ID: request.ID, Name: request.Name, Addresses: request.Addresses, Notes: request.Notes}
		if strings.TrimSpace(target.ID) == "" {
			writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "target id is required")
			return
		}
		if err := s.auditStrict(r, principal, "target.create", target.ID, "requested", ""); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		created, err := s.control.Sidecar().CreateTarget(target)
		if err != nil {
			s.audit(r, principal, "target.create", target.ID, "failure", err.Error())
			s.writeStoreError(w, err)
			return
		}
		s.audit(r, principal, "target.create", target.ID, "success", "target created")
		w.Header().Set("ETag", created.ETag)
		writeJSON(w, http.StatusCreated, created)
	default:
		writeMethodNotAllowed(w, "GET, POST")
	}
}

func (s *Server) handleTargetDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/targets/"), "/")
	if id == "" || strings.Contains(id, "/") {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "target not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if _, ok := requireScope(w, r, auth.ScopeTargetsRead); !ok {
			return
		}
		target, err := s.control.Sidecar().GetTarget(id)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		w.Header().Set("ETag", target.ETag)
		writeJSON(w, http.StatusOK, target)
	case http.MethodPatch:
		principal, ok := requireScope(w, r, auth.ScopeTargetWrite)
		if !ok {
			return
		}
		var request targetRequest
		if handleDecodeError(w, decodeBody(w, r, &request)) {
			return
		}
		if request.ID != "" && request.ID != id {
			writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "target id cannot change")
			return
		}
		ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
		if ifMatch == "" {
			writeErrorCode(w, http.StatusConflict, "conflict", "If-Match is required")
			return
		}
		if err := s.auditStrict(r, principal, "target.update", id, "requested", ""); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		updated, err := s.control.Sidecar().UpdateTarget(id, ifMatch, store.Target{
			ID: id, Name: request.Name, Addresses: request.Addresses, Notes: request.Notes,
		})
		if err != nil {
			s.audit(r, principal, "target.update", id, "failure", err.Error())
			s.writeStoreError(w, err)
			return
		}
		s.audit(r, principal, "target.update", id, "success", "target updated")
		w.Header().Set("ETag", updated.ETag)
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		principal, ok := requireScope(w, r, auth.ScopeTargetWrite)
		if !ok {
			return
		}
		if err := s.auditStrict(r, principal, "target.delete", id, "requested", ""); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		if err := s.control.Sidecar().DeleteTarget(id); err != nil {
			s.audit(r, principal, "target.delete", id, "failure", err.Error())
			s.writeStoreError(w, err)
			return
		}
		s.audit(r, principal, "target.delete", id, "success", "target deleted")
		w.WriteHeader(http.StatusNoContent)
	default:
		writeMethodNotAllowed(w, "GET, PATCH, DELETE")
	}
}

func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, "GET")
		return
	}
	if _, ok := requireScope(w, r, auth.ScopeRunsRead); !ok {
		return
	}
	presets := s.control.Sidecar().Presets()
	views := make([]store.PresetView, 0, len(presets))
	for _, preset := range presets {
		views = append(views, preset.View())
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrValidation):
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErrorCode(w, http.StatusNotFound, codeNotFound, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeErrorCode(w, http.StatusConflict, "conflict", err.Error())
	default:
		// Storage/I/O failures are not caller errors.
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "workbench store request failed")
	}
}
