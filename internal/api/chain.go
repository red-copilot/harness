package api

import (
	"net/http"

	"github.com/red-copilot/harness/internal/report"
)

// handleChain verifies the per-Run journal hash chain and reports the head.
// A verification failure is a 200 with ok=false so the UI can render it; only
// an unreadable Run is an error.
func (s *Server) handleChain(w http.ResponseWriter, r *http.Request, runID string) {
	ctx := r.Context()
	status := report.ChainStatus{}
	state, err := s.bridge.State(ctx, runID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	status.HeadSeq = state.HeadSeq
	status.HeadHash = state.HeadHash
	status.Records = int(state.HeadSeq)
	if err := s.bridge.VerifyChain(ctx, runID); err != nil {
		status.OK = false
		status.Error = err.Error()
	} else {
		status.OK = true
	}
	writeJSON(w, http.StatusOK, status)
}
