package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/red-copilot/harness/internal/v6config"
)

const (
	initDefaultDB   = ".harness/platform-v6.db"
	initDefaultAddr = "127.0.0.1:8080"
)

func runInit(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	tokenFile := flags.String("token-file", "", "token file to create (required)")
	force := flags.Bool("force", false, "replace an existing token file")
	dbPath := flags.String("db", initDefaultDB, "database path shown in next-step commands")
	addr := flags.String("addr", initDefaultAddr, "listen address shown in next-step commands")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl init --token-file FILE [--force] [--db PATH] [--addr ADDR]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*tokenFile) == "" {
		return errors.New("--token-file is required")
	}
	if strings.TrimSpace(*dbPath) == "" {
		return errors.New("--db is required")
	}
	if strings.TrimSpace(*addr) == "" {
		return errors.New("--addr is required")
	}
	config, err := v6config.GenerateTokenFile(*tokenFile, *force)
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "token file: %s\n", *tokenFile)
	fmt.Fprintln(stdout, "roles:")
	for _, token := range config.Tokens {
		fmt.Fprintf(stdout, "  %s (actor %s)\n", token.Role, token.Actor)
	}
	fmt.Fprintln(stdout, "next commands:")
	fmt.Fprintf(stdout, "  harnessd --db %s --addr %s --token-file %s\n",
		shellQuote(*dbPath), shellQuote(*addr), shellQuote(*tokenFile))
	fmt.Fprintf(stdout, "  harnessctl --server http://%s --token-file %s project list\n",
		*addr, shellQuote(*tokenFile))
	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
