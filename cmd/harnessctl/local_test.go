package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
)

func TestInitCommandCreatesRolesAndDoesNotPrintTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	var stdout, stderr bytes.Buffer
	if err := runCLI(context.Background(), []string{
		"init", "--token-file", path, "--db", "custom.db", "--addr", "127.0.0.1:9090",
	}, &stdout, &stderr); err != nil {
		t.Fatalf("init err=%v stderr=%s", err, stderr.String())
	}
	config, warnings, err := v6config.LoadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 || len(config.Tokens) != 4 {
		t.Fatalf("config=%+v warnings=%v", config, warnings)
	}
	output := stdout.String()
	for _, token := range config.Tokens {
		if strings.Contains(output, token.Token) {
			t.Fatalf("init output leaked a token: %s", output)
		}
	}
	for _, want := range []string{"admin", "consumer", "planner", "worker", "custom.db", "127.0.0.1:9090", "harnessd"} {
		if !strings.Contains(output, want) {
			t.Fatalf("init output %q missing %q", output, want)
		}
	}
	if got := stderr.String(); strings.Contains(got, config.Tokens[0].Token) {
		t.Fatalf("stderr leaked a token: %s", got)
	}

	before := config.Tokens[0].Token
	stdout.Reset()
	stderr.Reset()
	if err := runCLI(context.Background(), []string{"init", "--token-file", path}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("repeat init err = %v", err)
	}
	if err := runCLI(context.Background(), []string{"init", "--token-file", path, "--force"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	config, _, err = v6config.LoadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Tokens[0].Token == before {
		t.Fatal("--force did not rotate tokens")
	}
}

func TestBackupRestoreCommands(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "platform.db")
	createCLIProjectDatabase(t, databasePath)
	backupPath := filepath.Join(root, "backup.db")

	var stdout, stderr bytes.Buffer
	if err := runCLI(context.Background(), []string{"backup", "--db", databasePath, "--out", backupPath}, &stdout, &stderr); err != nil {
		t.Fatalf("backup err=%v stderr=%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "sha256:") || !strings.Contains(stdout.String(), "projects: 1") {
		t.Fatalf("backup output = %q", stdout.String())
	}
	manifestPath := backupPath + ".manifest.json"
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatal(err)
	}
	restoredPath := filepath.Join(root, "restored.db")
	stdout.Reset()
	stderr.Reset()
	if err := runCLI(context.Background(), []string{"restore", "--db", restoredPath, "--manifest", manifestPath}, &stdout, &stderr); err != nil {
		t.Fatalf("restore err=%v stderr=%s", err, stderr.String())
	}

	database, err := sqlitev6.Open(restoredPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var projectID string
	if err := database.DB().QueryRow(`SELECT id FROM projects LIMIT 1`).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
}

func createCLIProjectDatabase(t *testing.T, path string) {
	t.Helper()
	database, err := sqlitev6.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "create-project"},
		Origin:          protocol.Origin{Description: "authorized origin"},
		Goal:            protocol.Goal{Description: "find evidence"},
		Target:          protocol.Target{ID: "target-1", Description: "authorized lab", Metadata: json.RawMessage(`{"scope":"test"}`)},
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	ctx := platformstore.WithPrincipal(context.Background(), platformstore.Principal{Actor: "admin-1", Role: protocol.RoleAdmin})
	if _, err := store.Execute(ctx, protocol.CommandEnvelope{
		Type:      protocol.CommandProjectCreate,
		CommandID: "create-project",
		Body:      body,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}
