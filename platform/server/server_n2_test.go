package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitestore "github.com/red-copilot/harness/platform/store/sqlite"
)

const (
	adminToken    = "test-admin-token"
	consumerToken = "test-consumer-token"
	workerToken   = "test-worker-token"
	readToken     = "test-read-token"
)

type serverTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *serverTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *serverTestClock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delta)
	c.mu.Unlock()
}

type serverFixture struct {
	api   *Server
	store *sqlitestore.Store
	clock *serverTestClock
}

func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()
	database, err := sqlitestore.OpenFresh(t.TempDir() + "/server.db")
	if err != nil {
		t.Fatal(err)
	}
	clock := &serverTestClock{now: time.Unix(1_800_000_000, 0).UTC()}
	store, err := sqlitestore.NewStore(database, sqlitestore.WithClock(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(store,
		WithToken(adminToken, platformstore.Principal{Actor: "admin-1", Role: protocol.RoleAdmin}),
		WithToken(consumerToken, platformstore.Principal{Actor: "consumer-1", Role: protocol.RoleConsumer}),
		WithToken(workerToken, platformstore.Principal{Actor: "worker-1", Role: protocol.RoleWorker}),
		WithToken(readToken, platformstore.Principal{Actor: "read-1", Role: protocol.RoleRead}),
		WithSSEPollInterval(10*time.Millisecond),
	)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &serverFixture{api: api, store: store, clock: clock}
}

func (f *serverFixture) request(t *testing.T, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	f.api.ServeHTTP(recorder, request)
	return recorder
}

func (f *serverFixture) command(t *testing.T, token string, envelope protocol.CommandEnvelope) *httptest.ResponseRecorder {
	t.Helper()
	return f.request(t, http.MethodPost, "/v1/commands", token, envelope)
}

func (f *serverFixture) createProject(t *testing.T) string {
	t.Helper()
	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create"},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "target", Description: "authorized"},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	recorder := f.command(t, adminToken, serverEnvelope(t, protocol.CommandProjectCreate, "", "create", request))
	if recorder.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var result protocol.WriteResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.ProjectID
}

func (f *serverFixture) createFinding(t *testing.T, projectID, commandID string) string {
	t.Helper()
	before, err := f.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "finding"},
	}
	recorder := f.command(t, consumerToken, serverEnvelope(t, protocol.CommandFactCreate, projectID, commandID, request))
	if recorder.Code != http.StatusOK {
		t.Fatalf("fact status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	after, err := f.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for id := range after.Facts {
		if _, existed := before.Facts[id]; !existed {
			return id
		}
	}
	t.Fatal("new fact not found")
	return ""
}

func (f *serverFixture) createIntent(t *testing.T, projectID, factID, commandID string) string {
	t.Helper()
	before, err := f.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            []string{factID}, Kind: domain.IntentExplore, Action: "scan",
	}
	recorder := f.command(t, adminToken, serverEnvelope(t, protocol.CommandIntentCreate, projectID, commandID, request))
	if recorder.Code != http.StatusOK {
		t.Fatalf("intent status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	after, err := f.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for id := range after.Intents {
		if _, existed := before.Intents[id]; !existed {
			return id
		}
	}
	t.Fatal("new intent not found")
	return ""
}

func (f *serverFixture) claim(t *testing.T, projectID, intentID, commandID string, ttl int) protocol.ClaimResult {
	t.Helper()
	request := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID, WorkerID: "worker-1", TTLSeconds: ttl,
	}
	recorder := f.command(t, workerToken, serverEnvelope(t, protocol.CommandIntentClaim, projectID, commandID, request))
	if recorder.Code != http.StatusOK {
		t.Fatalf("claim status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var result protocol.ClaimResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.LeaseToken == "" || result.Fence == 0 || result.ExpiresAt == "" {
		t.Fatalf("claim result = %+v", result)
	}
	return result
}

func TestHTTPAuthRolesAndCompletion(t *testing.T) {
	fixture := newServerFixture(t)
	if recorder := fixture.request(t, http.MethodGet, "/v1/projects", "", nil); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", recorder.Code)
	}
	projectID := fixture.createProject(t)
	factID := fixture.createFinding(t, projectID, "fact-1")
	complete := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "complete-worker"},
		CitedFacts:      []string{factID}, Reason: "worker self-proof",
	}
	if recorder := fixture.command(t, workerToken, serverEnvelope(t, protocol.CommandProjectComplete, projectID, "complete-worker", complete)); recorder.Code != http.StatusForbidden {
		t.Fatalf("worker complete status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	readWrite := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-read"},
		FactProposal:    protocol.FactProposal{Kind: domain.FactFinding, Description: "denied"},
	}
	if recorder := fixture.command(t, readToken, serverEnvelope(t, protocol.CommandFactCreate, projectID, "fact-read", readWrite)); recorder.Code != http.StatusForbidden {
		t.Fatalf("read write status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	complete.CommandID = "complete-consumer"
	recorder := fixture.command(t, consumerToken, serverEnvelope(t, protocol.CommandProjectComplete, projectID, "complete-consumer", complete))
	if recorder.Code != http.StatusOK {
		t.Fatalf("consumer complete status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	project := fixture.request(t, http.MethodGet, "/v1/projects/"+projectID, readToken, nil)
	if project.Code != http.StatusOK || !strings.Contains(project.Body.String(), `"status":"completed"`) {
		t.Fatalf("project read = %d %s", project.Code, project.Body.String())
	}
}

func TestHTTPClaimExpiryAndReaper(t *testing.T) {
	fixture := newServerFixture(t)
	projectID := fixture.createProject(t)
	factID := fixture.createFinding(t, projectID, "fact-1")
	intentID := fixture.createIntent(t, projectID, factID, "intent-1")
	first := fixture.claim(t, projectID, intentID, "claim-1", 2)
	fixture.clock.Advance(3 * time.Second)
	heartbeat := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "heartbeat-expired"},
		IntentID:        intentID, WorkerID: "worker-1", LeaseToken: first.LeaseToken,
		Fence: first.Fence, TTLSeconds: 10,
	}
	recorder := fixture.command(t, workerToken, serverEnvelope(t, protocol.CommandIntentHeartbeat, projectID, "heartbeat-expired", heartbeat))
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), `"code":"stale_fence"`) {
		t.Fatalf("expired heartbeat = %d %s", recorder.Code, recorder.Body.String())
	}
	second := fixture.claim(t, projectID, intentID, "claim-2", 2)
	if second.Fence <= first.Fence || second.LeaseToken == first.LeaseToken {
		t.Fatalf("replacement claim = %+v first=%+v", second, first)
	}

	fixture.clock.Advance(3 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.api.RunReaper(ctx, 5*time.Millisecond, nil)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		projection, err := fixture.store.Projection(context.Background(), projectID)
		if err != nil {
			t.Fatal(err)
		}
		if projection.Intents[intentID].State == domain.IntentOpen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reaper did not requeue expired claim")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHTTPReadProjectionExportAndSSE(t *testing.T) {
	fixture := newServerFixture(t)
	projectID := fixture.createProject(t)
	fixture.createFinding(t, projectID, "fact-1")
	paths := []string{
		"/v1/projects", "/v1/projects/" + projectID,
		"/v1/projects/" + projectID + "/graph",
		"/v1/projects/" + projectID + "/facts",
		"/v1/projects/" + projectID + "/intents",
		"/v1/projects/" + projectID + "/hints",
		"/v1/projects/" + projectID + "/events",
		"/v1/projects/" + projectID + "/verify",
		"/v1/projects/" + projectID + "/snapshot",
		"/v1/projects/" + projectID + "/export?format=json",
		"/v1/projects/" + projectID + "/export?format=timeline",
		"/v1/projects/" + projectID + "/export?format=yaml",
	}
	for _, path := range paths {
		recorder := fixture.request(t, http.MethodGet, path, readToken, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := newConcurrentRecorder()
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/projects/"+projectID+"/events/stream?after=0", nil)
	request.Header.Set("Authorization", "Bearer "+readToken)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.api.ServeHTTP(stream, request)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(stream.String(), "event: project.created") {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("SSE did not emit existing event")
		}
		time.Sleep(10 * time.Millisecond)
	}
	hint := protocol.HintCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "hint-live"},
		Body:            "operator hint",
	}
	if recorder := fixture.command(t, consumerToken, serverEnvelope(t, protocol.CommandHintCreate, projectID, "hint-live", hint)); recorder.Code != http.StatusOK {
		t.Fatalf("hint status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	for !strings.Contains(stream.String(), "event: hint.created") {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("SSE did not emit live event")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

type concurrentRecorder struct {
	mu     sync.Mutex
	header http.Header
	status int
	body   bytes.Buffer
}

func newConcurrentRecorder() *concurrentRecorder {
	return &concurrentRecorder{header: make(http.Header)}
}

func (r *concurrentRecorder) Header() http.Header { return r.header }

func (r *concurrentRecorder) WriteHeader(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 {
		r.status = status
	}
}

func (r *concurrentRecorder) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(data)
}

func (r *concurrentRecorder) Flush() {}

func (r *concurrentRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body.String()
}

func serverEnvelope(t *testing.T, typ protocol.CommandType, projectID, commandID string, body any) protocol.CommandEnvelope {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.CommandEnvelope{Type: typ, CommandID: commandID, ProjectID: projectID, Body: encoded}
}
