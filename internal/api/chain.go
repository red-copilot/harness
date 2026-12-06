package api

import (
	"net/http"
	"time"

	"github.com/red-copilot/harness/internal/report"
)

// handleChain verifies the per-Run journal hash chain and reports the head.
// A verification failure is a 200 with ok=false so the UI can render it; only
// an unreadable Run is an error.
func (s *Server) handleChain(w http.ResponseWriter, r *http.Request, runID string) {
	ctx := r.Context()
	status := report.ChainStatus{RunID: runID}
	state, err := s.bridge.State(ctx, runID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	status.HeadSeq = state.HeadSeq
	status.HeadHash = state.HeadHash
	status.Records = int(state.HeadSeq)
	if manifest, manifestErr := s.bridge.Manifest(ctx, runID); manifestErr == nil {
		status.ManifestDigest, _ = manifest.Digest()
	}
	status.VerifiedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.bridge.VerifyChain(ctx, runID); err != nil {
		status.OK = false
		status.Error = err.Error()
	} else {
		status.OK = true
	}
	if principal, ok := principalFromContext(r.Context()); ok {
		outcome := "success"
		if !status.OK {
			outcome = "failure"
		}
		s.audit(r, principal, "run.chain.verify", runID, outcome, status.Error)
	}
	writeJSON(w, http.StatusOK, status)
}
