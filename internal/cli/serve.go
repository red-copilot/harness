package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/internal/workbench"
	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
	"github.com/red-copilot/harness/runtime"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/store/sqlite"
)

type serveConfig struct {
	dbPath              string
	addr                string
	staticDir           string
	allowOrigin         string
	control             bool
	authTokenFile       string
	temporaryAdmin      bool
	tlsCert             string
	tlsKey              string
	insecureNonLoopback bool
	recoverPolicy       string
	maxRuns             int
	maxQueued           int
	maxSessions         int
	workbenchDir        string
}

// serve starts the observability API by default and the lease-protected
// workbench control plane only when --control is explicit.
func serve(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := serveConfig{}
	fs.StringVar(&cfg.dbPath, "db", ".harness/harness.db", "database")
	fs.StringVar(&cfg.addr, "addr", "127.0.0.1:8080", "listen address")
	fs.StringVar(&cfg.staticDir, "static", "", "optional directory of built web assets to serve at /")
	fs.StringVar(&cfg.allowOrigin, "allow-origin", "", "comma-separated extra browser origins allowed to call the API")
	fs.BoolVar(&cfg.control, "control", false, "enable the lease-protected write control plane")
	fs.StringVar(&cfg.authTokenFile, "auth-token-file", "", "strict YAML operator token file (0600)")
	fs.BoolVar(&cfg.temporaryAdmin, "temporary-admin-token", false, "generate a one-time in-memory admin token and print it")
	fs.StringVar(&cfg.tlsCert, "tls-cert", "", "TLS certificate path")
	fs.StringVar(&cfg.tlsKey, "tls-key", "", "TLS private key path")
	fs.BoolVar(&cfg.insecureNonLoopback, "insecure-non-loopback", false, "allow control mode beyond loopback without TLS")
	fs.StringVar(&cfg.recoverPolicy, "recover", "interrupt", "startup recovery: interrupt|resume|none")
	fs.IntVar(&cfg.maxRuns, "max-runs", 0, "maximum concurrently running Runs (0 derives from sessions)")
	fs.IntVar(&cfg.maxQueued, "max-queued", 8, "maximum queued Run requests")
	fs.IntVar(&cfg.maxSessions, "max-sessions", 4, "global kernel session budget")
	fs.StringVar(&cfg.workbenchDir, "workbench-dir", "", "sidecar directory (default <db-dir>/workbench)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(cfg.addr)
	if err != nil {
		return fmt.Errorf("invalid --addr %q: %w", cfg.addr, err)
	}
	loopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if !loopback {
		fmt.Fprintf(stderr, "warning: serving on %s exposes run data beyond this host\n", host)
	}
	if (cfg.tlsCert == "") != (cfg.tlsKey == "") {
		return errors.New("--tls-cert and --tls-key must be supplied together")
	}
	if cfg.control && !loopback && cfg.tlsCert == "" && !cfg.insecureNonLoopback {
		return errors.New("control mode on a non-loopback address requires TLS; use --tls-cert/--tls-key or explicitly opt into --insecure-non-loopback")
	}
	if cfg.insecureNonLoopback && !loopback {
		fmt.Fprintln(stderr, "WARNING: control data is exposed without TLS because --insecure-non-loopback was set")
	}
	if cfg.maxSessions <= 0 || cfg.maxQueued <= 0 || cfg.maxRuns < 0 {
		return errors.New("--max-sessions and --max-queued must be positive; --max-runs must not be negative")
	}
	recovery := workbench.RecoveryPolicy(strings.ToLower(strings.TrimSpace(cfg.recoverPolicy)))
	switch recovery {
	case workbench.RecoveryInterrupt, workbench.RecoveryResume, workbench.RecoveryNone:
	default:
		return fmt.Errorf("invalid --recover %q", cfg.recoverPolicy)
	}
	var origins []string
	for _, origin := range strings.Split(cfg.allowOrigin, ",") {
		trimmed := strings.TrimSpace(origin)
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			return errors.New("--allow-origin never accepts a wildcard")
		}
		parsed, parseErr := url.Parse(trimmed)
		if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("invalid --allow-origin %q", trimmed)
		}
		origins = append(origins, strings.TrimSuffix(trimmed, "/"))
	}
	if cfg.staticDir != "" {
		info, err := os.Stat(cfg.staticDir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("static directory %q is not a directory", cfg.staticDir)
		}
	}

	authenticator, generatedToken, err := loadServeAuthenticator(cfg, stdout)
	if err != nil {
		return err
	}
	if cfg.control && authenticator == nil {
		return errors.New("control mode requires --auth-token-file or HARNESS_API_TOKEN/HARNESS_VIEWER_TOKEN")
	}
	if !loopback && authenticator == nil {
		return errors.New("non-loopback serving requires authentication")
	}
	if generatedToken != "" {
		fmt.Fprintf(stdout, "temporary admin token: %s\n", generatedToken)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.control {
		return serveControl(ctx, cfg, origins, authenticator, stdout, stderr)
	}
	return serveReadOnly(ctx, cfg, origins, authenticator, stdout)
}

func loadServeAuthenticator(cfg serveConfig, stdout io.Writer) (*auth.Authenticator, string, error) {
	if cfg.authTokenFile != "" {
		authenticator, err := auth.LoadTokenFile(cfg.authTokenFile)
		return authenticator, "", err
	}
	apiToken := os.Getenv("HARNESS_API_TOKEN")
	viewerToken := os.Getenv("HARNESS_VIEWER_TOKEN")
	if apiToken == "" && cfg.temporaryAdmin {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, "", err
		}
		apiToken = base64.RawURLEncoding.EncodeToString(raw)
	}
	if apiToken == "" && viewerToken == "" {
		return nil, "", nil
	}
	authenticator, err := auth.NewFromTokens(apiToken, viewerToken)
	if err != nil {
		return nil, "", err
	}
	return authenticator, apiTokenIfGenerated(cfg, stdout, apiToken), nil
}

func apiTokenIfGenerated(cfg serveConfig, _ io.Writer, apiToken string) string {
	if cfg.temporaryAdmin && os.Getenv("HARNESS_API_TOKEN") == "" {
		return apiToken
	}
	return ""
}

func serveReadOnly(ctx context.Context, cfg serveConfig, origins []string, authenticator *auth.Authenticator, stdout io.Writer) error {
	readStore, err := sqlite.OpenReadOnly(cfg.dbPath)
	if err != nil {
		return err
	}
	defer readStore.Close()
	server := api.New(readStore, cfg.dbPath, origins...)
	if cfg.staticDir != "" {
		server = server.WithStaticDir(cfg.staticDir)
	}
	if authenticator != nil {
		sessions, err := auth.NewSessionManager(8*time.Hour, 30*time.Minute, cfg.tlsCert != "")
		if err != nil {
			return err
		}
		server, err = server.WithReadAuth(authenticator, sessions, cfg.tlsCert != "", cfg.dbPath+".lock")
		if err != nil {
			return err
		}
	}
	scheme := "http"
	if cfg.tlsCert != "" {
		scheme = "https"
	}
	fmt.Fprintf(stdout, "serving read-only API on %s://%s (db=%s)\n", scheme, cfg.addr, cfg.dbPath)
	return listenAndServe(ctx, cfg, server.Handler())
}

func serveControl(ctx context.Context, cfg serveConfig, origins []string, authenticator *auth.Authenticator, stdout, stderr io.Writer) error {
	release, err := recoveryGuard(cfg.dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = release() }()

	writeStore, err := sqlite.Open(cfg.dbPath)
	if err != nil {
		return err
	}
	writeOpen := true
	defer func() {
		if writeOpen {
			_ = writeStore.Close()
		}
	}()
	readStore, err := sqlite.OpenReadOnly(cfg.dbPath)
	if err != nil {
		return err
	}
	defer readStore.Close()

	workbenchDir := cfg.workbenchDir
	if workbenchDir == "" {
		workbenchDir = defaultWorkbenchDir(cfg.dbPath)
	}
	sidecar, err := store.Open(workbenchDir)
	if err != nil {
		return err
	}
	owner := docker.OwnerForDatabase(cfg.dbPath)
	starter := docker.NewWithOwner(owner)
	if err := starter.CleanupOrphans(ctx); err != nil {
		return fmt.Errorf("cleanup orphans: %w", err)
	}
	bridge := sqlite.NewV4Bridge(writeStore)
	runner, err := kernel.New(kernel.Config{
		Store: bridge, Clock: runtime.SystemClock{}, IDs: runtime.CryptoIDs{}, Secrets: runtime.OSSecrets{},
		Workspace: runtime.OSWorkspace{}, MaxSessions: cfg.maxSessions,
		CloseTimeout: 30 * time.Second, FinalizeTimeout: 30 * time.Second,
	})
	if err != nil {
		return err
	}
	maxRuns := cfg.maxRuns
	if maxRuns == 0 {
		maxRuns = cfg.maxSessions / 2
		if maxRuns < 1 {
			maxRuns = 1
		}
	}
	supervisor, err := workbench.New(workbench.Config{
		Sidecar: sidecar, Bridge: bridge, ReadStore: readStore, Runner: runner, Starter: starter,
		IDs: runtime.CryptoIDs{}, Secrets: runtime.OSSecrets{}, Owner: owner, MaxRuns: maxRuns, MaxQueued: cfg.maxQueued,
		Recovery: recoveryPolicy(cfg.recoverPolicy), BaseContext: ctx,
	})
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = supervisor.Close(context.Background())
			writeOpen = false
		}
	}()
	if err := supervisor.Recover(ctx); err != nil {
		return err
	}
	supervisor.Run()

	sessions, err := auth.NewSessionManager(8*time.Hour, 30*time.Minute, cfg.tlsCert != "")
	if err != nil {
		return err
	}
	server, err := api.New(readStore, cfg.dbPath, origins...).WithControl(supervisor, api.ControlOptions{
		Authenticator: authenticator, Sessions: sessions, Secure: cfg.tlsCert != "",
		LeasePath: cfg.dbPath + ".lock", Version: Version,
	})
	if err != nil {
		return err
	}
	if cfg.staticDir != "" {
		server = server.WithStaticDir(cfg.staticDir)
	}
	scheme := "http"
	if cfg.tlsCert != "" {
		scheme = "https"
	}
	fmt.Fprintf(stdout, "serving workbench control API on %s://%s (db=%s, workbench=%s)\n", scheme, cfg.addr, cfg.dbPath, workbenchDir)
	err = listenAndServe(ctx, cfg, server.Handler())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	closeErr := supervisor.Close(shutdownCtx)
	closed = true
	writeOpen = false
	if err != nil {
		return err
	}
	return closeErr
}

func recoveryPolicy(value string) workbench.RecoveryPolicy {
	return workbench.RecoveryPolicy(strings.ToLower(strings.TrimSpace(value)))
}

func defaultWorkbenchDir(dbPath string) string {
	abs, err := filepath.Abs(dbPath)
	if err == nil {
		dbPath = abs
	}
	return filepath.Join(filepath.Dir(dbPath), "workbench")
}

func listenAndServe(ctx context.Context, cfg serveConfig, handler http.Handler) error {
	httpServer := &http.Server{
		Addr: cfg.addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 16,
	}
	shutdownDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = httpServer.Shutdown(shutdownCtx)
			cancel()
		case <-shutdownDone:
		}
	}()
	var err error
	if cfg.tlsCert != "" {
		err = httpServer.ListenAndServeTLS(cfg.tlsCert, cfg.tlsKey)
	} else {
		err = httpServer.ListenAndServe()
	}
	close(shutdownDone)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
