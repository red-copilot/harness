// Command harnessctl is the standalone v6 project and dispatch CLI. It stays
// separate from cmd/harness during N6 so the legacy Run CLI remains untouched.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/red-copilot/harness/internal/buildinfo"
	"github.com/red-copilot/harness/internal/v6client"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
)

const defaultServer = "http://127.0.0.1:8080"

type globalOptions struct {
	server     string
	token      string
	tokenFile  string
	json       bool
	httpClient *http.Client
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
	fmt.Fprintf(stderr, "harnessctl: %v\n", err)
	return 2
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if buildinfo.VersionRequested(args) {
		return buildinfo.WriteVersion(stdout, "harnessctl")
	}
	if len(args) > 0 {
		switch args[0] {
		case "init":
			return runInit(args[1:], stdout, stderr)
		case "backup":
			return runBackupCommand(ctx, args[1:], stdout, stderr)
		case "restore":
			return runRestoreCommand(ctx, args[1:], stdout, stderr)
		}
	}
	options, remaining, err := parseGlobalFlags(args, stderr)
	if err != nil {
		return err
	}
	if len(remaining) == 0 {
		printRootUsage(stderr)
		return errors.New("a command is required")
	}
	return runCLIWithOptions(ctx, options, remaining, stdout, stderr)
}

func runCLIWithOptions(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	switch args[0] {
	case "project":
		return runProject(ctx, options, args[1:], stdout, stderr)
	case "dispatch":
		return runDispatch(ctx, options, args[1:], stdout, stderr)
	default:
		printRootUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func parseGlobalFlags(args []string, stderr io.Writer) (globalOptions, []string, error) {
	options := globalOptions{server: defaultServer}
	flags := flag.NewFlagSet("harnessctl", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.server, "server", defaultServer, "v6 server base URL")
	flags.StringVar(&options.token, "token", "", "bearer token (mutually exclusive with --token-file)")
	flags.StringVar(&options.tokenFile, "token-file", "", "strict JSON bearer token file")
	flags.BoolVar(&options.json, "json", false, "emit machine-readable JSON")
	flags.Usage = func() { printRootUsage(stderr) }
	if err := flags.Parse(args); err != nil {
		return globalOptions{}, nil, err
	}
	if strings.TrimSpace(options.server) == "" {
		return globalOptions{}, nil, errors.New("--server is required")
	}
	if options.token != "" && options.tokenFile != "" {
		return globalOptions{}, nil, errors.New("--token and --token-file are mutually exclusive")
	}
	if options.token == "" && options.tokenFile == "" {
		return globalOptions{}, nil, errors.New("--token or --token-file is required")
	}
	return options, flags.Args(), nil
}

func (o globalOptions) credentials(stderr io.Writer) ([]v6config.Token, error) {
	if o.token != "" {
		return []v6config.Token{{Token: o.token}}, nil
	}
	config, warnings, err := v6config.LoadTokenFile(o.tokenFile)
	if err != nil {
		return nil, fmt.Errorf("load token file: %w", err)
	}
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "harnessctl: warning: %s\n", warning)
	}
	return config.Tokens, nil
}

func (o globalOptions) clientFor(stderr io.Writer, roles ...protocol.Role) (*v6client.Client, error) {
	credentials, err := o.credentials(stderr)
	if err != nil {
		return nil, err
	}
	for _, credential := range credentials {
		if credential.Role == "" || len(roles) == 0 || roleAllowed(credential.Role, roles) {
			return o.clientWithToken(credential.Token)
		}
	}
	if len(roles) == 0 {
		return nil, errors.New("token file has no credentials")
	}
	return nil, fmt.Errorf("token file has no credential with role %s", roleList(roles))
}

func (o globalOptions) clientWithToken(token string) (*v6client.Client, error) {
	if o.httpClient != nil {
		return v6client.New(o.server, token, v6client.WithHTTPClient(o.httpClient))
	}
	return v6client.New(o.server, token)
}

func roleAllowed(role protocol.Role, allowed []protocol.Role) bool {
	for _, candidate := range allowed {
		if role == candidate {
			return true
		}
	}
	return false
}

func roleList(roles []protocol.Role) string {
	values := make([]string, len(roles))
	for i, role := range roles {
		values[i] = string(role)
	}
	return strings.Join(values, " or ")
}

func printRootUsage(writer io.Writer) {
	fmt.Fprintln(writer, `Usage: harnessctl COMMAND

  harnessctl init --token-file FILE [--force] [--db PATH] [--addr ADDR]
  harnessctl backup --db PATH --out PATH [--manifest PATH]
  harnessctl restore --db PATH --manifest PATH [--force]
  harnessctl --version
  harnessctl --server URL (--token TOKEN | --token-file FILE) [--json] COMMAND

Commands:
  init                 create admin, consumer and worker tokens
  backup               create a verified offline v6 database backup
  restore              restore and chain-verify an offline v6 backup
  project create|list|show|graph|events|facts|intents|hints|fact|hint|verify|export|complete|propose|reopen|stop|resume
  dispatch --worker-command COMMAND [--worker-capability CAP] [--project ID]

Global options:
  --version           print version and exit
  --server URL        v6 server base URL (default http://127.0.0.1:8080)
  --token TOKEN       one bearer token
  --token-file FILE   strict JSON token file; dispatch requires admin and worker entries
  --json              emit machine-readable JSON where applicable
  --help              show this help`)
}
