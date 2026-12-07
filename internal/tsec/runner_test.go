package tsec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestRunnerRejectsConcurrencyAbovePlatformLimit(t *testing.T) {
	_, err := NewRunner(RunnerConfig{Platform: &fakePlatform{}, Harness: &fakeHarness{}, Concurrency: 4})
	if err == nil || !strings.Contains(err.Error(), "between 1 and 3") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunnerDryRunDoesNotStartOrCreate(t *testing.T) {
	platform := &fakePlatform{}
	harness := &fakeHarness{}
	runner, err := NewRunner(RunnerConfig{Platform: platform, Harness: harness, DryRun: true, Hint: true})
	if err != nil {
		t.Fatal(err)
	}
	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-001", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ChallengeCode != "WEB-001" {
		t.Fatalf("results = %+v", results)
	}
	if platform.starts() != 0 || harness.calls() != 0 {
		t.Fatalf("dry-run made writes: starts=%d harness calls=%d", platform.starts(), harness.calls())
	}
}

func TestRunnerBoundsConcurrencyAndCompletes(t *testing.T) {
	platform := &fakePlatform{correct: true}
	harness := &fakeHarness{dispatchDelay: 20 * time.Millisecond}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Concurrency: 2, Once: true,
		WorkerTimeout: time.Second, CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	challenges := []Challenge{
		{UniqueCode: "WEB-001", FlagCount: 1},
		{UniqueCode: "WEB-002", FlagCount: 1},
		{UniqueCode: "WEB-003", FlagCount: 1},
		{UniqueCode: "WEB-004", FlagCount: 1},
	}
	results, err := runner.Run(context.Background(), challenges)
	if err != nil {
		t.Fatal(err)
	}
	if harness.maxActive() > 2 {
		t.Fatalf("maximum active workers = %d", harness.maxActive())
	}
	if harness.maxActive() < 2 {
		t.Fatalf("workers did not run concurrently: %d", harness.maxActive())
	}
	for _, result := range results {
		if result.ErrorCategory != "" || result.Score != 10 || result.PID != 4242 {
			t.Fatalf("result = %+v", result)
		}
	}
	if platform.closeCount() != len(challenges) {
		t.Fatalf("close count = %d", platform.closeCount())
	}
	if harness.completedCount() != len(challenges) {
		t.Fatalf("completed = %d", harness.completedCount())
	}
}

func TestRunnerFailureCategories(t *testing.T) {
	cases := []struct {
		name      string
		platform  *fakePlatform
		harness   *fakeHarness
		checker   TargetChecker
		timeout   time.Duration
		want      FailureCategory
		wantStart int
	}{
		{
			name: "target unreachable", platform: &fakePlatform{}, harness: &fakeHarness{dispatchDelay: 1},
			checker: func(context.Context, []string, ReachabilityOptions) error {
				return &TargetUnreachableError{Address: "127.0.0.1:1", Err: errors.New("refused")}
			},
			want: FailureTargetUnreachable, wantStart: 2,
		},
		{
			name: "no flag", platform: &fakePlatform{}, harness: &fakeHarness{noFlags: true},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureNoFlag, wantStart: 2,
		},
		{
			name: "submit rejected", platform: &fakePlatform{correct: false}, harness: &fakeHarness{},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureSubmitRejected, wantStart: 1,
		},
		{
			name: "worker timeout", platform: &fakePlatform{}, harness: &fakeHarness{blockDispatch: true},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			timeout: 10 * time.Millisecond, want: FailureTimeout, wantStart: 2,
		},
		{
			name: "api error", platform: &fakePlatform{}, harness: &fakeHarness{createErr: errors.New("server unavailable")},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureAPIError, wantStart: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Second
			}
			runner, err := NewRunner(RunnerConfig{
				Platform: tc.platform, Harness: tc.harness, Once: true,
				WorkerTimeout: timeout, TargetWait: 20 * time.Millisecond,
				CheckTargets: tc.checker,
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-001", FlagCount: 1}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result) != 1 || result[0].ErrorCategory != tc.want {
				t.Fatalf("result = %+v", result)
			}
			if tc.platform.starts() != tc.wantStart {
				t.Fatalf("starts = %d, want %d", tc.platform.starts(), tc.wantStart)
			}
			if tc.platform.closeCount() != tc.wantStart {
				t.Fatalf("closes = %d, want %d", tc.platform.closeCount(), tc.wantStart)
			}
		})
	}
}

func TestRunnerDoesNotRetryTerminalTSecState(t *testing.T) {
	platform := &fakePlatform{startErr: &APIError{Status: http.StatusConflict, Code: ErrorInvalidState, Message: "task ended"}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: &fakeHarness{}, Once: true,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-001", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ErrorCategory != FailureAPIError {
		t.Fatalf("results = %+v", results)
	}
	if platform.starts() != 1 {
		t.Fatalf("terminal state was retried: starts=%d", platform.starts())
	}
}

func TestRunnerResultFileIsTokenFree(t *testing.T) {
	t.Setenv("BENCHMARK_TOKEN", "do-not-persist-this-token")
	path := filepath.Join(t.TempDir(), "results.json")
	platform := &fakePlatform{correct: true}
	harness := &fakeHarness{}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true, ResultFile: path,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-001", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Flag != "flag{WEB-001}" {
		t.Fatalf("results = %+v", results)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("result file mode = %04o", info.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), os.Getenv("BENCHMARK_TOKEN")) {
		t.Fatalf("result file leaked token: %s", body)
	}
	var decoded []Result
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].ChallengeCode != "WEB-001" {
		t.Fatalf("decoded = %+v", decoded)
	}
	for _, key := range []string{`"challenge_code"`, `"flag"`, `"score"`, `"duration_ms"`, `"pid"`} {
		if !strings.Contains(string(body), key) {
			t.Fatalf("result missing %s: %s", key, body)
		}
	}
}

type fakePlatform struct {
	mu          sync.Mutex
	startCount  int
	closeCountN int
	correct     bool
	startErr    error
}

func (p *fakePlatform) ListChallenges(context.Context) ([]Challenge, error) { return nil, nil }
func (p *fakePlatform) Start(context.Context, string) (StartResult, error) {
	p.mu.Lock()
	p.startCount++
	startErr := p.startErr
	p.mu.Unlock()
	if startErr != nil {
		return StartResult{}, startErr
	}
	return StartResult{ContainerAddr: []string{"127.0.0.1:1"}}, nil
}
func (p *fakePlatform) Submit(_ context.Context, code, _ string) (SubmitResult, error) {
	if p.correct {
		return SubmitResult{Correct: true, Awarded: 10, CorrectFlagCount: 1, TotalFlagCount: 1}, nil
	}
	return SubmitResult{Correct: false, TotalFlagCount: 1}, nil
}
func (p *fakePlatform) Hint(context.Context, string) (HintResult, error) {
	hint := "test hint"
	return HintResult{Hint: &hint}, nil
}
func (p *fakePlatform) Close(context.Context, string) (CloseResult, error) {
	p.mu.Lock()
	p.closeCountN++
	p.mu.Unlock()
	return CloseResult{Closed: true}, nil
}
func (p *fakePlatform) starts() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.startCount
}
func (p *fakePlatform) closeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closeCountN
}

type fakeHarness struct {
	mu            sync.Mutex
	active        int
	max           int
	callsN        int
	completed     int
	dispatchDelay time.Duration
	blockDispatch bool
	noFlags       bool
	createErr     error
}

func (h *fakeHarness) CreateProject(_ context.Context, challenge Challenge, _ StartResult) (Project, error) {
	h.mu.Lock()
	h.callsN++
	h.mu.Unlock()
	if h.createErr != nil {
		return Project{}, h.createErr
	}
	return Project{ID: "p-" + challenge.UniqueCode}, nil
}
func (h *fakeHarness) AddHint(context.Context, Project, string) error {
	h.mu.Lock()
	h.callsN++
	h.mu.Unlock()
	return nil
}
func (h *fakeHarness) Dispatch(ctx context.Context, _ Project) (DispatchResult, error) {
	h.mu.Lock()
	h.callsN++
	h.active++
	if h.active > h.max {
		h.max = h.active
	}
	block := h.blockDispatch
	delay := h.dispatchDelay
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.active--
		h.mu.Unlock()
	}()
	if block {
		<-ctx.Done()
		return DispatchResult{PID: 4242}, ctx.Err()
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return DispatchResult{PID: 4242}, ctx.Err()
		case <-timer.C:
		}
	}
	return DispatchResult{PID: 4242}, nil
}
func (h *fakeHarness) Facts(context.Context, Project) ([]protocol.FactView, error) {
	if h.noFlags {
		return []protocol.FactView{{ID: "f-empty", Kind: corev6.FactFinding, Description: "no flag"}}, nil
	}
	return []protocol.FactView{{
		ID: "f-1", Kind: corev6.FactFinding, Description: "captured flag",
		Payload: json.RawMessage(`{"flag":"flag{WEB-001}"}`),
	}}, nil
}
func (h *fakeHarness) Complete(context.Context, Project, []string) error {
	h.mu.Lock()
	h.completed++
	h.mu.Unlock()
	return nil
}
func (h *fakeHarness) calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.callsN
}
func (h *fakeHarness) maxActive() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.max
}
func (h *fakeHarness) completedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.completed
}
