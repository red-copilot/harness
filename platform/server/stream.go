package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/red-copilot/harness/platform/protocol"
)

func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("projectID")
	after := uint64(0)
	if header := strings.TrimSpace(r.Header.Get("Last-Event-ID")); header != "" {
		parsed, err := strconv.ParseUint(header, 10, 64)
		if err != nil {
			writeProtocolError(w, invalidError("Last-Event-ID must be a non-negative integer"))
			return
		}
		after = parsed
	}
	if value := r.URL.Query().Get("after"); value != "" {
		parsed, err := parseSequence(value, 0)
		if err != nil {
			writeProtocolError(w, invalidError(err.Error()))
			return
		}
		after = parsed
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeProtocolError(w, protocol.Error{Code: protocol.ErrorInternal, Message: "streaming is unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 1000\n\n")
	flusher.Flush()

	ticker := time.NewTicker(s.ssePoll)
	defer ticker.Stop()
	for {
		events, err := s.executor.Events(r.Context(), projectID, after)
		if err != nil {
			return
		}
		for _, event := range events {
			wire, err := protocol.EventFromDomain(event)
			if err != nil {
				return
			}
			data, err := json.Marshal(wire)
			if err != nil {
				return
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, event.Type, data); err != nil {
				return
			}
			after = event.Seq
		}
		if len(events) > 0 {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

// RunReaper periodically requeues expired claims until the context is done.
func (s *Server) RunReaper(ctx context.Context, interval time.Duration, onError func(error)) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			projects, err := s.executor.ListProjects(ctx, 1_000_000)
			if err != nil {
				if onError != nil {
					onError(err)
				}
				continue
			}
			for _, project := range projects {
				if _, err := s.executor.Reap(ctx, project.ID, "reaper recovered an expired lease"); err != nil && onError != nil {
					onError(err)
				}
			}
		}
	}
}
