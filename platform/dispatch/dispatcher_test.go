package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/dispatch/storeclient"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitestore "github.com/red-copilot/harness/platform/store/sqlite"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Unix(1_800_000_000, 0).UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delta)
	c.mu.Unlock()
}

type syntheticPack struct{}

func (syntheticPack) ID() string      { return "synthetic" }
func (syntheticPack) Version() string { return "1" }
func (syntheticPack) Actions() []domain.Action {
	return []domain.Action{
		{Name: domain.ActionBootstrap},
		{Name: domain.ActionReason, RequiredCapabilities: []string{"reason"}},
		{Name: "scan", RequiredCapabilities: []string{"http"}},
		{Name: "correct", RequiredCapabilities: []string{"reason"}},
	}
}
func (syntheticPack) RenderPrompt(action string, context domain.PromptContext) (string, error) {
	return fmt.Sprintf("%s:%s", action, context.Intent.ID), nil
}
func (syntheticPack) GoalRule() domain.GoalRule {
	return domain.GoalRuleFunc(func(core.Projection, []core.Fact) error { return nil })
}
func (syntheticPack) EvidencePolicy() domain.EvidencePolicy {
	return domain.EvidencePolicyFunc(func(core.FactKind, []string) error { return nil })
}
func (syntheticPack) TargetPolicy() domain.TargetPolicy {
	return domain.TargetPolicyFunc(func(core.Target) error { return nil })
}
func (syntheticPack) RedactionPolicy() domain.RedactionPolicy {
	return domain.RedactionPolicyFunc(func(value string) string { return value })
}

type dispatchFixture struct {
	store   *sqlitestore.Store
	clock   *testClock
	pack    *domain.Registry
	project string
	admin   *storeclient.Client
}

func newDispatchFixture(t *testing.T, clock *testClock) *dispatchFixture {
	t.Helper()
	path := t.TempDir() + "/dispatch.db"
	database, err := sqlitestore.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	var counter atomic.Uint64
	store, err := sqlitestore.NewStore(database,
		sqlitestore.WithClock(clock.Now),
		sqlitestore.WithIDGenerator(func(prefix string) string {
			return fmt.Sprintf("%s-%d", prefix, counter.Add(1))
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	admin, err := storeclient.New(store, platformstore.Principal{Actor: "admin", Role: protocol.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	create := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create-project"},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "lab", Description: "authorized lab"},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	result, err := admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandProjectCreate, "", "create-project", create))
	if err != nil {
		t.Fatal(err)
	}
	registry := domain.NewRegistry()
	if err := registry.Register(syntheticPack{}); err != nil {
		t.Fatal(err)
	}
	return &dispatchFixture{store: store, clock: clock, pack: registry, project: result.ProjectID, admin: admin}
}

func (f *dispatchFixture) workerClient(t *testing.T, id string) *storeclient.Client {
	t.Helper()
	client, err := storeclient.New(f.store, platformstore.Principal{Actor: id, Role: protocol.RoleWorker})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func (f *dispatchFixture) projection(t *testing.T) core.Projection {
	t.Helper()
	projection, err := f.store.Projection(context.Background(), f.project)
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

func (f *dispatchFixture) createIntent(t *testing.T, commandID string, kind core.IntentKind, action string) string {
	return f.createIntentWithPriority(t, commandID, kind, action, nil)
}

func (f *dispatchFixture) createIntentWithPriority(t *testing.T, commandID string, kind core.IntentKind, action string, priority *int) string {
	t.Helper()
	projection := f.projection(t)
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            []string{projection.Project.OriginFactID},
		Kind:            kind,
		Action:          action,
		Priority:        priority,
	}
	if _, err := f.admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentCreate, f.project, commandID, request)); err != nil {
		t.Fatal(err)
	}
	after := f.projection(t)
	for id, intent := range after.Intents {
		if _, existed := projection.Intents[id]; !existed && intent.Action == action {
			return id
		}
	}
	t.Fatalf("created intent %s not found", action)
	return ""
}

// releaseOpen abandons an unclaimed Intent. Abandoning an open direction is a
// policy decision, so it goes through the admin-only abandon command rather than
// the worker lease release.
func (f *dispatchFixture) releaseOpen(t *testing.T, intentID, commandID string) {
	t.Helper()
	request := protocol.IntentAbandonRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID,
		Reason:          "test setup",
	}
	if _, err := f.admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentAbandon, f.project, commandID, request)); err != nil {
		t.Fatal(err)
	}
}

type recordingClient struct {
	base Client
	mu   sync.Mutex
	log  []protocol.CommandType
}

func (c *recordingClient) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	c.mu.Lock()
	c.log = append(c.log, envelope.Type)
	c.mu.Unlock()
	return c.base.Execute(ctx, envelope)
}

func (c *recordingClient) Projection(ctx context.Context, projectID string) (core.Projection, error) {
	return c.base.Projection(ctx, projectID)
}

func (c *recordingClient) Events(ctx context.Context, projectID string, after uint64) ([]core.Event, error) {
	return c.base.Events(ctx, projectID, after)
}

func (c *recordingClient) count(typ protocol.CommandType) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, got := range c.log {
		if got == typ {
			count++
		}
	}
	return count
}

type staleHeartbeatClient struct {
	base Client
}

func (c staleHeartbeatClient) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	if envelope.Type == protocol.CommandIntentHeartbeat {
		return protocol.WriteResult{}, protocol.Error{Code: protocol.ErrorStaleFence, Message: "stale lease"}
	}
	return c.base.Execute(ctx, envelope)
}
func (c staleHeartbeatClient) Projection(ctx context.Context, projectID string) (core.Projection, error) {
	return c.base.Projection(ctx, projectID)
}
func (c staleHeartbeatClient) Events(ctx context.Context, projectID string, after uint64) ([]core.Event, error) {
	return c.base.Events(ctx, projectID, after)
}

func baseConfig(admin Client, packs *domain.Registry, workers []Worker, clock func() time.Time) Config {
	return Config{
		Admin:                 admin,
		Packs:                 packs,
		Workers:               workers,
		PollInterval:          10 * time.Millisecond,
		LeaseTTL:              2 * time.Second,
		HeartbeatInterval:     200 * time.Millisecond,
		StagnationWindow:      time.Second,
		MaxProjectConcurrency: 1,
		MaxWorkerConcurrency:  1,
		Limits:                workercontract.DefaultLimits(),
		Now:                   clock,
	}
}

func resultFor(task workercontract.Task) workercontract.Result {
	return workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		Reason:        "worker result",
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:        core.FactFinding,
			Description: task.Action + " result",
		}},
	}
}

func TestDispatcherBootstrapThenReason(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	workerClient := fixture.workerClient(t, "worker-1")
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	worker := Worker{ID: "worker-1", Capabilities: []string{"reason"}, Client: workerClient, Worker: mock}
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{worker}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	tasks := mock.Tasks()
	if len(tasks) < 2 || tasks[0].Action != domain.ActionBootstrap || tasks[1].Action != domain.ActionReason {
		t.Fatalf("worker actions = %+v", actions(tasks))
	}
	projection := fixture.projection(t)
	bootstraps := 0
	reasons := 0
	for _, intent := range projection.Intents {
		switch intent.Kind {
		case core.IntentBootstrap:
			bootstraps++
		case core.IntentReason:
			reasons++
		}
	}
	if bootstraps != 1 || reasons != 1 {
		t.Fatalf("bootstrap=%d reason=%d intents=%+v", bootstraps, reasons, projection.Intents)
	}
}

func TestDispatcherClaimSelectionUsesOldestIntent(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	oldest := fixture.createIntent(t, "oldest", core.IntentExplore, "scan")
	_ = fixture.createIntent(t, "newest", core.IntentExplore, "scan")
	workerClient := fixture.workerClient(t, "worker-1")
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{ID: "worker-1", Capabilities: []string{"http"}, Client: workerClient, Worker: mock}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	tasks := mock.Tasks()
	if len(tasks) != 1 || tasks[0].IntentID != oldest {
		t.Fatalf("claimed tasks = %+v, want oldest %s", tasks, oldest)
	}
}

func TestDispatcherClaimSelectionUsesPriorityBeforeAge(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	high := 10
	low := 1
	_ = fixture.createIntentWithPriority(t, "old-low", core.IntentExplore, "scan", &low)
	highID := fixture.createIntentWithPriority(t, "new-high", core.IntentExplore, "scan", &high)
	workerClient := fixture.workerClient(t, "worker-1")
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{ID: "worker-1", Capabilities: []string{"http"}, Client: workerClient, Worker: mock}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	tasks := mock.Tasks()
	if len(tasks) != 1 || tasks[0].IntentID != highID {
		t.Fatalf("claimed tasks = %+v, want high-priority intent %s", tasks, highID)
	}
}

func TestDispatcherCapabilityFiltering(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	httpClient := fixture.workerClient(t, "http-worker")
	httpMock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dnsMock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{
		{ID: "dns-worker", Capabilities: []string{"dns"}, Client: fixture.workerClient(t, "dns-worker"), Worker: dnsMock},
		{ID: "http-worker", Capabilities: []string{"http"}, Client: httpClient, Worker: httpMock},
	}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(dnsMock.Tasks()) != 0 {
		t.Fatalf("incompatible worker ran: %+v", dnsMock.Tasks())
	}
	if len(httpMock.Tasks()) != 1 {
		t.Fatalf("compatible worker tasks = %+v", httpMock.Tasks())
	}
	projection := fixture.projection(t)
	if projection.Intents[intentID].State != core.IntentConcluded || projection.Intents[intentID].ClaimedBy != "http-worker" {
		t.Fatalf("intent = %+v", projection.Intents[intentID])
	}
}

func TestDispatcherHeartbeatRenewsLease(t *testing.T) {
	path := t.TempDir() + "/heartbeat.db"
	database, err := sqlitestore.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	baseStore, err := sqlitestore.NewStore(database, sqlitestore.WithClock(time.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = baseStore.Close() })
	admin, err := storeclient.New(baseStore, platformstore.Principal{Actor: "admin", Role: protocol.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	create := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create"},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "lab", Description: "authorized lab"},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	created, err := admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandProjectCreate, "", "create", create))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := baseStore.Projection(context.Background(), created.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	intent := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "scan"},
		From:            []string{projection.Project.OriginFactID},
		Kind:            core.IntentExplore,
		Action:          "scan",
	}
	if _, err := admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentCreate, created.ProjectID, "scan", intent)); err != nil {
		t.Fatal(err)
	}
	registry := domain.NewRegistry()
	if err := registry.Register(syntheticPack{}); err != nil {
		t.Fatal(err)
	}
	workerBase, err := storeclient.New(baseStore, platformstore.Principal{Actor: "worker-1", Role: protocol.RoleWorker})
	if err != nil {
		t.Fatal(err)
	}
	recorder := &recordingClient{base: workerBase}
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		deadline := time.Now().Add(2 * time.Second)
		for recorder.count(protocol.CommandIntentHeartbeat) == 0 {
			if time.Now().After(deadline) {
				return workercontract.Result{}, errors.New("heartbeat was not renewed")
			}
			time.Sleep(5 * time.Millisecond)
		}
		return resultFor(task), nil
	})
	config := baseConfig(admin, registry, []Worker{{ID: "worker-1", Capabilities: []string{"http"}, Client: recorder, Worker: mock}}, time.Now)
	config.LeaseTTL = time.Second
	config.HeartbeatInterval = 10 * time.Millisecond
	dispatcher, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if recorder.count(protocol.CommandIntentHeartbeat) == 0 {
		t.Fatal("heartbeat was not renewed")
	}
	events, err := baseStore.Events(context.Background(), created.ProjectID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var expiries []time.Time
	for _, event := range events {
		if event.Type != core.EventIntentClaimed {
			continue
		}
		var payload core.IntentClaimedPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		expiries = append(expiries, payload.ExpiresAt)
	}
	if len(expiries) < 2 || !expiries[len(expiries)-1].After(expiries[0]) {
		t.Fatalf("lease expiries were not renewed: %+v", expiries)
	}
}

func TestDispatcherStaleHeartbeatDoesNotConclude(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	workerBase := fixture.workerClient(t, "worker-1")
	client := staleHeartbeatClient{base: workerBase}
	mock := workercontract.NewMock(func(ctx context.Context, _ workercontract.Task) (workercontract.Result, error) {
		<-ctx.Done()
		return workercontract.Result{}, ctx.Err()
	})
	config := baseConfig(fixture.admin, fixture.pack, []Worker{{ID: "worker-1", Capabilities: []string{"http"}, Client: client, Worker: mock}}, clock.Now)
	config.HeartbeatInterval = 10 * time.Millisecond
	config.LeaseTTL = time.Second
	dispatcher, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	projection := fixture.projection(t)
	if projection.Intents[intentID].State != core.IntentClaimed {
		t.Fatalf("stale-fenced intent state = %s", projection.Intents[intentID].State)
	}
	if len(projection.Facts) != 2 {
		t.Fatalf("stale worker wrote facts: %+v", projection.Facts)
	}
}

func TestDispatcherReclaimsExpiredClaimAndRejectsOldFence(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	oldClient := fixture.workerClient(t, "old-worker")
	claim := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "old-claim"},
		IntentID:        intentID,
		WorkerID:        "old-worker",
		TTLSeconds:      1,
	}
	if _, err := oldClient.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentClaim, fixture.project, "old-claim", claim)); err != nil {
		t.Fatal(err)
	}
	oldIntent := fixture.projection(t).Intents[intentID]
	clock.Advance(2 * time.Second)
	newMock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "new-worker", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "new-worker"), Worker: newMock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	projection := fixture.projection(t)
	reclaimed := projection.Intents[intentID]
	if reclaimed.State != core.IntentConcluded || reclaimed.ClaimedBy != "new-worker" || reclaimed.Fence <= oldIntent.Fence {
		t.Fatalf("reclaimed intent = %+v old fence=%d", reclaimed, oldIntent.Fence)
	}
	conclude := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "old-conclude"},
		IntentID:        intentID,
		WorkerID:        oldIntent.ClaimedBy,
		LeaseToken:      oldIntent.LeaseToken,
		Fence:           oldIntent.Fence,
		Facts: []protocol.FactProposal{{
			Kind:        core.FactFinding,
			Description: "stale",
		}},
		Reason: "stale worker result",
	}
	if _, err := oldClient.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentConclude, fixture.project, "old-conclude", conclude)); !isCode(err, protocol.ErrorStaleFence) {
		t.Fatalf("old fence error = %v, want stale_fence", err)
	}
}

func TestDispatcherRestartRecoversReleasedWork(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	started := make(chan struct{})
	var once sync.Once
	blockingMock := workercontract.NewMock(func(ctx context.Context, _ workercontract.Task) (workercontract.Result, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return workercontract.Result{}, ctx.Err()
	})
	first, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "old-worker", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "old-worker"), Worker: blockingMock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- first.RunOnce(ctx) }()
	<-started
	cancel()
	<-done
	if got := fixture.projection(t).Intents[intentID].State; got != core.IntentOpen {
		t.Fatalf("intent after dispatcher shutdown = %s, want open", got)
	}
	newMock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	second, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "new-worker", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "new-worker"), Worker: newMock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := second.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	recovered := fixture.projection(t).Intents[intentID]
	if recovered.State != core.IntentConcluded || recovered.ClaimedBy != "new-worker" {
		t.Fatalf("recovered intent = %+v", recovered)
	}
}

func TestDispatcherRecordsStagnationAndCreatesReasonIntent(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	bootstrapID := fixture.createIntent(t, "bootstrap", core.IntentBootstrap, domain.ActionBootstrap)
	fixture.releaseOpen(t, bootstrapID, "release-bootstrap")
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, nil, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	events, err := fixture.store.Events(context.Background(), fixture.project, 0)
	if err != nil {
		t.Fatal(err)
	}
	stagnated := false
	for _, event := range events {
		if event.Type == core.EventProjectStagnated {
			stagnated = true
		}
	}
	if !stagnated {
		t.Fatal("project.stagnated event not recorded")
	}
	projection := fixture.projection(t)
	if projection.Project.Status != core.ProjectActive {
		t.Fatalf("stagnation changed status to %s", projection.Project.Status)
	}
	reasonOpen := false
	for _, intent := range projection.Intents {
		if intent.Kind == core.IntentReason && intent.State == core.IntentOpen {
			reasonOpen = true
		}
	}
	if !reasonOpen {
		t.Fatalf("stagnation did not create open reason intent: %+v", projection.Intents)
	}
}

func TestDispatcherRunsDualWorkersConcurrently(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	fixture.createIntent(t, "scan-1", core.IntentExplore, "scan")
	fixture.createIntent(t, "scan-2", core.IntentExplore, "scan")
	barrier := make(chan struct{})
	var started atomic.Int32
	var once sync.Once
	handler := func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		if started.Add(1) == 2 {
			once.Do(func() { close(barrier) })
		}
		select {
		case <-barrier:
			return resultFor(task), nil
		case <-time.After(2 * time.Second):
			return workercontract.Result{}, errors.New("workers did not run concurrently")
		}
	}
	mockA := workercontract.NewMock(handler)
	mockB := workercontract.NewMock(handler)
	config := baseConfig(fixture.admin, fixture.pack, []Worker{
		{ID: "worker-a", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "worker-a"), Worker: mockA},
		{ID: "worker-b", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "worker-b"), Worker: mockB},
	}, clock.Now)
	config.MaxProjectConcurrency = 2
	dispatcher, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mockA.Tasks())+len(mockB.Tasks()) != 2 {
		t.Fatalf("worker task counts A=%d B=%d", len(mockA.Tasks()), len(mockB.Tasks()))
	}
	concluded := 0
	for _, intent := range fixture.projection(t).Intents {
		if intent.State == core.IntentConcluded {
			concluded++
		}
	}
	if concluded != 2 {
		t.Fatalf("concluded intents = %d", concluded)
	}
}

func actions(tasks []workercontract.Task) []string {
	out := make([]string, len(tasks))
	for i, task := range tasks {
		out[i] = task.Action
	}
	return out
}

func projectionIntentByAction(t *testing.T, store *sqlitestore.Store, projectID, action string) core.Intent {
	t.Helper()
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, intent := range projection.Intents {
		if intent.Action == action {
			return intent
		}
	}
	t.Fatalf("intent action %s not found", action)
	return core.Intent{}
}

func mustEnvelope(t *testing.T, typ protocol.CommandType, projectID, commandID string, body any) protocol.CommandEnvelope {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.CommandEnvelope{Type: typ, ProjectID: projectID, CommandID: commandID, Body: encoded}
}

func TestDispatcherRecordsGoalCandidateWithoutCompletingProject(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return workercontract.Result{
			SchemaVersion: workercontract.SchemaVersion,
			TaskID:        task.TaskID,
			GoalCandidate: &workercontract.GoalCandidate{
				Description:  "goal appears reachable",
				EvidenceRefs: []string{"artifact://candidate"},
			},
		}, nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "worker-1", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	projection := fixture.projection(t)
	if projection.Project.Status != core.ProjectActive {
		t.Fatalf("goal candidate changed project status to %s", projection.Project.Status)
	}
	if projection.Intents[intentID].State != core.IntentConcluded {
		t.Fatalf("intent state = %s", projection.Intents[intentID].State)
	}
	found := false
	for _, fact := range projection.Facts {
		if fact.Kind == workercontract.GoalCandidateFactKind {
			found = true
		}
	}
	if !found {
		t.Fatal("goal candidate fact was not recorded")
	}
}

type proposalRecorder struct {
	count int
}

func (r *proposalRecorder) Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error) {
	r.count++
	return protocol.WriteResult{}, nil
}

func (r *proposalRecorder) Projection(context.Context, string) (core.Projection, error) {
	return core.Projection{}, nil
}

func (r *proposalRecorder) Events(context.Context, string, uint64) ([]core.Event, error) {
	return nil, nil
}

func TestDispatcherRejectsProposalsOutsideThePlanningBoundary(t *testing.T) {
	proposal := workercontract.IntentProposal{
		From:   []string{"f-1"},
		Kind:   core.IntentExplore,
		Action: "scan",
	}
	job := claimedJob{
		pack: syntheticPack{},
		task: workercontract.Task{ProjectID: "p-1", Action: domain.ActionReason},
	}
	planner := &proposalRecorder{}
	dispatcher := &Dispatcher{config: Config{Planner: planner}}
	if err := dispatcher.proposeIntents(context.Background(), job, []workercontract.IntentProposal{proposal}); err != nil {
		t.Fatal(err)
	}
	if planner.count != 1 {
		t.Fatalf("planner calls = %d, want 1", planner.count)
	}

	unknown := proposal
	unknown.Action = "not-declared"
	if err := dispatcher.proposeIntents(context.Background(), job, []workercontract.IntentProposal{unknown}); err == nil {
		t.Fatal("undeclared action was proposed")
	}

	exploreJob := job
	exploreJob.task.Action = "scan"
	if err := dispatcher.proposeIntents(context.Background(), exploreJob, []workercontract.IntentProposal{proposal}); err == nil {
		t.Fatal("non-planning action proposed intents")
	}

	noPlanner := &Dispatcher{config: Config{}}
	if err := noPlanner.proposeIntents(context.Background(), job, []workercontract.IntentProposal{proposal}); err == nil {
		t.Fatal("proposal was accepted without a planner client")
	}
}

func TestDispatcherForwardsPlanningProposalsThroughPlannerRole(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	workerClient := fixture.workerClient(t, "worker-1")
	planner, err := storeclient.New(fixture.store, platformstore.Principal{Actor: "planner", Role: protocol.RolePlanner})
	if err != nil {
		t.Fatal(err)
	}
	plannerRecorder := &recordingClient{base: planner}
	projection, err := fixture.admin.Projection(context.Background(), fixture.project)
	if err != nil {
		t.Fatal(err)
	}
	origin := projection.Project.OriginFactID

	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		if task.Action == domain.ActionBootstrap || task.Action == domain.ActionReason {
			return workercontract.Result{
				SchemaVersion: workercontract.SchemaVersion,
				TaskID:        task.TaskID,
				ConclusionFacts: []workercontract.FactProposal{{
					Kind:        core.FactPlan,
					Description: "planner chose one scan direction",
				}},
				IntentProposals: []workercontract.IntentProposal{{
					From:      []string{origin},
					Kind:      core.IntentExplore,
					Action:    "scan",
					Rationale: "the origin authorizes one bounded scan",
				}},
				Reason: "plan recorded",
			}, nil
		}
		return resultFor(task), nil
	})
	config := baseConfig(fixture.admin, fixture.pack, []Worker{{
		ID: "worker-1", Capabilities: []string{"reason", "http"}, Client: workerClient, Worker: mock,
	}}, clock.Now)
	config.Planner = plannerRecorder
	dispatcher, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := plannerRecorder.count(protocol.CommandIntentPropose); got != 1 {
		t.Fatalf("planner proposals = %d, want 1", got)
	}
	projection = fixture.projection(t)
	var proposed *core.Intent
	for id := range projection.Intents {
		intent := projection.Intents[id]
		if intent.Creator == "planner" {
			copy := intent
			proposed = &copy
		}
	}
	if proposed == nil {
		t.Fatal("planner proposal was not projected")
	}
	if proposed.Action != "scan" || proposed.Kind != core.IntentExplore || proposed.State != core.IntentOpen {
		t.Fatalf("proposed intent = %+v", proposed)
	}

	// The next pass claims the planner-proposed direction and records a normal
	// finding. No operator-authored explore intent was needed.
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	projection = fixture.projection(t)
	foundFinding := false
	for _, fact := range projection.Facts {
		if fact.Kind == core.FactFinding {
			foundFinding = true
		}
	}
	if !foundFinding {
		t.Fatal("planner-proposed explore intent did not produce a finding")
	}
}

func TestDispatcherFailsClosedForUnregisteredPack(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, domain.NewRegistry(), []Worker{{
		ID: "worker-1", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err == nil {
		t.Fatal("unregistered pack was accepted")
	}
	if len(mock.Tasks()) != 0 {
		t.Fatalf("worker ran with unregistered pack: %+v", mock.Tasks())
	}
}

type evidencePack struct{ syntheticPack }

func (evidencePack) EvidencePolicy() domain.EvidencePolicy {
	return domain.EvidencePolicyFunc(func(kind core.FactKind, refs []string) error {
		if kind == core.FactFinding && len(refs) == 0 {
			return errors.New("finding requires evidence")
		}
		return nil
	})
}

func TestDispatcherEnforcesPackEvidencePolicy(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	intentID := fixture.createIntent(t, "scan", core.IntentExplore, "scan")
	registry := domain.NewRegistry()
	if err := registry.Register(evidencePack{}); err != nil {
		t.Fatal(err)
	}
	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	config := baseConfig(fixture.admin, registry, []Worker{{
		ID: "worker-1", Capabilities: []string{"http"}, Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now)
	dispatcher, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err == nil {
		t.Fatal("evidence policy rejection was ignored")
	}
	projection := fixture.projection(t)
	if projection.Intents[intentID].State != core.IntentReleased {
		t.Fatalf("intent state = %s, want released", projection.Intents[intentID].State)
	}
	for _, fact := range projection.Facts {
		if fact.Kind == core.FactFinding {
			t.Fatalf("fact from rejected result persisted: %+v", fact)
		}
	}
}
