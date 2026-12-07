package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/red-copilot/harness/internal/v6backup"
)

func runBackupCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("backup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databasePath := flags.String("db", "", "v6 Platform SQLite database (required)")
	backupPath := flags.String("out", "", "backup file to create (required)")
	manifestPath := flags.String("manifest", "", "manifest path (defaults to OUT.manifest.json)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl backup --db PATH --out PATH [--manifest PATH]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*databasePath) == "" {
		return errors.New("--db is required")
	}
	if strings.TrimSpace(*backupPath) == "" {
		return errors.New("--out is required")
	}
	manifest, err := v6backup.Create(ctx, *databasePath, *backupPath, *manifestPath)
	if err != nil {
		return err
	}
	displayManifestPath := *manifestPath
	if strings.TrimSpace(displayManifestPath) == "" {
		displayManifestPath = v6backup.DefaultManifestPath(*backupPath)
	}
	fmt.Fprintf(stdout, "backup: %s\nmanifest: %s\nsha256: %s\nsize_bytes: %d\nschema_version: %d\napplication_id: %d\nprojects: %d\n",
		manifest.Backup, displayManifestPath, manifest.SHA256,
		manifest.SizeBytes, manifest.SchemaVersion, manifest.ApplicationID, manifest.ProjectCount)
	return nil
}

func runRestoreCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databasePath := flags.String("db", "", "v6 Platform SQLite database to restore (required)")
	manifestPath := flags.String("manifest", "", "verified backup manifest (required)")
	force := flags.Bool("force", false, "replace an existing target database")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl restore --db PATH --manifest PATH [--force]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*databasePath) == "" {
		return errors.New("--db is required")
	}
	if strings.TrimSpace(*manifestPath) == "" {
		return errors.New("--manifest is required")
	}
	if err := v6backup.Restore(ctx, *databasePath, *manifestPath, *force); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "restored: %s\nmanifest: %s\n", *databasePath, *manifestPath)
	return nil
}
