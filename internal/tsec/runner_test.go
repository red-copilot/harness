package tsec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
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

func TestRunnerCollectsEveryFlagWithoutReopeningContainer(t *testing.T) {
	flags := []string{"flag{one}", "flag{two}", "flag{three}", "flag{four}"}
	platform := &fakePlatform{expectedFlags: flagSet(flags...)}
	harness := &fakeHarness{flagBatches: [][]string{
		{flags[0]},
		{flags[1]},
		{flags[2]},
		{flags[3]},
	}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 6, AttemptBudget: 2 * time.Second, WorkerTimeout: time.Second,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-MULTI", FlagCount: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	result := results[0]
	if result.ErrorCategory != "" || result.Attempts != 4 || result.CorrectFlagCount != 4 || result.TotalFlagCount != 4 {
		t.Fatalf("result = %+v", result)
	}
	if !reflect.DeepEqual(result.Flags, flags) || result.Flag != strings.Join(flags, ",") || result.Score != 40 {
		t.Fatalf("flags=%v legacy=%q score=%d", result.Flags, result.Flag, result.Score)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || platform.submitCount() != 4 {
		t.Fatalf("platform starts=%d closes=%d submits=%d", platform.starts(), platform.closeCount(), platform.submitCount())
	}
	if harness.projectCount() != 4 || harness.completedCount() != 1 {
		t.Fatalf("projects=%d completed=%d", harness.projectCount(), harness.completedCount())
	}
	wantContext := [][]string{
		nil,
		{flags[0]},
		{flags[0], flags[1]},
		{flags[0], flags[1], flags[2]},
	}
	if got := harness.createdFlags(); !reflect.DeepEqual(got, wantContext) {
		t.Fatalf("project accepted-flag context = %v, want %v", got, wantContext)
	}
}

func TestRunnerDeduplicatesCandidatesAcrossAttempts(t *testing.T) {
	flags := []string{"flag{one}", "flag{two}"}
	platform := &fakePlatform{expectedFlags: flagSet(flags...)}
	harness := &fakeHarness{flagBatches: [][]string{{flags[0]}, {flags[0]}, {flags[1]}}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 3, AttemptBudget: 2 * time.Second, WorkerTimeout: time.Second,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-DUPLICATE", FlagCount: 2}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != "" || result.Attempts != 3 || !reflect.DeepEqual(result.Flags, flags) {
		t.Fatalf("result = %+v", result)
	}
	if got := platform.submittedFlags(); !reflect.DeepEqual(got, flags) {
		t.Fatalf("submitted = %v, want %v", got, flags)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.projectCount() != 3 {
		t.Fatalf("starts=%d closes=%d projects=%d", platform.starts(), platform.closeCount(), harness.projectCount())
	}
}

func TestRunnerContinuesAfterNoFlagWithoutReopeningContainer(t *testing.T) {
	platform := &fakePlatform{expectedFlags: flagSet("flag{one}")}
	harness := &fakeHarness{flagBatches: [][]string{nil, {"flag{one}"}}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 2, AttemptBudget: 2 * time.Second, WorkerTimeout: time.Second,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-RETRY", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != "" || result.Attempts != 2 || !reflect.DeepEqual(result.Flags, []string{"flag{one}"}) {
		t.Fatalf("result = %+v", result)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.projectCount() != 2 || platform.submitCount() != 1 {
		t.Fatalf("starts=%d closes=%d projects=%d submits=%d", platform.starts(), platform.closeCount(), harness.projectCount(), platform.submitCount())
	}
}

func TestRunnerContinuesAfterWorkerTimeoutWithoutReopeningContainer(t *testing.T) {
	platform := &fakePlatform{expectedFlags: flagSet("flag{one}")}
	harness := &fakeHarness{
		flagBatches:    [][]string{nil, {"flag{one}"}},
		blockOnlyRound: 1,
	}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 2, AttemptBudget: time.Second, WorkerTimeout: 25 * time.Millisecond,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-TIMEOUT-RETRY", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != "" || result.Attempts != 2 || !reflect.DeepEqual(result.Flags, []string{"flag{one}"}) {
		t.Fatalf("result = %+v", result)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.projectCount() != 2 || platform.submitCount() != 1 {
		t.Fatalf("starts=%d closes=%d projects=%d submits=%d", platform.starts(), platform.closeCount(), harness.projectCount(), platform.submitCount())
	}
}

func TestRunnerStopsAtMaxAttemptsWithPartialFlags(t *testing.T) {
	platform := &fakePlatform{expectedFlags: flagSet("flag{one}", "flag{two}", "flag{three}", "flag{four}")}
	harness := &fakeHarness{flagBatches: [][]string{{"flag{one}"}, {"flag{two}"}}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 2, AttemptBudget: 2 * time.Second, WorkerTimeout: time.Second,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-PARTIAL", FlagCount: 4}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != FailureNoFlag || result.Attempts != 2 || result.CorrectFlagCount != 2 || result.TotalFlagCount != 4 {
		t.Fatalf("result = %+v", result)
	}
	if !reflect.DeepEqual(result.Flags, []string{"flag{one}", "flag{two}"}) {
		t.Fatalf("flags = %v", result.Flags)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.projectCount() != 2 {
		t.Fatalf("starts=%d closes=%d projects=%d", platform.starts(), platform.closeCount(), harness.projectCount())
	}
}

func TestRunnerStopsAtAttemptBudgetWithPartialFlags(t *testing.T) {
	platform := &fakePlatform{expectedFlags: flagSet("flag{one}", "flag{two}")}
	harness := &fakeHarness{
		flagBatches:    [][]string{{"flag{one}"}},
		blockFromRound: 2,
	}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		MaxAttempts: 6, AttemptBudget: 150 * time.Millisecond, WorkerTimeout: time.Second,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-BUDGET", FlagCount: 2}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != FailureTimeout || result.Attempts != 2 || result.CorrectFlagCount != 1 || result.TotalFlagCount != 2 {
		t.Fatalf("result = %+v", result)
	}
	if !reflect.DeepEqual(result.Flags, []string{"flag{one}"}) {
		t.Fatalf("flags = %v", result.Flags)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.projectCount() != 2 {
		t.Fatalf("starts=%d closes=%d projects=%d", platform.starts(), platform.closeCount(), harness.projectCount())
	}
}

func TestRunnerSingleFlagStillCompletesInOneAttempt(t *testing.T) {
	platform := &fakePlatform{expectedFlags: flagSet("flag{one}")}
	harness := &fakeHarness{flagBatches: [][]string{{"flag{one}"}}}
	runner, err := NewRunner(RunnerConfig{
		Platform: platform, Harness: harness, Once: true,
		CheckTargets: func(context.Context, []string, ReachabilityOptions) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	results, err := runner.Run(context.Background(), []Challenge{{UniqueCode: "WEB-ONE", FlagCount: 1}})
	if err != nil {
		t.Fatal(err)
	}
	result := results[0]
	if result.ErrorCategory != "" || result.Attempts != 1 || result.Flag != "flag{one}" || !reflect.DeepEqual(result.Flags, []string{"flag{one}"}) {
		t.Fatalf("result = %+v", result)
	}
	if platform.starts() != 1 || platform.closeCount() != 1 || harness.completedCount() != 1 {
		t.Fatalf("starts=%d closes=%d completed=%d", platform.starts(), platform.closeCount(), harness.completedCount())
	}
}

func flagSet(flags ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(flags))
	for _, flag := range flags {
		set[flag] = struct{}{}
	}
	return set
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
			want: FailureTargetUnreachable, wantStart: 1,
		},
		{
			name: "no flag", platform: &fakePlatform{}, harness: &fakeHarness{noFlags: true},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureNoFlag, wantStart: 1,
		},
		{
			name: "submit rejected", platform: &fakePlatform{correct: false}, harness: &fakeHarness{},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureSubmitRejected, wantStart: 1,
		},
		{
			name: "worker timeout", platform: &fakePlatform{}, harness: &fakeHarness{blockDispatch: true},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			timeout: 10 * time.Millisecond, want: FailureTimeout, wantStart: 1,
		},
		{
			name: "api error", platform: &fakePlatform{}, harness: &fakeHarness{createErr: errors.New("server unavailable")},
			checker: func(context.Context, []string, ReachabilityOptions) error { return nil },
			want:    FailureAPIError, wantStart: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Second
			}
			runner, err := NewRunner(RunnerConfig{
				Platform: tc.platform, Harness: tc.harness, Once: true, MaxAttempts: 1,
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
	for _, key := range []string{`"challenge_code"`, `"flag"`, `"flags"`, `"score"`, `"attempts"`, `"correct_flag_count"`, `"total_flag_count"`, `"duration_ms"`, `"pid"`} {
		if !strings.Contains(string(body), key) {
			t.Fatalf("result missing %s: %s", key, body)
		}
	}
}

type fakePlatform struct {
	mu            sync.Mutex
	startCount    int
	closeCountN   int
	submitCountN  int
	submitted     []string
	correct       bool
	startErr      error
	expectedFlags map[string]struct{}
	acceptedFlags map[string]struct{}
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
func (p *fakePlatform) Submit(_ context.Context, _ string, flag string) (SubmitResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.submitCountN++
	p.submitted = append(p.submitted, flag)
	if p.expectedFlags != nil {
		if p.acceptedFlags == nil {
			p.acceptedFlags = make(map[string]struct{})
		}
		total := len(p.expectedFlags)
		if _, ok := p.acceptedFlags[flag]; ok {
			return SubmitResult{}, &APIError{Status: http.StatusConflict, Code: ErrorDuplicate, Message: "flag already submitted"}
		}
		if _, ok := p.expectedFlags[flag]; ok {
			p.acceptedFlags[flag] = struct{}{}
			return SubmitResult{
				Correct: true, Awarded: 10, CorrectFlagCount: len(p.acceptedFlags), TotalFlagCount: total,
			}, nil
		}
		return SubmitResult{Correct: false, CorrectFlagCount: len(p.acceptedFlags), TotalFlagCount: total}, nil
	}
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
func (p *fakePlatform) submitCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.submitCountN
}
func (p *fakePlatform) submittedFlags() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.submitted...)
}

type fakeHarness struct {
	mu               sync.Mutex
	active           int
	max              int
	callsN           int
	projectsN        int
	completed        int
	dispatchDelay    time.Duration
	blockDispatch    bool
	blockFromRound   int
	blockOnlyRound   int
	noFlags          bool
	createErr        error
	flagBatches      [][]string
	nextRound        map[string]int
	projectRounds    map[string]int
	createdFlagLists [][]string
}

func (h *fakeHarness) CreateProject(_ context.Context, challenge Challenge, _ StartResult, foundFlags []string) (Project, error) {
	h.mu.Lock()
	h.callsN++
	h.projectsN++
	if h.nextRound == nil {
		h.nextRound = make(map[string]int)
	}
	if h.projectRounds == nil {
		h.projectRounds = make(map[string]int)
	}
	h.nextRound[challenge.UniqueCode]++
	round := h.nextRound[challenge.UniqueCode]
	project := Project{ID: "p-" + challenge.UniqueCode + "-" + strconv.Itoa(round)}
	h.projectRounds[project.ID] = round
	h.createdFlagLists = append(h.createdFlagLists, append([]string(nil), foundFlags...))
	h.mu.Unlock()
	if h.createErr != nil {
		return Project{}, h.createErr
	}
	return project, nil
}
func (h *fakeHarness) AddHint(context.Context, Project, string) error {
	h.mu.Lock()
	h.callsN++
	h.mu.Unlock()
	return nil
}
func (h *fakeHarness) Dispatch(ctx context.Context, project Project) (DispatchResult, error) {
	h.mu.Lock()
	h.callsN++
	h.active++
	if h.active > h.max {
		h.max = h.active
	}
	block := h.blockDispatch
	if h.blockFromRound > 0 && h.projectRounds[project.ID] >= h.blockFromRound {
		block = true
	}
	if h.blockOnlyRound > 0 && h.projectRounds[project.ID] == h.blockOnlyRound {
		block = true
	}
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
func (h *fakeHarness) Facts(_ context.Context, project Project) ([]protocol.FactView, error) {
	h.mu.Lock()
	noFlags := h.noFlags
	round := h.projectRounds[project.ID]
	hasBatches := h.flagBatches != nil
	var flags []string
	if round > 0 && round <= len(h.flagBatches) {
		flags = append([]string(nil), h.flagBatches[round-1]...)
	}
	h.mu.Unlock()
	if !hasBatches && !noFlags {
		flags = []string{"flag{WEB-001}"}
	}
	if noFlags || len(flags) == 0 {
		return []protocol.FactView{{ID: "f-empty", Kind: corev6.FactFinding, Description: "no flag"}}, nil
	}
	payload, err := json.Marshal(map[string]string{"flags": strings.Join(flags, " ")})
	if err != nil {
		return nil, err
	}
	return []protocol.FactView{{
		ID: "f-" + project.ID, Kind: corev6.FactFinding, Description: "captured flags: " + strings.Join(flags, " "),
		Payload: payload,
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
func (h *fakeHarness) projectCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.projectsN
}
func (h *fakeHarness) createdFlags() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := make([][]string, len(h.createdFlagLists))
	for i := range h.createdFlagLists {
		result[i] = append([]string(nil), h.createdFlagLists[i]...)
	}
	return result
}
