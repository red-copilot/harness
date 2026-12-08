// Command harnessd runs the Red Harness v6 HTTP server while optionally
// exposing the legacy v8 Run API in read-only mode.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/red-copilot/harness/console"
	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/generic"
	"github.com/red-copilot/harness/domains/pentest"
	internalapi "github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/internal/buildinfo"
	"github.com/red-copilot/harness/internal/lease"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	platformserver "github.com/red-copilot/harness/platform/server"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
	legacysqlite "github.com/red-copilot/harness/store/sqlite"
)

const (
	defaultDBPath = ".harness/platform-v6.db"
	defaultAddr   = "127.0.0.1:8080"
	defaultWeb    = "web/dist"
)

type config struct {
	dbPath    string
	addr      string
	tokenFile string
	web       string
	legacyDB  string
	control   bool
	tlsCert   string
	tlsKey    string
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, logger); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		logger.Error("harnessd failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, logger *slog.Logger) error {
	if buildinfo.VersionRequested(args) {
		return buildinfo.WriteVersion(stdout, "harnessd")
	}
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	tokens, warnings, err := v6config.LoadTokenFile(cfg.tokenFile)
	if err != nil {
		return fmt.Errorf("load token file: %w", err)
	}
	if err := tokens.ValidateServer(); err != nil {
		return fmt.Errorf("validate server token file: %w", err)
	}
	for _, warning := range warnings {
		logger.Warn(warning)
	}
	return serve(ctx, cfg, tokens.Tokens, logger)
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	cfg := config{dbPath: defaultDBPath, addr: defaultAddr, web: defaultWeb}
	flags := flag.NewFlagSet("harnessd", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&cfg.dbPath, "db", defaultDBPath, "v6 platform SQLite database")
	flags.StringVar(&cfg.addr, "addr", defaultAddr, "HTTP listen address")
	flags.StringVar(&cfg.tokenFile, "token-file", "", "strict JSON bearer token file (required)")
	flags.StringVar(&cfg.web, "web", defaultWeb, "built web directory; empty disables static assets")
	flags.StringVar(&cfg.legacyDB, "legacy-db", "", "optional read-only legacy Run database")
	flags.BoolVar(&cfg.control, "control", false, "mark the console as control-enabled")
	flags.StringVar(&cfg.tlsCert, "tls-cert", "", "TLS certificate file; requires --tls-key")
	flags.StringVar(&cfg.tlsKey, "tls-key", "", "TLS private key file; requires --tls-cert")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessd [--version] [options]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return config{}, err
	}
	if flags.NArg() != 0 {
		return config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if strings.TrimSpace(cfg.tokenFile) == "" {
		return config{}, errors.New("--token-file is required")
	}
	if strings.TrimSpace(cfg.dbPath) == "" {
		return config{}, errors.New("--db is required")
	}
	if strings.TrimSpace(cfg.addr) == "" {
		return config{}, errors.New("--addr is required")
	}
	cfg.tlsCert = strings.TrimSpace(cfg.tlsCert)
	cfg.tlsKey = strings.TrimSpace(cfg.tlsKey)
	if (cfg.tlsCert == "") != (cfg.tlsKey == "") {
		return config{}, errors.New("--tls-cert and --tls-key must be provided together")
	}
	return cfg, nil
}

func serve(ctx context.Context, cfg config, tokens []v6config.Token, logger *slog.Logger) (err error) {
	lock, err := lease.Acquire(cfg.dbPath + ".lock")
	if err != nil {
		return fmt.Errorf("acquire v6 database lease: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()

	database, err := openV6Database(cfg.dbPath)
	if err != nil {
		return err
	}
	registry, err := newPackRegistry()
	if err != nil {
		_ = database.Close()
		return fmt.Errorf("configure domain packs: %w", err)
	}
	store, err := sqlitev6.NewStore(
		database,
		sqlitev6.WithGoalRule(packGoalRule(registry)),
		sqlitev6.WithPackResolver(registryPackResolver(registry)),
		sqlitev6.WithIntentPolicy(registry),
	)
	if err != nil {
		_ = database.Close()
		return fmt.Errorf("open v6 store: %w", err)
	}
	defer func() { err = errors.Join(err, store.Close()) }()

	options := make([]platformserver.Option, 0, len(tokens)+1)
	options = append(options, platformserver.WithPackLister(registryPackLister(registry)))
	for _, token := range tokens {
		options = append(options, platformserver.WithToken(token.Token, platformstore.Principal{
			Actor: token.Actor,
			Role:  token.Role,
		}))
	}
	v6Server, err := platformserver.New(store, options...)
	if err != nil {
		return fmt.Errorf("start v6 server: %w", err)
	}

	var legacyStore *legacysqlite.Store
	var legacyHandler http.Handler
	if strings.TrimSpace(cfg.legacyDB) != "" {
		legacyStore, err = legacysqlite.OpenReadOnly(cfg.legacyDB)
		if err != nil {
			logger.Warn("legacy Run API unavailable; /api will return 503", "db", cfg.legacyDB, "error", err)
			legacyStore = nil
		} else {
			legacyHandler = internalapi.New(legacyStore, cfg.legacyDB).Handler()
			defer func() { err = errors.Join(err, legacyStore.Close()) }()
		}
	}

	handler := newConsoleHandler(v6Server, legacyHandler, cfg.web, cfg.control, logger)
	httpServer := &http.Server{
		Addr:              cfg.addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	scheme := "http"
	listen := httpServer.ListenAndServe
	if cfg.tlsCert != "" {
		scheme = "https"
		if err := configureServerTLS(httpServer, cfg.tlsCert, cfg.tlsKey); err != nil {
			return err
		}
		listen = func() error { return httpServer.ListenAndServeTLS("", "") }
	}
	build := buildinfo.Current()
	logger.Info("harnessd listening", "scheme", scheme, "addr", cfg.addr, "db", cfg.dbPath, "legacy_db", cfg.legacyDB, "control", cfg.control, "version", build.Version, "revision", build.Revision)

	errCh := make(chan error, 1)
	go func() {
		errCh <- listen()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if shutdownErr := httpServer.Shutdown(shutdownCtx); shutdownErr != nil {
			return fmt.Errorf("shutdown HTTP server: %w", shutdownErr)
		}
		if serveErr := <-errCh; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", serveErr)
		}
		return nil
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", serveErr)
		}
		return nil
	}
}

func configureServerTLS(server *http.Server, certPath, keyPath string) error {
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return fmt.Errorf("load TLS certificate: %w", err)
	}
	server.TLSConfig = &tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
	}
	return nil
}

func openV6Database(path string) (*sqlitev6.Database, error) {
	if strings.TrimSpace(path) == "" {
		path = defaultDBPath
	}
	if _, err := os.Stat(path); err == nil {
		database, openErr := sqlitev6.Open(path)
		if openErr != nil {
			return nil, fmt.Errorf("open v6 database: %w", openErr)
		}
		return database, nil
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect v6 database: %w", err)
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create v6 database directory: %w", err)
		}
	}
	database, err := sqlitev6.OpenFresh(path)
	if err != nil {
		return nil, fmt.Errorf("create v6 database: %w", err)
	}
	return database, nil
}

func newPackRegistry() (*domain.Registry, error) {
	registry := domain.NewRegistry()
	for _, pack := range []domain.DomainPack{pentest.New(), generic.New()} {
		if err := registry.Register(pack); err != nil {
			return nil, fmt.Errorf("register %s pack: %w", pack.ID(), err)
		}
	}
	return registry, nil
}

func packGoalRule(registry *domain.Registry) platformstore.GoalRule {
	return platformstore.GoalRuleFunc(func(projection corev6.Projection, facts []corev6.Fact) error {
		pack, err := registry.Resolve(projection.Project.Pack)
		if err != nil {
			return err
		}
		rule := pack.GoalRule()
		if rule == nil {
			return fmt.Errorf("domain pack %s@%s has no goal rule", pack.ID(), pack.Version())
		}
		return rule.Accept(projection, facts)
	})
}

func registryPackResolver(registry *domain.Registry) platformstore.PackResolver {
	return platformstore.PackResolverFunc(func(ref corev6.PackRef) error {
		_, err := registry.Resolve(ref)
		return err
	})
}

func registryPackLister(registry *domain.Registry) platformserver.PackLister {
	return platformserver.PackListerFunc(func(context.Context) ([]protocol.PackCatalogEntry, error) {
		packs := registry.Packs()
		entries := make([]protocol.PackCatalogEntry, 0, len(packs))
		for _, pack := range packs {
			actions := pack.Actions()
			entry := protocol.PackCatalogEntry{
				ID: pack.ID(), Version: pack.Version(), Actions: make([]protocol.PackActionView, 0, len(actions)),
			}
			for _, action := range actions {
				entry.Actions = append(entry.Actions, protocol.PackActionView{
					Name: action.Name, RequiredCapabilities: append([]string(nil), action.RequiredCapabilities...),
				})
			}
			entries = append(entries, entry)
		}
		return entries, nil
	})
}

func newConsoleHandler(v6Handler, legacyHandler http.Handler, web string, control bool, logger *slog.Logger) http.Handler {
	var staticFS fs.FS
	if strings.TrimSpace(web) != "" {
		staticFS = os.DirFS(web)
	}
	return console.New(console.Config{
		V6Handler:     v6Handler,
		LegacyHandler: legacyHandler,
		StaticFS:      staticFS,
		Control:       control,
		Logger:        logger,
	})
}
