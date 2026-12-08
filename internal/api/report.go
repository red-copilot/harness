package api

import (
	"context"
	"net/http"
	"strings"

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
	var state *core.State
	if stored, err := s.bridge.State(ctx, record.ID); err == nil {
		state = &stored
	}
	var manifest *core.Manifest
	if stored, err := s.bridge.Manifest(ctx, record.ID); err == nil {
		manifest = &stored
	}
	input := report.BuildInput(record, board, s.journalRecords(ctx, record.ID), verdict, state, manifest,
		s.bridge.VerifyChain(ctx, record.ID) == nil)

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

// journalRecords returns the persisted journal so the report can recover what
// the verdicts table does not store (the evidence level and per-claim entries).
// A read failure yields no records: the report then falls back to needs_review.
func (s *Server) journalRecords(ctx context.Context, runID string) []core.Record {
	records, err := s.bridge.Events(ctx, runID, 0)
	if err != nil {
		return nil
	}
	return records
}
