package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/internal/drill"
	"github.com/red-copilot/harness/runtime"
	"github.com/red-copilot/harness/store/sqlite"
)

func runDrill(args []string, stdout, stderr io.Writer) (err error) {
	flags := flag.NewFlagSet("drill", flag.ContinueOnError)
	flags.SetOutput(stderr)
	scenario := flags.String("scenario", "", "built-in drill scenario ID (alert-observed, alert-missing, unexpected-alert)")
	dbPath := flags.String("db", ".harness/harness.db", "SQLite database path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected drill arguments: %v", flags.Args())
	}
	if *scenario == "" {
		return errors.New("drill requires --scenario")
	}
	spec, err := drill.Spec(*scenario)
	if err != nil {
		return err
	}
	release, err := recoveryGuard(*dbPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	workspace, err := os.MkdirTemp("", "harness-drill-")
	if err != nil {
		return fmt.Errorf("prepare drill workspace: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(workspace)) }()
	store, err := sqlite.Open(*dbPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	runner, err := kernel.New(kernel.Config{
		Store: sqlite.NewV4Bridge(store), Clock: runtime.SystemClock{}, IDs: runtime.CryptoIDs{}, Secrets: runtime.OSSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: workspace,
	})
	if err != nil {
		return errors.Join(err, store.Close())
	}
	defer func() { err = errors.Join(err, runner.Close(ctx)) }()
	result, runErr := runner.Run(ctx, spec)
	if result.RunID == "" {
		return runErr
	}
	return errors.Join(runErr, printJSON(stdout, result))
}
