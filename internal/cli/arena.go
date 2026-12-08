package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/red-copilot/harness/internal/arena"
)

// arenaCommand exposes the two steps that keep "a new platform is a YAML file"
// honest: probe proves the declaration matches the platform, conformance
// proves all five verbs work end to end.
func arenaCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("arena requires probe or conformance")
	}
	switch args[0] {
	case "probe":
		return arenaProbe(args[1:], stdout, stderr)
	case "conformance":
		return arenaConformance(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown arena subcommand %q", args[0])
	}
}

type arenaReport struct {
	Config  string   `json:"config"`
	Kind    string   `json:"kind"`
	Tasks   int      `json:"tasks"`
	FirstID string   `json:"first_task,omitempty"`
	Done    int      `json:"done,omitempty"`
	Budget  string   `json:"budget,omitempty"`
	Ops     []string `json:"ops"`
}

func arenaProbe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("arena probe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "arena config")
	asJSON := fs.Bool("json", false, "print JSON")
	timeout := fs.Duration("timeout", 30*time.Second, "probe timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" {
		return errors.New("--config is required")
	}
	config, err := arena.Load(*configPath)
	if err != nil {
		return err
	}
	adapter, err := arena.Open(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	tasks, err := adapter.Tasks(ctx)
	if err != nil {
		return fmt.Errorf("tasks: %w", err)
	}
	report := arenaReport{Config: *configPath, Kind: config.Kind, Tasks: len(tasks), Ops: arenaOps(adapter, config)}
	if len(tasks) > 0 {
		report.FirstID = tasks[0].ID
	}
	for _, task := range tasks {
		if task.Done {
			report.Done++
		}
	}
	if budget, budgetErr := adapter.Budget(ctx); budgetErr == nil {
		report.Budget = describeBudget(budget)
	}
	if *asJSON {
		body, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, string(body))
		return nil
	}
	fmt.Fprintf(stdout, "config: %s (%s)\n", report.Config, report.Kind)
	fmt.Fprintf(stdout, "tasks: %d (done %d)\n", report.Tasks, report.Done)
	if report.FirstID != "" {
		fmt.Fprintf(stdout, "first task: %s\n", report.FirstID)
	}
	fmt.Fprintf(stdout, "ops: %s\n", strings.Join(report.Ops, " "))
	if report.Budget != "" {
		fmt.Fprintf(stdout, "budget: %s\n", report.Budget)
	}
	return nil
}

func arenaConformance(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("arena conformance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "arena config")
	count := fs.Int("tasks", 1, "how many tasks to start and close")
	allowSubmit := fs.Bool("allow-submit", false, "actually submit a deliberately wrong answer")
	value := fs.String("value", "arena-conformance-probe", "the wrong answer to submit")
	keep := fs.Bool("keep", false, "leave the last environment running")
	timeout := fs.Duration("timeout", 2*time.Minute, "per-step timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" {
		return errors.New("--config is required")
	}
	if *count < 1 {
		return errors.New("--tasks must be at least 1")
	}
	config, err := arena.Load(*configPath)
	if err != nil {
		return err
	}
	adapter, err := arena.Open(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	tasks, err := adapter.Tasks(ctx)
	if err != nil {
		return fmt.Errorf("tasks: %w", err)
	}
	fmt.Fprintf(stdout, "tasks: %d\n", len(tasks))
	if len(tasks) == 0 {
		return errors.New("the arena listed no tasks")
	}
	started := make([]string, 0, *count)
	for index := 0; index < *count && index < len(tasks); index++ {
		id := tasks[index].ID
		binding, err := adapter.Start(ctx, id)
		if err != nil {
			if errors.Is(err, arena.ErrUnsupported) {
				fmt.Fprintf(stdout, "start %s: unsupported (targets travel with the task)\n", id)
				continue
			}
			return fmt.Errorf("start %s: %w", id, err)
		}
		started = append(started, id)
		fmt.Fprintf(stdout, "start %s: %s\n", id, strings.Join(binding.Targets, ","))
	}
	if *allowSubmit {
		// Submit needs a task id, not necessarily a provisioned environment:
		// some arenas ship the target with the task and have no start verb.
		submitID := tasks[0].ID
		if len(started) > 0 {
			submitID = started[0]
		}
		credit, err := adapter.Submit(ctx, submitID, arena.Submission{Value: *value, Kind: "flag"})
		if err != nil {
			if errors.Is(err, arena.ErrUnsupported) {
				fmt.Fprintln(stdout, "submit: unsupported (scored out of band)")
			} else {
				return fmt.Errorf("submit: %w", err)
			}
		} else {
			fmt.Fprintf(stdout, "submit %q: accepted=%t pending=%t code=%s\n", *value, credit.Accepted, credit.Pending, credit.Code)
			if credit.Accepted {
				return errors.New("a deliberately wrong answer was accepted; the acceptance path is misconfigured")
			}
		}
	} else {
		fmt.Fprintln(stdout, "submit: skipped (pass --allow-submit to exercise the judge)")
	}
	if *keep {
		fmt.Fprintln(stdout, "close: skipped (--keep)")
		return nil
	}
	for _, id := range started {
		if err := adapter.Close(ctx, id); err != nil && !errors.Is(err, arena.ErrUnsupported) {
			return fmt.Errorf("close %s: %w", id, err)
		}
	}
	fmt.Fprintf(stdout, "close: %d released\n", len(started))
	return nil
}

func arenaOps(adapter arena.Arena, config arena.Config) []string {
	ops := []string{"tasks"}
	if config.Start != nil || config.Kind == arena.KindStatic {
		ops = append(ops, "start")
	}
	if config.Submit != nil {
		ops = append(ops, "submit")
	}
	if config.Close != nil || config.Kind != arena.KindHTTP {
		ops = append(ops, "close")
	}
	if _, ok := adapter.(arena.Informer); ok && config.Hint != nil {
		ops = append(ops, "hint")
	}
	return ops
}

func describeBudget(budget arena.Budget) string {
	parts := make([]string, 0, 5)
	if budget.RunSeconds > 0 {
		parts = append(parts, fmt.Sprintf("run=%ds", budget.RunSeconds))
	}
	if budget.TaskSeconds > 0 {
		parts = append(parts, fmt.Sprintf("task=%ds", budget.TaskSeconds))
	}
	if budget.Concurrency > 0 {
		parts = append(parts, fmt.Sprintf("concurrency=%d", budget.Concurrency))
	}
	if budget.ExtendOnAcceptSeconds > 0 {
		parts = append(parts, fmt.Sprintf("extend=%ds", budget.ExtendOnAcceptSeconds))
	}
	if budget.CostScored {
		parts = append(parts, "cost_scored")
	}
	return strings.Join(parts, " ")
}
