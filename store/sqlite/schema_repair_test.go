package sqlite

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// buildPreGraphDatabase creates a schemaVersion 8 database using the current
// DDL minus the exploration-graph tables, as it existed before the graph model.
func buildPreGraphDatabase(t *testing.T, path string, version int) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range schemaStatements() {
		if strings.Contains(statement, "graph_nodes") || strings.Contains(statement, "graph_edges") {
			continue
		}
		if _, err := raw.Exec(statement); err != nil {
			t.Fatalf("setup schema: %v", err)
		}
	}
	for _, statement := range []string{
		fmt.Sprintf(`UPDATE schema_meta SET version = %d`, version),
		`INSERT INTO events(run_id,source,type,time,data) VALUES('old','test','run.created','2026-01-01T00:00:00Z','{}')`,
		`INSERT INTO logs(run_id,stream,time,text) VALUES('old','stdout','2026-01-01T00:00:00Z','kept')`,
	} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatalf("setup rows: %v", err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func graphTableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

func TestOpenRepairsPreGraphV8Additively(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.db")
	buildPreGraphDatabase(t, path, 8)

	store, err := Open(path)
	if err != nil {
		t.Fatalf("pre-graph v8 database did not open: %v", err)
	}
	defer store.Close()

	var version int
	if err := store.db.QueryRow(`SELECT version FROM schema_meta`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != schemaVersion {
		t.Fatalf("version = %d, want %d", version, schemaVersion)
	}
	for _, table := range []string{"graph_nodes", "graph_edges"} {
		if !graphTableExists(t, store.db, table) {
			t.Fatalf("graph table %s was not repaired", table)
		}
	}
	var events, logs int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM logs`).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if events != 1 || logs != 1 {
		t.Fatalf("existing rows changed: events=%d logs=%d", events, logs)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// The repaired database must reopen through the normal path.
	again, err := Open(path)
	if err != nil {
		t.Fatalf("repaired database failed to reopen: %v", err)
	}
	defer again.Close()
}

func TestOpenStillRejectsNonV8WithoutMutation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.db")
	buildPreGraphDatabase(t, path, 7)

	store, err := Open(path)
	if err == nil {
		_ = store.Close()
		t.Fatal("legacy database was migrated in place")
	}
	if !strings.Contains(err.Error(), "backup") {
		t.Fatalf("err = %v, want backup-then-rebuild guidance", err)
	}

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var version int
	if err := raw.QueryRow(`SELECT version FROM schema_meta`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 7 {
		t.Fatalf("version = %d, want 7", version)
	}
	if graphTableExists(t, raw, "graph_nodes") || graphTableExists(t, raw, "graph_edges") {
		t.Fatal("graph tables were created on a rejected database")
	}
	var events, logs int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := raw.QueryRow(`SELECT COUNT(*) FROM logs`).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if events != 1 || logs != 1 {
		t.Fatalf("rows changed on a rejected database: events=%d logs=%d", events, logs)
	}
}
