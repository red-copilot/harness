package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/red-copilot/harness/internal/api"
	"github.com/red-copilot/harness/store/sqlite"
)

// serve starts the read-only observability API. It never mutates a Run; the
// kernel is the only writer.
func serve(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", ".harness/harness.db", "database")
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	staticDir := fs.String("static", "", "optional directory of built web assets to serve at /")
	allowOrigin := fs.String("allow-origin", "", "comma-separated extra browser origins allowed to call the API")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// The API exposes run internals; binding beyond loopback must be explicit.
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("invalid --addr %q: %w", *addr, err)
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		fmt.Fprintf(stderr, "warning: serving on %s exposes run data beyond this host\n", host)
	}
	store, err := sqlite.Open(*dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	var origins []string
	for _, origin := range strings.Split(*allowOrigin, ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	server := api.New(store, *dbPath, origins...)
	if *staticDir != "" {
		info, err := os.Stat(*staticDir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("static directory %q is not a directory", *staticDir)
		}
		server = server.WithStaticDir(*staticDir)
	}
	handler := server.Handler()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	go func() {
		<-ctx.Done()
		_ = httpServer.Close()
	}()
	fmt.Fprintf(stdout, "serving read-only API on http://%s (db=%s)\n", *addr, *dbPath)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
