package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/internal/report"
)

// handleReport renders a Run report on demand. It never persists the report.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request, record core.RunRecord) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}
	if format != "md" && format != "markdown" && format != "json" {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "format must be md or json")
		return
	}
	ctx := r.Context()
	board, err := s.board(ctx, record.ID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	var verdict *core.VerdictRecord
	if stored, err := s.store.GetVerdict(ctx, record.ID); err == nil {
		copy := stored
		verdict = &copy
	}
	chain := report.ChainStatus{}
	if state, err := s.bridge.State(ctx, record.ID); err == nil {
		chain.HeadSeq, chain.HeadHash = state.HeadSeq, state.HeadHash
		chain.Records = int(state.HeadSeq)
	}
	chain.OK = s.bridge.VerifyChain(ctx, record.ID) == nil
	if !chain.OK {
		chain.Error = "journal chain verification failed"
	}
	input := report.Input{Run: record, Board: board, Verdict: verdict, Chain: chain, GeneratedAt: time.Now().UTC()}

	var body []byte
	switch format {
	case "json":
		body, err = report.JSON(input)
		if err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	default:
		body = report.Markdown(input)
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	}
	if r.URL.Query().Get("download") == "1" {
		extension := "md"
		if format == "json" {
			extension = "json"
		}
		w.Header().Set("Content-Disposition", "attachment; filename=\""+safeDownloadName(record.ID, "run")+"-report."+extension+"\"")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if principal, ok := principalFromContext(r.Context()); ok {
		s.audit(r, principal, "report.export", record.ID, "success", "format="+format)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
