package sqlite

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/lease"
)

func cutoverFixture(t *testing.T) (live, manifestPath, archive string) {
	t.Helper()
	dir := t.TempDir()
	live = filepath.Join(dir, "live.db")
	v8, err := OpenFresh(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := v8.Close(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "v8-backup.db")
	manifestPath = filepath.Join(t.TempDir(), "v8-backup.json")
	if _, err := CreateBackup(live, backup, manifestPath); err != nil {
		t.Fatal(err)
	}
	archive = filepath.Join(dir, "archive-v8")
	return live, manifestPath, archive
}

func liveSchemaVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta LIMIT 1`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func assertV8Restored(t *testing.T, live string) {
	t.Helper()
	if version := liveSchemaVersion(t, live); version != 8 {
		t.Fatalf("live schema version = %d, want the restored v8 database", version)
	}
}

func TestCutoverHoldsLeaseThroughPublication(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	ops := defaultCutoverOps()
	ops.afterArchive = func() error {
		held, err := lease.Acquire(live + ".lock")
		if err == nil {
			_ = held.Release()
			return errors.New("writer lease was available mid-cutover")
		}
		if !errors.Is(err, lease.ErrHeld) {
			return err
		}
		return nil
	}
	store, err := cutoverV5(live, manifestPath, archive, ops)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCutoverRollsBackPartialArchive(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	injected := errors.New("rename failed")
	calls := 0
	ops := defaultCutoverOps()
	// Sidecars make the archive a multi-file move. Create them after inspection
	// so SQLite's open does not consume them, and fail on the main database
	// after both sidecars have moved.
	ops.beforeArchive = func() error {
		for _, suffix := range []string{"-wal", "-shm"} {
			if err := os.WriteFile(live+suffix, []byte("sidecar"), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	ops.rename = func(oldpath, newpath string) error {
		calls++
		if calls == 3 { // sidecars already moved; fail on the main database
			return injected
		}
		return os.Rename(oldpath, newpath)
	}
	if _, err := cutoverV5(live, manifestPath, archive, ops); !errors.Is(err, injected) {
		t.Fatalf("err = %v, want injected rename failure", err)
	}
	// Read the sidecars before opening the database: SQLite treats the fake WAL
	// as crash debris and removes it on open.
	for _, suffix := range []string{"-wal", "-shm"} {
		data, err := os.ReadFile(live + suffix)
		if err != nil || string(data) != "sidecar" {
			t.Fatalf("sidecar %s not restored: %q, %v", suffix, data, err)
		}
	}
	assertV8Restored(t, live)
	if staged, _ := filepath.Glob(filepath.Join(archive, ".cutover-staging-*")); len(staged) != 0 {
		t.Fatalf("staging directory left behind: %v", staged)
	}
}

func TestCutoverRollsBackWhenFreshOpenFails(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	injected := errors.New("fresh open failed")
	ops := defaultCutoverOps()
	ops.openFresh = func(string, *lease.Handle) (*V5Store, error) { return nil, injected }
	if _, err := cutoverV5(live, manifestPath, archive, ops); !errors.Is(err, injected) {
		t.Fatalf("err = %v, want injected open failure", err)
	}
	assertV8Restored(t, live)
	if temps, _ := filepath.Glob(live + ".cutover-tmp-*"); len(temps) != 0 {
		t.Fatalf("temp database left behind: %v", temps)
	}
	if _, err := os.Stat(filepath.Join(archive, "live.db")); !os.IsNotExist(err) {
		t.Fatalf("archive was promoted despite failure: %v", err)
	}
}

func TestCutoverRollsBackWhenRecordFails(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	injected := errors.New("record rename failed")
	ops := defaultCutoverOps()
	ops.rename = func(oldpath, newpath string) error {
		if filepath.Base(newpath) == "cutover.json" {
			return injected
		}
		return os.Rename(oldpath, newpath)
	}
	if _, err := cutoverV5(live, manifestPath, archive, ops); !errors.Is(err, injected) {
		t.Fatalf("err = %v, want injected record failure", err)
	}
	assertV8Restored(t, live)
	if _, err := os.Stat(filepath.Join(archive, "live.db")); !os.IsNotExist(err) {
		t.Fatalf("promoted archive survived rollback: %v", err)
	}
}

func TestCutoverRefusesStaleStaging(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	if err := os.MkdirAll(filepath.Join(archive, ".cutover-staging-old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := CutoverV5(live, manifestPath, archive); err == nil || !strings.Contains(err.Error(), "stale cutover staging") {
		t.Fatalf("err = %v, want a stale-staging rejection", err)
	}
	assertV8Restored(t, live)
}

func TestCutoverLeavesNoTemporaryFiles(t *testing.T) {
	live, manifestPath, archive := cutoverFixture(t)
	store, err := CutoverV5(live, manifestPath, archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if temps, _ := filepath.Glob(live + ".cutover-tmp-*"); len(temps) != 0 {
		t.Fatalf("temp database left behind: %v", temps)
	}
	if staged, _ := filepath.Glob(filepath.Join(archive, ".cutover-staging-*")); len(staged) != 0 {
		t.Fatalf("staging directory left behind: %v", staged)
	}
	if _, err := os.Stat(filepath.Join(archive, "live.db")); err != nil {
		t.Fatalf("archived database missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(archive, "cutover.json")); err != nil {
		t.Fatalf("cutover record missing: %v", err)
	}
}
