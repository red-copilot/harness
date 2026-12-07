// Command harness-tsec orchestrates authorized TSecBench challenges through a
// Red Harness v6 server without exposing the benchmark credential to workers.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/red-copilot/harness/internal/buildinfo"
	"github.com/red-copilot/harness/internal/tsec"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
)

const defaultServer = "http://127.0.0.1:8080"

var newBenchmarkPlatform = func(config tsec.Config) (tsec.Platform, error) { return tsec.New(config) }

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type options struct {
	server             string
	tokenFile          string
	workerCommand      string
	workerCapabilities stringList
	codes              stringList
	difficulty         string
	minScore           int
	maxScore           int
	limit              int
	concurrency        int
	once               bool
	workerTimeout      time.Duration
	maxAttempts        int
	attemptBudget      time.Duration
	targetTimeout      time.Duration
	targetWait         time.Duration
	hint               bool
	dryRun             bool
	resultFile         string
	redactFlags        bool
	noProxy            bool
	packID             string
	packVersion        string
	jsonOutput         bool
	dispatchPoll       time.Duration
	maxWorkerOutput    int
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	err := runCLI(ctx, args, stdout, stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintf(stderr, "harness-tsec: %v\n", err)
	return 2
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if buildinfo.VersionRequested(args) {
		return buildinfo.WriteVersion(stdout, "harness-tsec")
	}
	opts, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	benchmarkConfig, err := tsec.LoadConfigFromEnv()
	if err != nil {
		return err
	}
	platform, err := newBenchmarkPlatform(benchmarkConfig)
	if err != nil {
		return fmt.Errorf("create TSec client: %w", err)
	}
	challenges, err := platform.ListChallenges(ctx)
	if err != nil {
		return fmt.Errorf("list TSec challenges: %w", err)
	}
	selected := tsec.FilterChallenges(challenges, tsec.ChallengeFilter{
		Codes: opts.codes, Difficulty: opts.difficulty,
		MinScore: opts.minScore, MaxScore: opts.maxScore, Limit: opts.limit,
	})
	if len(selected) == 0 {
		fmt.Fprintln(stderr, "harness-tsec: no challenges matched the selection")
		if opts.jsonOutput {
			if err := writeJSON(stdout, []tsec.Challenge{}); err != nil {
				return err
			}
		}
		if opts.resultFile != "" {
			return writeResultFile(opts.resultFile, []tsec.Result{})
		}
		return nil
	}
	if opts.dryRun {
		if opts.jsonOutput {
			if err := writeJSON(stdout, selected); err != nil {
				return err
			}
		} else {
			printSelectedChallenges(stdout, selected)
		}
		if opts.resultFile != "" {
			results := make([]tsec.Result, 0, len(selected))
			for _, challenge := range selected {
				results = append(results, tsec.Result{ChallengeCode: challenge.UniqueCode})
			}
			return writeResultFile(opts.resultFile, results)
		}
		return nil
	}

	var harness tsec.Harness
	workerCommand, err := v6config.ParseCommandLine(opts.workerCommand)
	if err != nil {
		return fmt.Errorf("--worker-command: %w", err)
	}
	adminToken, workerToken, err := loadHarnessTokens(opts.tokenFile, stderr)
	if err != nil {
		return err
	}
	capabilities := splitCapabilities(opts.workerCapabilities)
	if len(capabilities) == 0 {
		capabilities = defaultCapabilities(opts.packID)
	}
	harness, err = tsec.NewHTTPHarness(tsec.HTTPHarnessConfig{
		ServerURL:            opts.server,
		AdminToken:           adminToken.Token,
		WorkerToken:          workerToken.Token,
		WorkerActor:          workerToken.Actor,
		WorkerCommand:        workerCommand,
		WorkerCapabilities:   capabilities,
		PackID:               opts.packID,
		PackVersion:          opts.packVersion,
		WorkerMaxOutputBytes: opts.maxWorkerOutput,
		WorkerTimeout:        opts.workerTimeout,
	})
	if err != nil {
		return err
	}

	runner, err := tsec.NewRunner(tsec.RunnerConfig{
		Platform:      platform,
		Harness:       harness,
		Concurrency:   opts.concurrency,
		Once:          opts.once,
		WorkerTimeout: opts.workerTimeout,
		MaxAttempts:   opts.maxAttempts,
		AttemptBudget: opts.attemptBudget,
		Hint:          opts.hint,
		DryRun:        false,
		RedactFlags:   opts.redactFlags,
		NoProxy:       opts.noProxy,
		TargetTimeout: opts.targetTimeout,
		TargetWait:    opts.targetWait,
		ResultFile:    opts.resultFile,
		DispatchPoll:  opts.dispatchPoll,
	})
	if err != nil {
		return err
	}
	results, err := runner.Run(ctx, selected)
	if err != nil {
		return err
	}
	if opts.jsonOutput {
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	} else {
		printResults(stdout, results)
	}
	failed := false
	for _, result := range results {
		if result.ErrorCategory != "" {
			failed = true
			break
		}
	}
	if failed && !opts.dryRun {
		return errors.New("one or more challenges failed")
	}
	return nil
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	opts := options{
		server:          defaultServer,
		concurrency:     1,
		workerTimeout:   30 * time.Minute,
		maxAttempts:     6,
		attemptBudget:   30 * time.Minute,
		targetTimeout:   10 * time.Second,
		targetWait:      60 * time.Second,
		packID:          "pentest",
		packVersion:     "1",
		dispatchPoll:    500 * time.Millisecond,
		maxWorkerOutput: 4 << 20,
	}
	flags := flag.NewFlagSet("harness-tsec", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&opts.server, "server", opts.server, "Red Harness v6 server base URL")
	flags.StringVar(&opts.tokenFile, "token-file", "", "Red Harness v6 token file (admin and worker roles, 0600)")
	flags.StringVar(&opts.workerCommand, "worker-command", "", "quoted external worker command")
	flags.Var(&opts.workerCapabilities, "worker-capability", "worker capability (repeatable; defaults derive from pack)")
	flags.Var(&opts.codes, "codes", "challenge code(s), comma-separated or repeatable")
	flags.StringVar(&opts.difficulty, "difficulty", "", "challenge difficulty filter")
	flags.IntVar(&opts.minScore, "min-score", 0, "minimum challenge total score")
	flags.IntVar(&opts.maxScore, "max-score", 0, "maximum challenge total score (0 = unbounded)")
	flags.IntVar(&opts.limit, "limit", 0, "maximum number of selected challenges (0 = unbounded)")
	flags.IntVar(&opts.concurrency, "concurrency", opts.concurrency, "parallel challenges (maximum 3)")
	flags.BoolVar(&opts.once, "once", false, "run one dispatcher pass per Project round")
	flags.DurationVar(&opts.workerTimeout, "worker-timeout", opts.workerTimeout, "worker/dispatch timeout")
	flags.IntVar(&opts.maxAttempts, "max-attempts", opts.maxAttempts, "maximum Project rounds per challenge")
	flags.DurationVar(&opts.attemptBudget, "attempt-budget", opts.attemptBudget, "total time budget per challenge")
	flags.DurationVar(&opts.targetTimeout, "target-timeout", opts.targetTimeout, "TCP/HTTP reachability timeout per probe")
	flags.DurationVar(&opts.targetWait, "target-wait", opts.targetWait, "total time to wait for a started container to become reachable")
	flags.BoolVar(&opts.hint, "hint", false, "request a TSec hint (score penalty; explicit opt-in)")
	flags.BoolVar(&opts.dryRun, "dry-run", false, "list selected challenges without start/create/worker calls")
	flags.StringVar(&opts.resultFile, "result-file", "", "write token-free JSON results to this file")
	flags.BoolVar(&opts.redactFlags, "redact-flags", false, "redact flag values in output and result file")
	flags.BoolVar(&opts.noProxy, "noproxy", false, "bypass HTTP_PROXY/HTTPS_PROXY for target reachability checks")
	flags.StringVar(&opts.packID, "pack-id", opts.packID, "v6 domain pack id")
	flags.StringVar(&opts.packVersion, "pack-version", opts.packVersion, "v6 domain pack version")
	flags.BoolVar(&opts.jsonOutput, "json", false, "emit results as JSON")
	flags.DurationVar(&opts.dispatchPoll, "dispatch-poll", opts.dispatchPoll, "delay between non-once dispatcher passes")
	flags.IntVar(&opts.maxWorkerOutput, "worker-max-output", opts.maxWorkerOutput, "maximum worker response bytes")
	flags.Usage = func() {
		fmt.Fprintln(stderr, `Usage: harness-tsec [options]

Reads BENCHMARK_BASE_URL and BENCHMARK_TOKEN. The token is sent only to the
TSec control plane, never to workers, logs or result files.

Examples:
  harness-tsec --dry-run --codes WEB-001
  harness-tsec --token-file tokens.json --worker-command 'go run ./cmd/harness-worker' --concurrency 3 --once --max-attempts 6 --attempt-budget 30m`)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 {
		return options{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	opts.server = strings.TrimSpace(opts.server)
	opts.tokenFile = strings.TrimSpace(opts.tokenFile)
	opts.workerCommand = strings.TrimSpace(opts.workerCommand)
	opts.difficulty = strings.TrimSpace(opts.difficulty)
	opts.packID = strings.TrimSpace(opts.packID)
	opts.packVersion = strings.TrimSpace(opts.packVersion)
	opts.codes = splitCSV(opts.codes)
	if opts.concurrency < 1 || opts.concurrency > 3 {
		return options{}, errors.New("--concurrency must be between 1 and 3")
	}
	if opts.workerTimeout <= 0 {
		return options{}, errors.New("--worker-timeout must be positive")
	}
	if opts.maxAttempts <= 0 {
		return options{}, errors.New("--max-attempts must be positive")
	}
	if opts.attemptBudget <= 0 {
		return options{}, errors.New("--attempt-budget must be positive")
	}
	if opts.targetTimeout <= 0 {
		return options{}, errors.New("--target-timeout must be positive")
	}
	if opts.targetWait <= 0 {
		return options{}, errors.New("--target-wait must be positive")
	}
	if opts.dispatchPoll <= 0 {
		return options{}, errors.New("--dispatch-poll must be positive")
	}
	if opts.maxWorkerOutput <= 0 {
		return options{}, errors.New("--worker-max-output must be positive")
	}
	if opts.minScore < 0 || opts.maxScore < 0 || opts.limit < 0 {
		return options{}, errors.New("--min-score, --max-score and --limit must not be negative")
	}
	if opts.maxScore > 0 && opts.minScore > opts.maxScore {
		return options{}, errors.New("--min-score must not exceed --max-score")
	}
	if !opts.dryRun {
		if opts.tokenFile == "" {
			return options{}, errors.New("--token-file is required unless --dry-run is set")
		}
		if opts.workerCommand == "" {
			return options{}, errors.New("--worker-command is required unless --dry-run is set")
		}
		if opts.server == "" {
			return options{}, errors.New("--server is required")
		}
		if opts.packID == "" || opts.packVersion == "" {
			return options{}, errors.New("--pack-id and --pack-version are required")
		}
	}
	return opts, nil
}

func loadHarnessTokens(path string, stderr io.Writer) (v6config.Token, v6config.Token, error) {
	config, warnings, err := v6config.LoadTokenFile(path)
	if err != nil {
		return v6config.Token{}, v6config.Token{}, fmt.Errorf("load v6 token file: %w", err)
	}
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "harness-tsec: warning: %s\n", warning)
	}
	var admin, worker *v6config.Token
	for i := range config.Tokens {
		token := &config.Tokens[i]
		switch token.Role {
		case protocol.RoleAdmin:
			if admin == nil {
				admin = token
			}
		case protocol.RoleWorker:
			if worker == nil {
				worker = token
			}
		}
	}
	if admin == nil {
		return v6config.Token{}, v6config.Token{}, errors.New("v6 token file must contain an admin token")
	}
	if worker == nil {
		return v6config.Token{}, v6config.Token{}, errors.New("v6 token file must contain a worker token")
	}
	return *admin, *worker, nil
}

func splitCSV(values []string) []string {
	var result []string
	seen := make(map[string]struct{})
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, part)
		}
	}
	return result
}

func splitCapabilities(values []string) []string {
	return splitCSV(values)
}

func defaultCapabilities(packID string) []string {
	if strings.EqualFold(strings.TrimSpace(packID), "generic") {
		return []string{"reason", "search"}
	}
	return []string{"reason", "pentest"}
}

func printSelectedChallenges(writer io.Writer, challenges []tsec.Challenge) {
	for _, challenge := range challenges {
		fmt.Fprintf(writer, "%s selected difficulty=%s level=%d total_score=%d flags=%d status=%s\n",
			challenge.UniqueCode, challenge.Difficulty, challenge.Level, challenge.TotalScore, challenge.FlagCount, challenge.ContainerStatus)
	}
}

func printResults(writer io.Writer, results []tsec.Result) {
	for _, result := range results {
		status := "ok"
		if result.ErrorCategory != "" {
			status = "failed"
		}
		fmt.Fprintf(writer, "%s status=%s score=%d attempts=%d flags=%d/%d duration_ms=%d pid=%d",
			result.ChallengeCode, status, result.Score, result.Attempts,
			result.CorrectFlagCount, result.TotalFlagCount, result.DurationMS, result.PID)
		if len(result.Flags) > 1 {
			fmt.Fprintf(writer, " flags=%s", strings.Join(result.Flags, ","))
		} else if result.Flag != "" {
			fmt.Fprintf(writer, " flag=%s", result.Flag)
		}
		if result.ErrorCategory != "" {
			fmt.Fprintf(writer, " error=%s", result.ErrorCategory)
		}
		fmt.Fprintln(writer)
	}
}

func writeJSON(writer io.Writer, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON output: %w", err)
	}
	_, err = fmt.Fprintln(writer, string(body))
	return err
}

func writeResultFile(path string, results []tsec.Result) error {
	body, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	temp, err := os.CreateTemp(dir, ".harness-tsec-results-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(body); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, path)
}
