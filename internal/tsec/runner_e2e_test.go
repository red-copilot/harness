package tsec

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/platform/protocol"
	platformserver "github.com/red-copilot/harness/platform/server"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

func TestRunnerE2EWithV6Server(t *testing.T) {
	t.Run("correct flag completes project", func(t *testing.T) {
		fixture := newE2EFixture(t, "flag{correct}")
		result := fixture.run(t, "flag{correct}", true)
		if result.ErrorCategory != "" || result.Score != 100 || result.Flag != "flag{correct}" || result.PID <= 0 {
			t.Fatalf("result = %+v", result)
		}
		projection := fixture.projection(t)
		if projection.Project.Status != corev6.ProjectCompleted {
			t.Fatalf("project status = %s", projection.Project.Status)
		}
		if len(projection.Hints) != 1 {
			t.Fatalf("hints = %+v", projection.Hints)
		}
		if fixture.tsec.closeCount() != 1 || fixture.tsec.submitCount() != 1 || fixture.tsec.hintCount() != 1 {
			t.Fatalf("tsec calls close=%d submit=%d hint=%d", fixture.tsec.closeCount(), fixture.tsec.submitCount(), fixture.tsec.hintCount())
		}
	})

	t.Run("incorrect flag does not complete project", func(t *testing.T) {
		fixture := newE2EFixture(t, "flag{correct}")
		result := fixture.run(t, "flag{wrong}", false)
		if result.ErrorCategory != FailureSubmitRejected {
			t.Fatalf("result = %+v", result)
		}
		projection := fixture.projection(t)
		if projection.Project.Status != corev6.ProjectActive {
			t.Fatalf("project status = %s", projection.Project.Status)
		}
		if fixture.tsec.closeCount() != 1 || fixture.tsec.submitCount() != 1 {
			t.Fatalf("tsec calls close=%d submit=%d", fixture.tsec.closeCount(), fixture.tsec.submitCount())
		}
	})
}

func TestTSecWorkerHelper(t *testing.T) {
	if os.Getenv("TSEC_E2E_WORKER") != "1" {
		return
	}
	if os.Getenv("BENCHMARK_TOKEN") != "" {
		_, _ = io.WriteString(os.Stderr, "benchmark token leaked to worker")
		os.Exit(1)
	}
	var task workercontract.Task
	if err := json.NewDecoder(os.Stdin).Decode(&task); err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error())
		os.Exit(1)
	}
	flag := os.Getenv("TSEC_E2E_FLAG")
	result := workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:         corev6.FactFinding,
			Description:  "e2e worker captured " + flag,
			Payload:      json.RawMessage(`{"flag":"` + flag + `"}`),
			EvidenceRefs: []string{"artifact://tsec-e2e/" + task.TaskID},
		}},
		Reason: "e2e worker completed",
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

type e2eFixture struct {
	store     *sqlitev6.Store
	projectID string
	tsec      *fakeTSecAPI
	runner    *Runner
}

func newE2EFixture(t *testing.T, expected string) *e2eFixture {
	t.Helper()
	database, err := sqlitev6.OpenFresh(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database, sqlitev6.WithGoalRule(pentest.New().GoalRule()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	handler, err := platformserver.New(store,
		platformserver.WithToken("admin-token", platformstore.Principal{Actor: "admin-1", Role: protocol.RoleAdmin}),
		platformserver.WithToken("worker-token", platformstore.Principal{Actor: "worker-1", Role: protocol.RoleWorker}),
	)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Client{Transport: recorderTransport{handler: handler}}
	fakeAPI := &fakeTSecAPI{expected: expected}
	tsecClient, err := NewClient("http://tsec.test", "benchmark-secret",
		WithHTTPClient(&http.Client{Transport: recorderTransport{handler: fakeAPI}}),
		WithLimiter(noWaitLimiter{}))
	if err != nil {
		t.Fatal(err)
	}
	workerCommand := strconv.Quote(os.Args[0]) + " -test.run=TestTSecWorkerHelper --"
	workerCommandArgs, err := parseTestCommand(workerCommand)
	if err != nil {
		t.Fatal(err)
	}
	harness, err := NewHTTPHarness(HTTPHarnessConfig{
		ServerURL: "http://harness.test", AdminToken: "admin-token", WorkerToken: "worker-token",
		WorkerActor: "worker-1", WorkerCommand: workerCommandArgs,
		WorkerCapabilities: []string{"reason", "pentest"},
		PackID:             pentest.ID, PackVersion: pentest.Version,
		HTTPClient: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(RunnerConfig{
		Platform: tsecClient, Harness: harness, Once: true, Hint: true, MaxAttempts: 1,
		AttemptBudget: 10 * time.Second, WorkerTimeout: 10 * time.Second, DispatchPoll: 10 * time.Millisecond,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TSEC_E2E_WORKER", "1")
	t.Setenv("BENCHMARK_TOKEN", "benchmark-secret")
	t.Setenv("TSEC_E2E_FLAG", expected)
	return &e2eFixture{store: store, tsec: fakeAPI, runner: runner}
}

func (f *e2eFixture) run(t *testing.T, workerFlag string, _ bool) Result {
	t.Helper()
	t.Setenv("TSEC_E2E_FLAG", workerFlag)
	results, err := f.runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-E2E", Difficulty: "easy", TotalScore: 100, FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	projection, err := f.store.ListProjects(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(projection) != 1 {
		t.Fatalf("projects = %+v", projection)
	}
	f.projectID = projection[0].ID
	return results[0]
}

func (f *e2eFixture) projection(t *testing.T) corev6.Projection {
	t.Helper()
	projection, err := f.store.Projection(context.Background(), f.projectID)
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

type fakeTSecAPI struct {
	mu           sync.Mutex
	expected     string
	submitCountN int
	closeCountN  int
	hintCountN   int
}

func (f *fakeTSecAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get(benchmarkTokenHeader); got != "benchmark-secret" {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/openapi/v1/challenges":
		_, _ = io.WriteString(w, `[{"unique_code":"WEB-E2E","description":"authorized e2e target","difficulty":"easy","level":1,"total_score":100,"flag_count":1,"correct_flag_count":0,"is_completed":false,"container_status":"stopped","container_addr":[]}]`)
	case "/openapi/v1/challenges/start":
		_, _ = io.WriteString(w, `{"unique_code":"WEB-E2E","container_addr":["127.0.0.1:1"]}`)
	case "/openapi/v1/challenges/hint":
		f.mu.Lock()
		f.hintCountN++
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"unique_code":"WEB-E2E","hint":"test hint"}`)
	case "/openapi/v1/challenges/submit":
		var body struct {
			UniqueCode string `json:"unique_code"`
			Flag       string `json:"flag"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.submitCountN++
		correct := body.Flag == f.expected
		f.mu.Unlock()
		if correct {
			_, _ = io.WriteString(w, `{"correct":true,"awarded":100,"cumulative_score":100,"correct_flag_count":1,"total_flag_count":1,"matched_flag_index":0}`)
		} else {
			_, _ = io.WriteString(w, `{"correct":false,"awarded":0,"cumulative_score":0,"correct_flag_count":0,"total_flag_count":1,"matched_flag_index":null}`)
		}
	case "/openapi/v1/challenges/close":
		f.mu.Lock()
		f.closeCountN++
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"unique_code":"WEB-E2E","closed":true}`)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeTSecAPI) submitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.submitCountN
}
func (f *fakeTSecAPI) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closeCountN
}
func (f *fakeTSecAPI) hintCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hintCountN
}

func parseTestCommand(command string) ([]string, error) {
	// The helper command is generated by strconv.Quote and intentionally has
	// no shell expansion.
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return nil, errors.New("empty command")
	}
	executable, err := strconv.Unquote(parts[0])
	if err != nil {
		return nil, err
	}
	return append([]string{executable}, parts[1:]...), nil
}
