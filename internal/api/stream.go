package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/red-copilot/harness/core"
)

const (
	streamPollInterval = 500 * time.Millisecond
	streamHeartbeat    = 15 * time.Second
	streamBatch        = 500
)

// handleStream streams a Run's journal and logs as Server-Sent Events.
//
// The store is the source of truth: the handler polls forward from a sequence
// cursor, so it works for Runs owned by any process and survives reconnects via
// Last-Event-ID. It clears the response write deadline because the server's
// global WriteTimeout would otherwise kill a long-lived stream.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, runID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "streaming is not supported by this server")
		return
	}
	record, err := s.store.GetRun(r.Context(), runID)
	if err != nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "run not found")
		return
	}
	if principal, ok := principalFromContext(r.Context()); ok {
		s.streamMu.Lock()
		if s.streams[principal.Name] >= 8 {
			s.streamMu.Unlock()
			w.Header().Set("Retry-After", "30")
			writeErrorCode(w, http.StatusTooManyRequests, "rate_limited", "stream connection limit reached")
			return
		}
		s.streams[principal.Name]++
		s.streamMu.Unlock()
		defer func() {
			s.streamMu.Lock()
			s.streams[principal.Name]--
			if s.streams[principal.Name] <= 0 {
				delete(s.streams, principal.Name)
			}
			s.streamMu.Unlock()
		}()
	}

	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	after := parseSequence(r.URL.Query().Get("after"))
	if header := parseSequence(r.Header.Get("Last-Event-ID")); header > after {
		after = header
	}
	logAfter := parseSequence(r.URL.Query().Get("log_after"))

	send := func(event string, id int64, value any) bool {
		data, err := json.Marshal(value)
		if err != nil {
			return false
		}
		if id > 0 {
			if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
				return false
			}
		}
		if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Initial state snapshot.
	if !send("state", 0, stateEvent(record)) {
		return
	}

	poll := func() bool {
		for {
			events, more, err := s.store.ListEventsPage(r.Context(), runID, after, streamBatch)
			if err != nil {
				return false
			}
			for _, event := range events {
				if !send("record", event.Seq, event) {
					return false
				}
				after = event.Seq
			}
			if !more {
				break
			}
		}
		for {
			logs, more, err := s.store.ListLogsPage(r.Context(), runID, logAfter, streamBatch, "")
			if err != nil {
				return false
			}
			for _, entry := range logs {
				if !send("log", entry.Seq, entry) {
					return false
				}
				logAfter = entry.Seq
			}
			if !more {
				break
			}
		}
		return true
	}
	if !poll() {
		return
	}

	ticker := time.NewTicker(streamPollInterval)
	defer ticker.Stop()
	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	lastState := stateEvent(record)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if !poll() {
				return
			}
			current, err := s.store.GetRun(r.Context(), runID)
			if err != nil {
				return
			}
			state := stateEvent(current)
			if state != lastState {
				if !send("state", 0, state) {
					return
				}
				lastState = state
			}
			if current.Phase == core.RunPhaseTerminal {
				// Flush anything written between the poll and the terminal read,
				// then finish; the client stops reconnecting on done.
				if !poll() {
					return
				}
				_ = send("done", 0, map[string]any{
					"run_id": current.ID, "phase": current.Phase, "outcome": current.Outcome,
				})
				return
			}
		}
	}
}

type stateEventView struct {
	RunID   string `json:"run_id"`
	Phase   string `json:"phase"`
	Outcome string `json:"outcome,omitempty"`
	Error   string `json:"error,omitempty"`
}

func stateEvent(record core.RunRecord) string {
	data, _ := json.Marshal(stateEventView{
		RunID: record.ID, Phase: string(record.Phase), Outcome: string(record.Outcome), Error: record.Error,
	})
	return string(data)
}

func parseSequence(raw string) int64 {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0
	}
	return value
}
