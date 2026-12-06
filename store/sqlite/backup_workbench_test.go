package sqlite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkbenchBackupIsManifestedAndRejectsTampering(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "harness.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	workbench := filepath.Join(dir, "workbench")
	if err := os.MkdirAll(workbench, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workbench, "targets.yaml"), []byte("version: workbench/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, "backup.db")
	manifestPath := filepath.Join(dir, "backup.json")
	if _, err := CreateBackup(dbPath, backupPath, manifestPath); err != nil {
		t.Fatal(err)
	}
	manifest, err := AddWorkbenchBackup(manifestPath, workbench, filepath.Join(dir, "backup-workbench"))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Workbench == nil || manifest.Workbench.FileCount != 1 || len(manifest.Workbench.Files) != 1 {
		t.Fatalf("workbench manifest = %+v", manifest.Workbench)
	}
	if _, err := VerifyBackupManifest(manifestPath); err != nil {
		t.Fatal(err)
	}
	file := manifest.Workbench.Files[0].Backup
	if err := os.WriteFile(file, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackupManifest(manifestPath); err == nil || !strings.Contains(err.Error(), "workbench") {
		t.Fatalf("tampered sidecar err = %v", err)
	}
}

func TestWorkbenchBackupRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "harness.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	workbench := filepath.Join(dir, "workbench")
	if err := os.MkdirAll(workbench, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "secret")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(workbench, "link")); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, "backup.db")
	manifestPath := filepath.Join(dir, "backup.json")
	if _, err := CreateBackup(dbPath, backupPath, manifestPath); err != nil {
		t.Fatal(err)
	}
	if _, err := AddWorkbenchBackup(manifestPath, workbench, filepath.Join(dir, "backup-workbench")); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink err = %v", err)
	}
}
