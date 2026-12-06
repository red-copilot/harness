package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
)

func (s *Server) audit(r *http.Request, principal auth.Principal, action, target, outcome, detail string) {
	_ = s.auditStrict(r, principal, action, target, outcome, detail)
}

func (s *Server) auditStrict(r *http.Request, principal auth.Principal, action, target, outcome, detail string) error {
	if s.control == nil {
		return nil
	}
	sidecar := s.control.Sidecar()
	if sidecar == nil {
		return errors.New("workbench sidecar is unavailable")
	}
	_, err := sidecar.AppendAudit(store.AuditEntry{
		Actor: principal.Name, Role: string(principal.Role), Action: action, Target: target,
		RequestID: r.Header.Get("X-Request-ID"), RemoteAddr: r.RemoteAddr,
		Outcome: outcome, Detail: detail,
	})
	return err
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if s.control == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "audit is unavailable")
		return
	}
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, "GET")
		return
	}
	if _, ok := requireScope(w, r, auth.ScopeAuditRead); !ok {
		return
	}
	s.writeAuditPage(w, r, "")
}

func (s *Server) writeAuditPage(w http.ResponseWriter, r *http.Request, runID string) {
	after := parseSequence(r.URL.Query().Get("after"))
	limit, ok := parseLimit(r.URL.Query().Get("limit"), 500, maxEventLimit)
	if !ok {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 2000")
		return
	}
	entries := s.control.Sidecar().ListAudit(store.AuditFilter{
		After: after, Limit: limit, Actor: r.URL.Query().Get("actor"),
		Action: r.URL.Query().Get("action"), RunID: runID,
	})
	next := ""
	more := len(entries) == limit
	if more {
		next = strconv.FormatInt(entries[len(entries)-1].Seq, 10)
	}
	writeList(w, entries, next, more)
}
