package tsec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

const (
	defaultWorkerTimeout = 30 * time.Minute
	defaultDispatchPoll  = 500 * time.Millisecond
	defaultTargetTimeout = 10 * time.Second
	defaultTargetWait    = 60 * time.Second
	maxConcurrency       = 3
)

// Platform is the benchmark control-plane surface used by Runner.
type Platform interface {
	ListChallenges(context.Context) ([]Challenge, error)
	Start(context.Context, string) (StartResult, error)
	Submit(context.Context, string, string) (SubmitResult, error)
	Hint(context.Context, string) (HintResult, error)
	Close(context.Context, string) (CloseResult, error)
}

// Project is the subset of a Red Harness v6 Project needed by Runner.
type Project struct {
	ID          string
	Revision    uint64
	PackID      string
	PackVersion string
}

// DispatchResult reports the worker process identity observed during one
// dispatcher pass. PID is zero when no worker was launched.
type DispatchResult struct {
	PID int
}

// Harness is the Red Harness v6 HTTP orchestration surface used by Runner.
type Harness interface {
	CreateProject(context.Context, Challenge, StartResult) (Project, error)
	AddHint(context.Context, Project, string) error
	Dispatch(context.Context, Project) (DispatchResult, error)
	Facts(context.Context, Project) ([]protocol.FactView, error)
	Complete(context.Context, Project, []string) error
}

// Result is the intentionally small, token-free result record written by the
// benchmark runner.
type Result struct {
	ChallengeCode string          `json:"challenge_code"`
	Flag          string          `json:"flag,omitempty"`
	Score         int             `json:"score"`
	DurationMS    int64           `json:"duration_ms"`
	PID           int             `json:"pid"`
	ErrorCategory FailureCategory `json:"error_category,omitempty"`

	projectID  string
	failureErr error

	difficulty string
	level      int
	totalScore int
	flagCount  int
}

// DryRunDifficulty returns the selection-only difficulty for text output.
func (r Result) DryRunDifficulty() string { return r.difficulty }

// DryRunLevel returns the selection-only level for text output.
func (r Result) DryRunLevel() int { return r.level }

// DryRunTotalScore returns the selection-only score for text output.
func (r Result) DryRunTotalScore() int { return r.totalScore }

// DryRunFlagCount returns the selection-only flag count for text output.
func (r Result) DryRunFlagCount() int { return r.flagCount }

// TargetChecker probes one or more started challenge addresses.
type TargetChecker func(context.Context, []string, ReachabilityOptions) error

// RunnerConfig configures one benchmark sweep.
type RunnerConfig struct {
	Platform      Platform
	Harness       Harness
	Concurrency   int
	Once          bool
	WorkerTimeout time.Duration
	Hint          bool
	DryRun        bool
	RedactFlags   bool
	NoProxy       bool
	TargetTimeout time.Duration
	TargetWait    time.Duration
	ResultFile    string
	Now           func() time.Time
	DispatchPoll  time.Duration
	ProcessID     int
	CheckTargets  TargetChecker
}

// Runner executes filtered TSec challenges through the v6 orchestration API.
type Runner struct {
	config RunnerConfig
}

// NewRunner validates and constructs a Runner.
func NewRunner(config RunnerConfig) (*Runner, error) {
	if config.Concurrency == 0 {
		config.Concurrency = 1
	}
	if config.Concurrency < 1 || config.Concurrency > maxConcurrency {
		return nil, fmt.Errorf("concurrency must be between 1 and %d", maxConcurrency)
	}
	if config.WorkerTimeout <= 0 {
		config.WorkerTimeout = defaultWorkerTimeout
	}
	if config.TargetTimeout <= 0 {
		config.TargetTimeout = defaultTargetTimeout
	}
	if config.TargetWait <= 0 {
		config.TargetWait = defaultTargetWait
	}
	if config.DispatchPoll <= 0 {
		config.DispatchPoll = defaultDispatchPoll
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.CheckTargets == nil {
		config.CheckTargets = CheckTargets
	}
	if config.ProcessID == 0 {
		config.ProcessID = os.Getpid()
	}
	if config.Platform == nil {
		return nil, errors.New("TSec platform client is required")
	}
	if !config.DryRun && config.Harness == nil {
		return nil, errors.New("Red Harness v6 orchestration client is required")
	}
	if config.Hint && config.DryRun {
		// Dry-run must never incur the platform's score penalty.
		config.Hint = false
	}
	if config.ResultFile != "" {
		config.ResultFile = filepath.Clean(config.ResultFile)
	}
	return &Runner{config: config}, nil
}

// Run executes all challenges with bounded concurrency and writes a
// token-free result file when configured.
func (r *Runner) Run(ctx context.Context, challenges []Challenge) ([]Result, error) {
	if r == nil {
		return nil, errors.New("runner is nil")
	}
	if ctx == nil {
		return nil, errors.New("runner context is nil")
	}
	if r.config.DryRun {
		results := make([]Result, 0, len(challenges))
		for _, challenge := range challenges {
			results = append(results, Result{
				ChallengeCode: challenge.UniqueCode,
				difficulty:    challenge.Difficulty,
				level:         challenge.Level,
				totalScore:    challenge.TotalScore,
				flagCount:     challenge.FlagCount,
			})
		}
		if err := r.writeResults(results); err != nil {
			return results, err
		}
		return results, nil
	}

	results := make([]Result, len(challenges))
	sem := make(chan struct{}, r.config.Concurrency)
	var wg sync.WaitGroup
	for i := range challenges {
		challenge := challenges[i]
		if challenge.IsCompleted || (challenge.FlagCount > 0 && challenge.CorrectFlagCount >= challenge.FlagCount) {
			results[i] = Result{ChallengeCode: challenge.UniqueCode}
			continue
		}
		wg.Add(1)
		go func(index int, challenge Challenge) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[index] = Result{
					ChallengeCode: challenge.UniqueCode,
					ErrorCategory: FailureTimeout,
				}
				return
			}
			results[index] = r.runChallenge(ctx, challenge)
		}(i, challenge)
	}
	wg.Wait()
	if err := r.writeResults(results); err != nil {
		return results, err
	}
	return results, nil
}

func (r *Runner) runChallenge(ctx context.Context, challenge Challenge) Result {
	startedAt := r.config.Now()
	final := Result{ChallengeCode: challenge.UniqueCode}
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			final.ErrorCategory = FailureTimeout
			break
		}
		current := r.runAttempt(ctx, challenge)
		final.Flag = current.Flag
		final.Score = current.Score
		final.PID = current.PID
		final.ErrorCategory = current.ErrorCategory
		final.projectID = current.projectID
		final.failureErr = current.failureErr
		if current.ErrorCategory == "" || attempt == 1 || !RetryableFailure(resultFailure(current)) {
			break
		}
	}
	final.DurationMS = r.config.Now().Sub(startedAt).Milliseconds()
	if final.PID == 0 {
		final.PID = r.config.ProcessID
	}
	if r.config.RedactFlags {
		final.Flag = MaskFlag(final.Flag)
	}
	return final
}

func (r *Runner) runAttempt(ctx context.Context, challenge Challenge) Result {
	result := Result{ChallengeCode: challenge.UniqueCode}
	started, err := r.config.Platform.Start(ctx, challenge.UniqueCode)
	if err != nil {
		return failedResult(result, err)
	}
	closeStarted := false
	closeChallenge := func() error {
		if closeStarted {
			return nil
		}
		closeStarted = true
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, closeErr := r.config.Platform.Close(closeCtx, challenge.UniqueCode)
		return closeErr
	}
	defer func() { _ = closeChallenge() }()

	// Challenge containers are often still starting when start returns. Poll
	// until the target is reachable or the wait budget expires.
	targetDeadline := r.config.Now().Add(r.config.TargetWait)
	for {
		targetErr := r.config.CheckTargets(ctx, started.ContainerAddr, ReachabilityOptions{
			NoProxy: r.config.NoProxy,
			Timeout: r.config.TargetTimeout,
		})
		if targetErr == nil {
			break
		}
		if !r.config.Now().Before(targetDeadline) {
			return failedResult(result, targetErr)
		}
		select {
		case <-ctx.Done():
			return failedResult(result, ctx.Err())
		case <-time.After(time.Second):
		}
	}

	var hintText string
	if r.config.Hint {
		hint, hintErr := r.config.Platform.Hint(ctx, challenge.UniqueCode)
		if hintErr != nil {
			return failedResult(result, hintErr)
		}
		if hint.Hint != nil {
			hintText = strings.TrimSpace(*hint.Hint)
		}
	}

	project, err := r.config.Harness.CreateProject(ctx, challenge, started)
	if err != nil {
		return failedResult(result, err)
	}
	result.projectID = project.ID
	if hintText != "" {
		if err := r.config.Harness.AddHint(ctx, project, hintText); err != nil {
			return failedResult(result, err)
		}
	}

	facts, dispatchResult, dispatchErr := r.dispatchUntilFlag(ctx, project)
	result.PID = dispatchResult.PID
	if dispatchErr != nil {
		return failedResult(result, dispatchErr)
	}
	candidates := ExtractFlagsFromFacts(facts)
	if len(candidates) == 0 {
		return failedResult(result, NewFailure(FailureNoFlag, errors.New("worker produced no usable flag")))
	}
	limit := len(candidates)
	if remaining := challenge.FlagCount - challenge.CorrectFlagCount; remaining > 0 && remaining < limit {
		limit = remaining
	}
	candidates = candidates[:limit]

	acceptedFlags := make([]string, 0, len(candidates))
	acceptedSet := make(map[string]struct{}, len(candidates))
	rejected := false
	finalCorrect := challenge.CorrectFlagCount
	score := 0
	for _, candidate := range candidates {
		submitted, submitErr := r.config.Platform.Submit(ctx, challenge.UniqueCode, candidate)
		if submitErr != nil {
			if IsErrorCode(submitErr, ErrorDuplicate) {
				acceptedFlags = append(acceptedFlags, candidate)
				acceptedSet[candidate] = struct{}{}
				if finalCorrect < challenge.FlagCount {
					finalCorrect++
				}
				continue
			}
			result.Flag = strings.Join(acceptedFlags, ",")
			result.Score = score
			return failedResult(result, submitErr)
		}
		if !submitted.Correct {
			rejected = true
			continue
		}
		acceptedFlags = append(acceptedFlags, candidate)
		acceptedSet[candidate] = struct{}{}
		score += submitted.Awarded
		if submitted.CorrectFlagCount > finalCorrect {
			finalCorrect = submitted.CorrectFlagCount
		}
	}
	result.Flag = strings.Join(acceptedFlags, ",")
	result.Score = score
	if len(acceptedFlags) == 0 {
		if rejected {
			return failedResult(result, NewFailure(FailureSubmitRejected, errors.New("TSec rejected candidate flag")))
		}
		return failedResult(result, NewFailure(FailureNoFlag, errors.New("no candidate flag was submitted")))
	}
	if challenge.FlagCount > 0 && finalCorrect < challenge.FlagCount {
		if rejected {
			return failedResult(result, NewFailure(FailureSubmitRejected, errors.New("TSec rejected a candidate flag")))
		}
		return failedResult(result, NewFailure(FailureNoFlag, errors.New("not all challenge flags were found")))
	}

	cited := citedFactIDs(facts, acceptedSet)
	if len(cited) == 0 {
		return failedResult(result, NewFailure(FailureNoFlag, errors.New("accepted flag is not backed by a citable Fact")))
	}
	if err := r.config.Harness.Complete(ctx, project, cited); err != nil {
		return failedResult(result, err)
	}
	if err := closeChallenge(); err != nil {
		return failedResult(result, err)
	}
	return result
}

func (r *Runner) dispatchUntilFlag(ctx context.Context, project Project) ([]protocol.FactView, DispatchResult, error) {
	dispatchCtx, cancel := context.WithTimeout(ctx, r.config.WorkerTimeout)
	defer cancel()
	var result DispatchResult
	for {
		current, err := r.config.Harness.Dispatch(dispatchCtx, project)
		if current.PID != 0 {
			result.PID = current.PID
		}
		if err != nil {
			if errors.Is(dispatchCtx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, result, NewFailure(FailureTimeout, err)
			}
			return nil, result, err
		}
		facts, err := r.config.Harness.Facts(ctx, project)
		if err != nil {
			return nil, result, err
		}
		if len(ExtractFlagsFromFacts(facts)) > 0 || r.config.Once {
			return facts, result, nil
		}
		timer := time.NewTimer(r.config.DispatchPoll)
		select {
		case <-dispatchCtx.Done():
			timer.Stop()
			if errors.Is(dispatchCtx.Err(), context.DeadlineExceeded) {
				return nil, result, NewFailure(FailureTimeout, dispatchCtx.Err())
			}
			return nil, result, dispatchCtx.Err()
		case <-timer.C:
		}
	}
}

func citedFactIDs(facts []protocol.FactView, accepted map[string]struct{}) []string {
	if len(accepted) == 0 {
		return nil
	}
	findings := make([]string, 0)
	fallback := make([]string, 0)
	seen := make(map[string]struct{})
	for _, fact := range facts {
		containsAccepted := false
		for flag := range accepted {
			texts := []string{fact.Description, string(fact.Payload)}
			for _, candidate := range ExtractFlags(texts...) {
				if candidate == flag {
					containsAccepted = true
					break
				}
			}
			if containsAccepted {
				break
			}
		}
		if !containsAccepted {
			continue
		}
		if _, ok := seen[fact.ID]; ok {
			continue
		}
		seen[fact.ID] = struct{}{}
		fallback = append(fallback, fact.ID)
		if fact.Kind == corev6.FactFinding {
			findings = append(findings, fact.ID)
		}
	}
	if len(findings) > 0 {
		return findings
	}
	return fallback
}

func failedResult(result Result, err error) Result {
	if err == nil {
		return result
	}
	result.failureErr = err
	result.ErrorCategory = ClassifyFailure(err)
	return result
}

func resultFailure(result Result) error {
	if result.ErrorCategory == "" {
		return nil
	}
	if result.failureErr != nil {
		return result.failureErr
	}
	return NewFailure(result.ErrorCategory, errors.New(string(result.ErrorCategory)))
}

func (r *Runner) writeResults(results []Result) error {
	if r == nil || r.config.ResultFile == "" {
		return nil
	}
	body, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return fmt.Errorf("encode result file: %w", err)
	}
	body = append(body, '\n')
	dir := filepath.Dir(r.config.ResultFile)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create result directory: %w", err)
		}
	}
	temp, err := os.CreateTemp(dir, ".tsec-results-*")
	if err != nil {
		return fmt.Errorf("create result file: %w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("secure result file: %w", err)
	}
	if _, err := temp.Write(body); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write result file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync result file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close result file: %w", err)
	}
	if err := os.Rename(tempName, r.config.ResultFile); err != nil {
		return fmt.Errorf("publish result file: %w", err)
	}
	return nil
}
