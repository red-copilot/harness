package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/store/sqlite"
)

func seededHandler(t *testing.T) (http.Handler, *sqlite.Store, string) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	runID, _ := seedRun(t, store)
	return api.New(store, "test.db").Handler(), store, runID
}

func TestRunListFilters(t *testing.T) {
	handler, _, runID := seededHandler(t)
	rec := get(t, handler, "/api/runs?phase=running")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	var runs []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0]["run_id"] != runID {
		t.Fatalf("runs = %v", runs)
	}
	if rec.Header().Get("X-Has-More") != "false" {
		t.Fatalf("X-Has-More = %q", rec.Header().Get("X-Has-More"))
	}

	empty := get(t, handler, "/api/runs?phase=terminal")
	if err := json.Unmarshal(empty.Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("terminal runs = %v, want none", runs)
	}
}

func TestRunListRejectsMalformedCursor(t *testing.T) {
	handler, _, _ := seededHandler(t)
	rec := get(t, handler, "/api/runs?cursor=not-a-cursor")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestEventAndLogPagination(t *testing.T) {
	handler, store, runID := seededHandler(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := store.AppendLog(ctx, core.LogRecord{
			RunID: runID, Stream: "stdout", Time: time.Unix(int64(1_700_000_100+i), 0).UTC(),
			Text: "line",
		}); err != nil {
			t.Fatal(err)
		}
	}

	first := get(t, handler, "/api/runs/"+runID+"/events?limit=2")
	if first.Code != http.StatusOK {
		t.Fatalf("events status = %d body = %s", first.Code, first.Body)
	}
	var events []core.Event
	if err := json.Unmarshal(first.Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if first.Header().Get("X-Has-More") != "true" {
		t.Fatalf("X-Has-More = %q", first.Header().Get("X-Has-More"))
	}
	next := first.Header().Get("X-Next-Cursor")
	if next == "" {
		t.Fatal("missing next cursor")
	}
	second := get(t, handler, "/api/runs/"+runID+"/events?limit=2&after="+next)
	var later []core.Event
	if err := json.Unmarshal(second.Body.Bytes(), &later); err != nil {
		t.Fatal(err)
	}
	if len(later) == 0 || later[0].Seq <= events[len(events)-1].Seq {
		t.Fatalf("second page did not advance: %d", len(later))
	}

	logsFirst := get(t, handler, "/api/runs/"+runID+"/logs?limit=2")
	if logsFirst.Header().Get("X-Has-More") != "true" {
		t.Fatalf("logs X-Has-More = %q", logsFirst.Header().Get("X-Has-More"))
	}
	if rec := get(t, handler, "/api/runs/"+runID+"/logs?limit=9999"); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized limit status = %d", rec.Code)
	}
}

func TestChainVerification(t *testing.T) {
	handler, _, runID := seededHandler(t)
	rec := get(t, handler, "/api/runs/"+runID+"/chain")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	var status struct {
		OK      bool   `json:"ok"`
		HeadSeq uint64 `json:"head_seq"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.OK || status.HeadSeq == 0 {
		t.Fatalf("chain status = %+v", status)
	}
}

func TestArtifactListAndContent(t *testing.T) {
	handler, store, runID := seededHandler(t)
	content := "flag{proof}\n"
	artifact, err := store.Put(context.Background(), core.ArtifactInput{
		RunID: runID, AttemptID: "attempt-1", SessionID: "executor-1",
		Name: "proof.txt", MediaType: "text/plain", Size: int64(len(content)),
		Content: strings.NewReader(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveArtifact(context.Background(), artifact); err != nil {
		t.Fatal(err)
	}

	list := get(t, handler, "/api/runs/"+runID+"/artifacts")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d body = %s", list.Code, list.Body)
	}
	if !strings.Contains(list.Body.String(), artifact.ID) {
		t.Fatalf("artifact missing from list: %s", list.Body)
	}

	inline := get(t, handler, "/api/runs/"+runID+"/artifacts/"+artifact.ID+"/content?inline=1")
	if inline.Code != http.StatusOK {
		t.Fatalf("content status = %d body = %s", inline.Code, inline.Body)
	}
	if inline.Body.String() != content {
		t.Fatalf("content = %q", inline.Body.String())
	}
	if got := inline.Header().Get("X-Content-SHA256"); got != artifact.SHA256 {
		t.Fatalf("sha header = %q", got)
	}
	if got := inline.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("content type = %q", got)
	}

	missing := get(t, handler, "/api/runs/"+runID+"/artifacts/"+strings.Repeat("b", 64))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing artifact status = %d", missing.Code)
	}
}

func TestProvenanceProofEndpoints(t *testing.T) {
	handler, _, runID := seededHandler(t)
	rec := get(t, handler, "/api/runs/"+runID+"/provenance")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body)
	}
	var provenance struct {
		Proofs []struct {
			GoalID     string `json:"goal_id"`
			EvidenceID string `json:"evidence_id"`
		} `json:"proofs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &provenance); err != nil {
		t.Fatal(err)
	}
	if len(provenance.Proofs) != 1 || provenance.Proofs[0].GoalID != "goal" || provenance.Proofs[0].EvidenceID != "fact-1" {
		t.Fatalf("proofs = %+v, want fact-1 proving goal", provenance.Proofs)
	}
}

func TestReportFormats(t *testing.T) {
	handler, _, runID := seededHandler(t)
	md := get(t, handler, "/api/runs/"+runID+"/report?format=md")
	if md.Code != http.StatusOK {
		t.Fatalf("md status = %d body = %s", md.Code, md.Body)
	}
	if !strings.Contains(md.Body.String(), "# 行动报告：") || !strings.Contains(md.Body.String(), runID) {
		t.Fatalf("unexpected markdown: %s", md.Body)
	}
	if strings.Count(md.Body.String(), "  - proves ← ") != 1 || !strings.Contains(md.Body.String(), "- goal（met）：proven\n  - proves ← fact-1") {
		t.Fatalf("unexpected goal proof in markdown: %s", md.Body)
	}
	js := get(t, handler, "/api/runs/"+runID+"/report?format=json")
	var document map[string]any
	if err := json.Unmarshal(js.Body.Bytes(), &document); err != nil {
		t.Fatalf("json report: %v", err)
	}
	if document["run_id"] != runID {
		t.Fatalf("json run_id = %v", document["run_id"])
	}
	if bad := get(t, handler, "/api/runs/"+runID+"/report?format=pdf"); bad.Code != http.StatusBadRequest {
		t.Fatalf("bad format status = %d", bad.Code)
	}
}

func TestGraphTruncation(t *testing.T) {
	handler, _, runID := seededHandler(t)
	rec := get(t, handler, "/api/runs/"+runID+"/graph?max_nodes=1")
	var graph struct {
		Nodes      []core.Node `json:"nodes"`
		Truncated  bool        `json:"truncated"`
		GoalsTotal int         `json:"goals_total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &graph); err != nil {
		t.Fatal(err)
	}
	if len(graph.Nodes) != 1 || !graph.Truncated || graph.GoalsTotal != 1 {
		t.Fatalf("graph = %+v", graph)
	}
}

type streamRecorder struct {
	mu      sync.Mutex
	header  http.Header
	status  int
	body    strings.Builder
	flushed chan struct{}
}

func newStreamRecorder() *streamRecorder {
	return &streamRecorder{header: make(http.Header), flushed: make(chan struct{}, 1)}
}
func (r *streamRecorder) Header() http.Header { return r.header }
func (r *streamRecorder) WriteHeader(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 {
		r.status = status
	}
}
func (r *streamRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(p)
}
func (r *streamRecorder) Flush() {
	select {
	case r.flushed <- struct{}{}:
	default:
	}
}
func (r *streamRecorder) snapshot() (int, string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status, r.header.Get("Content-Type"), r.body.String()
}

func TestStreamEmitsStateAndRecords(t *testing.T) {
	handler, _, runID := seededHandler(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/runs/"+runID+"/stream", nil).WithContext(ctx)
	recorder := newStreamRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(recorder, req)
	}()
	for {
		select {
		case <-recorder.flushed:
			status, contentType, body := recorder.snapshot()
			if status != http.StatusOK || !strings.HasPrefix(contentType, "text/event-stream") {
				t.Fatalf("stream status=%d content type=%q", status, contentType)
			}
			if strings.Contains(body, "event: state") && strings.Contains(body, "event: record") {
				cancel()
				<-done
				return
			}
		case <-ctx.Done():
			status, contentType, body := recorder.snapshot()
			t.Fatalf("stream ended before state+record: status=%d type=%q body=%s", status, contentType, body)
		}
	}
}
