package api

import (
	"net/http"
	"strings"

	"github.com/red-copilot/harness/internal/workbench"
	"github.com/red-copilot/harness/internal/workbench/auth"
)

type cancelRequest struct {
	Reason string `json:"reason,omitempty"`
}

type resumeRequest struct {
	PresetID string `json:"preset_id,omitempty"`
}

type hintRequest struct {
	Text string `json:"text"`
}

func (s *Server) startRun(w http.ResponseWriter, r *http.Request) {
	if s.control == nil {
		writeErrorCode(w, http.StatusMethodNotAllowed, "", "read-only API")
		return
	}
	principal, ok := requireScope(w, r, auth.ScopeRunsWrite)
	if !ok {
		return
	}
	var request workbench.StartRequest
	if handleDecodeError(w, decodeBody(w, r, &request)) {
		return
	}
	if request.IdempotencyKey == "" {
		request.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	} else if header := strings.TrimSpace(r.Header.Get("Idempotency-Key")); header != "" && header != request.IdempotencyKey {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "idempotency key body/header mismatch")
		return
	}
	if err := s.auditStrict(r, principal, "run.start.request", request.TargetID, "requested", "preset="+request.PresetID); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
		return
	}
	result, err := s.control.Start(r.Context(), principal, request)
	if err != nil {
		s.audit(r, principal, "run.start.request", request.TargetID, "failure", "control plane rejected request")
		s.writeControllerError(w, err)
		return
	}
	s.audit(r, principal, "run.start", result.RunID, "accepted", "preset="+request.PresetID+" target="+request.TargetID)
	status := http.StatusCreated
	if result.Reused {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

func (s *Server) handleRunAction(w http.ResponseWriter, r *http.Request, runID, resource string) {
	if s.control == nil {
		writeErrorCode(w, http.StatusMethodNotAllowed, "", "read-only API")
		return
	}
	switch resource {
	case "cancel":
		principal, ok := requireScope(w, r, auth.ScopeRunsWrite)
		if !ok {
			return
		}
		var request cancelRequest
		if r.ContentLength != 0 {
			if handleDecodeError(w, decodeBody(w, r, &request)) {
				return
			}
		}
		if err := s.auditStrict(r, principal, "run.cancel", runID, "requested", "operator requested"); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		if err := s.control.Cancel(r.Context(), runID); err != nil {
			s.audit(r, principal, "run.cancel", runID, "failure", err.Error())
			s.writeControllerError(w, err)
			return
		}
		s.audit(r, principal, "run.cancel", runID, "success", "cancellation recorded")
		writeJSON(w, http.StatusAccepted, map[string]string{"run_id": runID, "status": "cancelling"})
	case "resume":
		principal, ok := requireScope(w, r, auth.ScopeRunsWrite)
		if !ok {
			return
		}
		var request resumeRequest
		if r.ContentLength != 0 {
			if handleDecodeError(w, decodeBody(w, r, &request)) {
				return
			}
		}
		if err := s.auditStrict(r, principal, "run.resume", runID, "requested", "preset="+request.PresetID); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		if err := s.control.Resume(r.Context(), runID, request.PresetID); err != nil {
			s.audit(r, principal, "run.resume", runID, "failure", err.Error())
			s.writeControllerError(w, err)
			return
		}
		s.audit(r, principal, "run.resume", runID, "success", "resume requested")
		writeJSON(w, http.StatusAccepted, map[string]string{"run_id": runID, "status": "resuming"})
	case "hint":
		principal, ok := requireScope(w, r, auth.ScopeHintsWrite)
		if !ok {
			return
		}
		var request hintRequest
		if handleDecodeError(w, decodeBody(w, r, &request)) {
			return
		}
		if strings.TrimSpace(request.Text) == "" {
			writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "hint text is required")
			return
		}
		if err := s.auditStrict(r, principal, "run.hint", runID, "requested", ""); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		if err := s.control.InjectHint(r.Context(), runID, request.Text); err != nil {
			s.audit(r, principal, "run.hint", runID, "failure", err.Error())
			s.writeControllerError(w, err)
			return
		}
		s.audit(r, principal, "run.hint", runID, "success", "hint written")
		writeJSON(w, http.StatusAccepted, map[string]string{"run_id": runID, "status": "hint_queued"})
	case "interrupt":
		principal, ok := requireScope(w, r, auth.ScopeRecovery)
		if !ok {
			return
		}
		var request cancelRequest
		if r.ContentLength != 0 {
			if handleDecodeError(w, decodeBody(w, r, &request)) {
				return
			}
		}
		if err := s.auditStrict(r, principal, "run.interrupt", runID, "requested", "operator requested"); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
			return
		}
		if err := s.control.InterruptRun(r.Context(), runID); err != nil {
			s.audit(r, principal, "run.interrupt", runID, "failure", err.Error())
			s.writeControllerError(w, err)
			return
		}
		s.audit(r, principal, "run.interrupt", runID, "success", "interrupted")
		writeJSON(w, http.StatusOK, map[string]string{"run_id": runID, "status": "interrupted"})
	default:
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "unknown run action")
	}
}

func (s *Server) handleProvenance(w http.ResponseWriter, r *http.Request, runID string) {
	board, err := s.board(r.Context(), runID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	verdict, verdictErr := s.store.GetVerdict(r.Context(), runID)
	var verdictValue any
	authority := ""
	if verdictErr == nil {
		verdictValue = verdict
		authority = string(verdict.Authority)
	}
	proofs := make([]map[string]any, 0)
	for _, edge := range board.Edges {
		if edge.Rel != "proves" {
			continue
		}
		proofs = append(proofs, map[string]any{"goal_id": edge.From, "evidence_id": edge.To})
	}
	chain := map[string]any{"ok": s.bridge.VerifyChain(r.Context(), runID) == nil}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": runID, "authority": authority, "verdict": verdictValue, "proofs": proofs, "chain": chain,
	})
}
