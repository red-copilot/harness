package v6backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/lease"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
)

func TestCreateVerifyRestorePreservesChains(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "platform.db")
	createProjectDatabase(t, databasePath)
	backupPath := filepath.Join(root, "backups", "platform-backup.db")
	manifestPath := DefaultManifestPath(backupPath)

	created, err := Create(ctx, databasePath, backupPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if created.ProjectCount != 1 || created.SchemaVersion != sqlitev6.SchemaVersion || created.ApplicationID != sqlitev6.ApplicationID {
		t.Fatalf("manifest = %+v", created)
	}
	verified, err := Verify(ctx, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if verified.SHA256 != created.SHA256 || verified.SizeBytes != created.SizeBytes {
		t.Fatalf("verified manifest = %+v", verified)
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup permissions = %04o, want 0600", info.Mode().Perm())
	}

	restoredPath := filepath.Join(root, "restored", "platform.db")
	if err := Restore(ctx, restoredPath, manifestPath, false); err != nil {
		t.Fatal(err)
	}
	verifyRestoredProject(t, restoredPath)

	for _, sidecar := range []string{restoredPath + "-wal", restoredPath + "-shm"} {
		if err := os.WriteFile(sidecar, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Restore(ctx, restoredPath, manifestPath, true); err != nil {
		t.Fatal(err)
	}
	verifyRestoredProject(t, restoredPath)
	for _, sidecar := range []string{restoredPath + "-wal", restoredPath + "-shm"} {
		if _, err := os.Lstat(sidecar); !os.IsNotExist(err) {
			t.Fatalf("stale sidecar %s was not removed: %v", sidecar, err)
		}
	}
}

func TestCreateRefusesWriterAndExistingOutputs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "platform.db")
	createProjectDatabase(t, databasePath)

	lock, err := lease.Acquire(databasePath + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Create(ctx, databasePath, filepath.Join(root, "backup.db"), filepath.Join(root, "backup.json"))
	if !errors.Is(err, lease.ErrHeld) {
		t.Fatalf("writer-held backup err = %v, want lease.ErrHeld", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}

	backupPath := filepath.Join(root, "backup.db")
	manifestPath := filepath.Join(root, "backup.json")
	if _, err := Create(ctx, databasePath, backupPath, manifestPath); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, databasePath, backupPath, manifestPath); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("existing output err = %v", err)
	}
}

func TestVerifyRejectsTamperedManifestAndRestoreRefusesOverwrite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "platform.db")
	createProjectDatabase(t, databasePath)
	backupPath := filepath.Join(root, "backup.db")
	manifestPath := filepath.Join(root, "backup.json")
	if _, err := Create(ctx, databasePath, backupPath, manifestPath); err != nil {
		t.Fatal(err)
	}

	manifest, err := readManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest.ProjectCount = 99
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	tamperedPath := filepath.Join(root, "tampered.json")
	if err := os.WriteFile(tamperedPath, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, tamperedPath); err == nil || !strings.Contains(err.Error(), "project count mismatch") {
		t.Fatalf("tampered verify err = %v", err)
	}
	if err := Restore(ctx, filepath.Join(root, "should-not-exist.db"), tamperedPath, false); err == nil || !strings.Contains(err.Error(), "project count mismatch") {
		t.Fatalf("tampered restore err = %v", err)
	}

	existing := filepath.Join(root, "existing.db")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, existing, manifestPath, false); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("overwrite error = %v", err)
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "keep" {
		t.Fatalf("existing target changed: data=%q err=%v", data, err)
	}
}

func createProjectDatabase(t *testing.T, path string) {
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

func verifyRestoredProject(t *testing.T, path string) {
	t.Helper()
	database, err := sqlitev6.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	rows, err := database.DB().Query(`SELECT id FROM projects`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var projectIDs []string
	for rows.Next() {
		var projectID string
		if err := rows.Scan(&projectID); err != nil {
			t.Fatal(err)
		}
		projectIDs = append(projectIDs, projectID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(projectIDs) != 1 {
		t.Fatalf("restored projects = %v", projectIDs)
	}
	if err := store.Verify(context.Background(), projectIDs[0]); err != nil {
		t.Fatal(err)
	}
}
