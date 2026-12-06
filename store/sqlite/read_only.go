package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// OpenReadOnly opens an existing current-schema database without creating,
// upgrading or repairing it. The connection is opened with mode=ro and
// query_only=ON, and the file handle never takes the writer lease, so read-only
// servers and CLIs can inspect Runs while another process owns the database.
//
// A missing database, a legacy/newer schema, or a missing table is a hard
// error: this function never mutates the file.
func OpenReadOnly(path string) (*Store, error) {
	if path == "" {
		path = ".harness/harness.db"
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open read-only database %s: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("open read-only database %s: path is a directory", path)
	}
	dsn := "file:" + filepath.ToSlash(path) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open read-only sqlite: %w", err)
	}
	db.SetMaxOpenConns(4)
	store := &Store{db: db}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := store.validateReadOnlySchema(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping read-only database: %w", err)
	}
	return store, nil
}

// validateReadOnlySchema checks the schema version and the tables the reader
// depends on, but performs no DDL.
func (s *Store) validateReadOnlySchema(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_meta LIMIT 1`).Scan(&version); err != nil {
		return fmt.Errorf("read-only database is not a current schema; create a verified backup and reopen it with a writer: %w", err)
	}
	if version != schemaVersion {
		return fmt.Errorf("read-only database schema version %d is not %d", version, schemaVersion)
	}
	for _, table := range []string{
		"schema_meta", "runs", "events", "logs", "verdicts", "artifact_blobs",
		"artifacts", "claims", "intents", "intent_sources", "attempts",
		"observations", "observation_artifacts", "intent_versions", "attempt_versions",
		"board_commits", "graph_nodes", "graph_edges",
	} {
		var present int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&present); err != nil {
			return fmt.Errorf("inspect schema table %s: %w", table, err)
		}
		if present == 0 {
			return fmt.Errorf("read-only database is missing table %s", table)
		}
	}
	return nil
}
