// Command harness-egress is the outbound allowlist proxy a sandboxed agent must
// use to reach anything outside its run network. It is default-deny: only the
// destinations named with --allow are reachable, and every decision is written
// to the audit stream.
//
// Typical container use:
//
//	harness-egress --addr :3128 --allow api.provider.example:443 --audit /dev/stdout
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/red-copilot/harness/internal/egress"
)

type allowList []string

func (a *allowList) String() string { return strings.Join(*a, ",") }

func (a *allowList) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("empty --allow entry")
	}
	*a = append(*a, value)
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "harness-egress:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("harness-egress", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", ":3128", "listen address")
	auditPath := fs.String("audit", "", "audit sink: empty, - for stdout, or a file path")
	var allow allowList
	fs.Var(&allow, "allow", "allowed destination host:port or cidr:port (repeatable); * allows any port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	list, err := egress.ParseAllowlist(allow)
	if err != nil {
		return err
	}
	audit, closeAudit, err := openAudit(*auditPath, stdout)
	if err != nil {
		return err
	}
	defer closeAudit()

	proxy, err := egress.New(egress.Options{Allow: list, Audit: egress.WriteAudit(audit)})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	fmt.Fprintf(stderr, "harness-egress listening on %s with %d rule(s)\n", *addr, len(list.Rules()))
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func openAudit(path string, stdout io.Writer) (io.Writer, func(), error) {
	switch path {
	case "":
		return io.Discard, func() {}, nil
	case "-":
		return stdout, func() {}, nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, func() {}, err
	}
	return file, func() { _ = file.Close() }, nil
}
