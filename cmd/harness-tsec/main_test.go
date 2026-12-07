package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness/internal/tsec"
)

func TestDryRunFiltersChallengesAndNeverPrintsToken(t *testing.T) {
	const token = "benchmark-token-never-print"
	t.Setenv("BENCHMARK_BASE_URL", "https://benchmark.test")
	t.Setenv("BENCHMARK_TOKEN", token)
	platform := &fakePlatform{challenges: []tsec.Challenge{
		{UniqueCode: "WEB-002", Difficulty: "hard", TotalScore: 200},
		{UniqueCode: "WEB-001", Difficulty: "easy", TotalScore: 100},
		{UniqueCode: "WEB-003", Difficulty: "easy", TotalScore: 50},
	}}
	old := newBenchmarkPlatform
	newBenchmarkPlatform = func(tsec.Config) (tsec.Platform, error) { return platform, nil }
	t.Cleanup(func() { newBenchmarkPlatform = old })

	resultFile := filepath.Join(t.TempDir(), "results.json")
	var stdout, stderr bytes.Buffer
	if err := runCLI(context.Background(), []string{
		"--dry-run", "--difficulty", "easy", "--min-score", "60", "--limit", "1", "--result-file", resultFile,
	}, &stdout, &stderr); err != nil {
		t.Fatalf("dry-run err=%v stderr=%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "WEB-001 selected") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), token) || strings.Contains(stderr.String(), token) {
		t.Fatalf("token leaked stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	body, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), token) {
		t.Fatalf("result file leaked token: %s", body)
	}
	var results []tsec.Result
	if err := json.Unmarshal(body, &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ChallengeCode != "WEB-001" {
		t.Fatalf("results = %+v", results)
	}
	if platform.starts != 0 {
		t.Fatalf("dry-run started %d challenges", platform.starts)
	}
}

func TestParseFlagsHintDefaultsOff(t *testing.T) {
	opts, err := parseFlags([]string{"--dry-run"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.hint {
		t.Fatal("--hint defaulted on")
	}
}

func TestParseFlagsRejectsUnsafeConcurrency(t *testing.T) {
	var stderr bytes.Buffer
	if _, err := parseFlags([]string{"--dry-run", "--concurrency", "4"}, &stderr); err == nil || !strings.Contains(err.Error(), "between 1 and 3") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseFlagsMultiFlagDefaults(t *testing.T) {
	opts, err := parseFlags([]string{"--dry-run"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.maxAttempts != 6 {
		t.Fatalf("--max-attempts default = %d", opts.maxAttempts)
	}
	if opts.attemptBudget != 30*time.Minute {
		t.Fatalf("--attempt-budget default = %s", opts.attemptBudget)
	}
}

func TestParseFlagsRejectsInvalidAttemptLimits(t *testing.T) {
	for _, args := range [][]string{
		{"--dry-run", "--max-attempts", "0"},
		{"--dry-run", "--attempt-budget", "0s"},
	} {
		if _, err := parseFlags(args, &bytes.Buffer{}); err == nil {
			t.Fatalf("parseFlags(%v) succeeded", args)
		}
	}
}

func TestHelpDocumentsEnvironmentAndHintPenalty(t *testing.T) {
	var stderr bytes.Buffer
	_ = run(context.Background(), []string{"--help"}, &bytes.Buffer{}, &stderr)
	for _, want := range []string{"BENCHMARK_BASE_URL", "BENCHMARK_TOKEN", "score penalty", "-max-attempts", "-attempt-budget"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("help missing %q: %s", want, stderr.String())
		}
	}
}

type fakePlatform struct {
	challenges []tsec.Challenge
	starts     int
}

func (p *fakePlatform) ListChallenges(context.Context) ([]tsec.Challenge, error) {
	return append([]tsec.Challenge(nil), p.challenges...), nil
}
func (p *fakePlatform) Start(context.Context, string) (tsec.StartResult, error) {
	p.starts++
	return tsec.StartResult{}, nil
}
func (p *fakePlatform) Submit(context.Context, string, string) (tsec.SubmitResult, error) {
	return tsec.SubmitResult{}, nil
}
func (p *fakePlatform) Hint(context.Context, string) (tsec.HintResult, error) {
	return tsec.HintResult{}, nil
}
func (p *fakePlatform) Close(context.Context, string) (tsec.CloseResult, error) {
	return tsec.CloseResult{}, nil
}
