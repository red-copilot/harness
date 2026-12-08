package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/store/sqlite"
)

const Version = "0.1.0"

func Main(args []string, stdout, stderr io.Writer) int {
	if err := loadEnvFile(".env"); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	var err error
	switch args[0] {
	case "run":
		err = run(args[1:], stdout, stderr)
	case "drill":
		err = runDrill(args[1:], stdout, stderr)
	case "runs":
		err = runsCommand(args[1:], stdout, stderr)
	case "arena":
		err = arenaCommand(args[1:], stdout, stderr)
	case "serve":
		err = serve(args[1:], stdout, stderr)
	case "doctor":
		err = doctor(args[1:], stdout, stderr)
	case "backup":
		err = backup(args[1:], stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, Version)
	case "help", "--help", "-h":
		printUsage(stdout)
	default:
		err = fmt.Errorf("unknown command %q", args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Red Harness Go SDK
Usage:
  harness run --config run.yaml [--db path] [--json] [--resume run-id]
  harness drill --scenario id [--db path]
  harness runs list [--db path] [--limit n] [--json]
  harness runs show [--db path] --id run-id [--json [--verdict]]
  harness runs events [--db path] --id run-id [--after seq]
  harness runs logs [--db path] --id run-id [--tail n] [--after seq]
  harness runs board [--db path] --id run-id
  harness runs artifacts [--db path] --id run-id
  harness runs cancel [--db path] --id run-id
  harness arena probe --config arena.yaml [--json]
  harness arena conformance --config arena.yaml [--tasks n] [--allow-submit]
  harness serve [--db path] [--addr 127.0.0.1:8080] [--control]
  harness doctor [--db path]
  harness backup --db path --out path [--manifest path] [--workbench dir]
  harness version
The SDK enforces caller_managed target isolation; network ACLs are caller-owned.`)
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "run config")
	filePath := fs.String("file", "", "run config alias")
	dbPath := fs.String("db", ".harness/harness.db", "SQLite database path")
	asJSON := fs.Bool("json", false, "print JSON result")
	resumeID := fs.String("resume", "", "resume an interrupted run id from its committed board")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" {
		*configPath = *filePath
	}
	if *configPath == "" {
		return errors.New("config path is required")
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	store, err := sqlite.Open(*dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	release, err := recoveryGuard(*dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = release() }()
	owner := docker.OwnerForDatabase(*dbPath)
	starter := docker.NewWithOwner(owner)
	if err := starter.CleanupOrphans(context.Background()); err != nil {
		return fmt.Errorf("cleanup orphans: %w", err)
	}
	spec, err := cfg.ToKernelSpec(starter, owner)
	if err != nil {
		return err
	}
	runner, err := kernel.New(kernel.Config{
		Store: sqlite.NewV4Bridge(store), Clock: runtime.SystemClock{}, IDs: runtime.CryptoIDs{}, Secrets: runtime.OSSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: cfg.WorkspaceRoot,
		MaxSessions:  kernel.RunSessionCount(spec.Policy),
		CloseTimeout: 30 * time.Second, FinalizeTimeout: 30 * time.Second,
	})
	if err != nil {
		return err
	}
	defer func() { _ = runner.Close(context.Background()) }()
	var result core.RunResult
	var runErr error
	if *resumeID != "" {
		resumed, resumeErr := runner.Resume(context.Background(), *resumeID, spec)
		if resumeErr != nil {
			return resumeErr
		}
		result, runErr = resumed.Wait(context.Background())
	} else {
		result, runErr = runner.Run(context.Background(), spec)
	}
	if *asJSON {
		_ = printJSON(stdout, result)
	} else {
		fmt.Fprintf(stdout, "%s %s/%s score=%.0f\n", result.RunID, result.Phase, result.Outcome, scoreOf(result))
	}
	return runErr
}

func runsCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("runs requires one of: list, show, events, logs, board, artifacts, report, explain, cancel")
	}
	switch args[0] {
	case "list":
		return runsList(args[1:], stdout, stderr)
	case "show":
		return runsShow(args[1:], stdout, stderr)
	case "events":
		return runsEvents(args[1:], stdout, stderr)
	case "logs":
		return runsLogs(args[1:], stdout, stderr)
	case "board":
		return runsBoard(args[1:], stdout, stderr)
	case "artifacts":
		return runsArtifacts(args[1:], stdout, stderr)
	case "report":
		return runsReport(args[1:], stdout, stderr)
	case "explain":
		return runsExplain(args[1:], stdout, stderr)
	case "cancel":
		return runsCancel(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown runs command %q", args[0])
	}
}

func doctor(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", ".harness/harness.db", "database")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := sqlite.Open(*dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.VerifyEventChain(context.Background()); err != nil {
		return fmt.Errorf("verify audit chain: %w", err)
	}
	return printJSON(stdout, map[string]string{"status": "ok", "database": *dbPath, "schema": "v8", "isolation": string(harness.IsolationCallerManaged)})
}

func backup(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", ".harness/harness.db", "source SQLite database")
	outPath := fs.String("out", "", "backup database path")
	manifestPath := fs.String("manifest", "", "manifest path (defaults to <out>.json)")
	workbenchDir := fs.String("workbench", "", "workbench sidecar directory (defaults to <db-dir>/workbench)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outPath == "" {
		return errors.New("--out is required")
	}
	if *manifestPath == "" {
		*manifestPath = *outPath + ".json"
	}
	manifest, err := sqlite.CreateBackup(*dbPath, *outPath, *manifestPath)
	if err != nil {
		return err
	}
	sidecarDir := *workbenchDir
	if sidecarDir == "" {
		sidecarDir = defaultWorkbenchDir(*dbPath)
	}
	manifest, err = sqlite.AddWorkbenchBackup(*manifestPath, sidecarDir, *outPath+".workbench")
	if err != nil {
		return err
	}
	return printJSON(stdout, manifest)
}

func scoreOf(result core.RunResult) float64 {
	if result.Verdict == nil {
		return 0
	}
	return result.Verdict.Score
}
func printJSON(w io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}
func printJSONLine(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}
