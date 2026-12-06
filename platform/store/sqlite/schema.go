package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SchemaVersion is the first standalone v6 SQLite schema generation.
const SchemaVersion = 1

// ApplicationID identifies the database file before any write-capable open.
// It prevents accidentally opening a v4/v5 database through the v6 adapter.
const ApplicationID = 1380464177 // 0x52483631 ("RH61")

// DefaultPath is the independent v6 database path. The production v4/v5 CLI
// does not open this path; N6 may select it as the platform database.
const DefaultPath = ".harness/platform-v6.db"

// Database is an initialized v6 SQLite schema. Store owns all command and
// projection mutation; Database exposes the handle only for adapter-level
// setup, schema conformance and fault-injection tests.
type Database struct {
	db   *sql.DB
	path string
}

// OpenFresh creates a new v6 database and refuses to overwrite any file or WAL
// sidecar. It never opens or upgrades a v4/v5 database.
func OpenFresh(path string) (*Database, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultPath
	}
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Lstat(candidate); err == nil {
			return nil, fmt.Errorf("refusing to create fresh v6 database over existing %s", candidate)
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("inspect fresh v6 database target %s: %w", candidate, err)
		}
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create v6 database directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create v6 database file: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close v6 database file: %w", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("open v6 sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Database{db: db, path: path}
	if err := store.configure(); err != nil {
		_ = db.Close()
		cleanupFreshFiles(path)
		return nil, err
	}
	if err := store.initialize(); err != nil {
		_ = db.Close()
		cleanupFreshFiles(path)
		return nil, err
	}
	return store, nil
}

// Open opens an existing v6 database and verifies the exact schema version. It
// fails closed for missing files, legacy schemas and newer schemas.
func Open(path string) (*Database, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultPath
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("stat v6 database: %w", err)
	}
	if err := verifyExistingDatabase(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open v6 sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Database{db: db, path: path}
	if err := store.configure(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.VerifySchema(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Path returns the opened database path.
func (d *Database) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// DB returns the underlying connection for the Store implementation and
// adapter-level schema tests. Protocol callers must not mutate the journal or
// projection directly.
func (d *Database) DB() *sql.DB {
	if d == nil {
		return nil
	}
	return d.db
}

// Close closes the database.
func (d *Database) Close() error {
	if d == nil || d.db == nil {
		return nil
	}
	return d.db.Close()
}

// VerifySchema checks that the database is exactly v6 schema 1.
func (d *Database) VerifySchema(ctx context.Context) error {
	if d == nil || d.db == nil {
		return errors.New("v6 database is not open")
	}
	var applicationID int
	if err := d.db.QueryRowContext(ctx, `PRAGMA application_id`).Scan(&applicationID); err != nil {
		return fmt.Errorf("read v6 application id: %w", err)
	}
	if applicationID != ApplicationID {
		return fmt.Errorf("unsupported sqlite application_id %d (want %d)", applicationID, ApplicationID)
	}
	var version int
	if err := d.db.QueryRowContext(ctx, `SELECT version FROM schema_meta WHERE singleton = 1`).Scan(&version); err != nil {
		return fmt.Errorf("read v6 schema version: %w", err)
	}
	if version != SchemaVersion {
		return fmt.Errorf("unsupported v6 schema version %d (want %d)", version, SchemaVersion)
	}
	return nil
}

func (d *Database) configure() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
		"PRAGMA synchronous=FULL",
	} {
		if _, err := d.db.ExecContext(ctx, pragma); err != nil {
			return fmt.Errorf("%s: %w", pragma, err)
		}
	}
	if err := d.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping v6 sqlite: %w", err)
	}
	return nil
}

func (d *Database) initialize() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := d.db.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d", ApplicationID)); err != nil {
		return fmt.Errorf("set v6 application id: %w", err)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v6 schema: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range SchemaStatements() {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize v6 schema: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_meta(singleton, version) VALUES (1, ?)`, SchemaVersion); err != nil {
		return fmt.Errorf("record v6 schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v6 schema: %w", err)
	}
	return nil
}

// SchemaStatements returns a copy of the complete v6 schema DDL.
func SchemaStatements() []string {
	return append([]string(nil), schemaStatements...)
}

var schemaStatements = []string{
	`CREATE TABLE schema_meta (
		singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
		version INTEGER NOT NULL CHECK (version = 1)
	) STRICT, WITHOUT ROWID`,

	`CREATE TABLE projects (
		id TEXT PRIMARY KEY,
		origin_fact_id TEXT NOT NULL,
		goal_fact_id TEXT NOT NULL,
		pack_id TEXT NOT NULL,
		pack_version TEXT NOT NULL,
		pack_digest TEXT NOT NULL CHECK (length(pack_digest) = 71),
		target_json BLOB NOT NULL,
		status TEXT NOT NULL CHECK (status IN ('active', 'stopped', 'completed')),
		completion_intent_id TEXT NOT NULL DEFAULT '',
		revision INTEGER NOT NULL CHECK (revision > 0),
		reopen_count INTEGER NOT NULL DEFAULT 0 CHECK (reopen_count >= 0),
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		CHECK (origin_fact_id <> goal_fact_id),
		CHECK (status <> 'completed' OR completion_intent_id <> ''),
		CHECK (status = 'completed' OR completion_intent_id = '')
	) STRICT, WITHOUT ROWID`,

	`CREATE TABLE facts (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		kind TEXT NOT NULL,
		description TEXT NOT NULL,
		payload BLOB,
		evidence_refs_json BLOB NOT NULL DEFAULT '[]',
		asserted_by TEXT NOT NULL,
		created_at TEXT NOT NULL
	) STRICT, WITHOUT ROWID`,
	`CREATE INDEX facts_project_created ON facts(project_id, created_at, id)`,

	`CREATE TABLE intents (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		to_kind TEXT CHECK (to_kind IS NULL OR to_kind IN ('fact', 'intent')),
		to_id TEXT,
		kind TEXT NOT NULL,
		action TEXT NOT NULL,
		priority INTEGER NOT NULL DEFAULT 0 CHECK (priority >= 0),
		payload BLOB,
		state TEXT NOT NULL CHECK (state IN ('open', 'claimed', 'concluded', 'released', 'superseded')),
		creator TEXT NOT NULL,
		claimed_by TEXT NOT NULL DEFAULT '',
		lease_token TEXT NOT NULL DEFAULT '',
		fence INTEGER NOT NULL DEFAULT 0 CHECK (fence >= 0),
		heartbeat_at TEXT,
		expires_at TEXT,
		concluded_at TEXT,
		reason TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		CHECK ((to_kind IS NULL) = (to_id IS NULL)),
		CHECK (state NOT IN ('claimed', 'concluded', 'superseded') OR fence > 0)
	) STRICT, WITHOUT ROWID`,
	`CREATE INDEX intents_project_state ON intents(project_id, state, priority DESC, created_at, id)`,
	`CREATE TABLE intent_from (
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		intent_id TEXT NOT NULL REFERENCES intents(id) ON DELETE RESTRICT,
		ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
		source_kind TEXT NOT NULL CHECK (source_kind IN ('fact', 'intent')),
		source_id TEXT NOT NULL,
		PRIMARY KEY (intent_id, ordinal)
	) STRICT, WITHOUT ROWID`,
	`CREATE TABLE intent_conclusion_facts (
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		intent_id TEXT NOT NULL REFERENCES intents(id) ON DELETE RESTRICT,
		fact_id TEXT NOT NULL REFERENCES facts(id) ON DELETE RESTRICT,
		ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
		PRIMARY KEY (intent_id, fact_id),
		UNIQUE (intent_id, ordinal)
	) STRICT, WITHOUT ROWID`,

	`CREATE TABLE hints (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		author TEXT NOT NULL,
		body TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('active', 'withdrawn')),
		created_at TEXT NOT NULL,
		withdrawn_at TEXT,
		reason TEXT NOT NULL DEFAULT '',
		CHECK (state <> 'withdrawn' OR (withdrawn_at IS NOT NULL AND reason <> ''))
	) STRICT, WITHOUT ROWID`,
	`CREATE INDEX hints_project_created ON hints(project_id, created_at, id)`,

	`CREATE TABLE project_events (
		project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
		seq INTEGER NOT NULL CHECK (seq > 0),
		type TEXT NOT NULL,
		schema_version INTEGER NOT NULL CHECK (schema_version = 1),
		at TEXT NOT NULL,
		command_id TEXT NOT NULL,
		actor TEXT NOT NULL,
		payload BLOB NOT NULL,
		prev_hash TEXT NOT NULL CHECK (length(prev_hash) = 71),
		hash TEXT NOT NULL CHECK (length(hash) = 71),
		PRIMARY KEY (project_id, seq),
		UNIQUE (project_id, hash)
	) STRICT, WITHOUT ROWID`,
	`CREATE INDEX project_events_command ON project_events(project_id, command_id, seq)`,

	`CREATE TABLE command_log (
		scope_id TEXT NOT NULL,
		command_id TEXT NOT NULL,
		command_type TEXT NOT NULL,
		request_fingerprint TEXT NOT NULL,
		project_id TEXT NOT NULL,
		event_seq INTEGER NOT NULL CHECK (event_seq > 0),
		revision INTEGER NOT NULL CHECK (revision > 0),
		result_json BLOB NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (scope_id, command_id)
	) STRICT, WITHOUT ROWID`,

	`CREATE TABLE workers (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		capabilities_json BLOB NOT NULL DEFAULT '[]',
		last_seen TEXT NOT NULL,
		status TEXT NOT NULL,
		updated_at TEXT NOT NULL
	) STRICT, WITHOUT ROWID`,

	`CREATE TRIGGER facts_no_update BEFORE UPDATE ON facts
	BEGIN SELECT RAISE(ABORT, 'facts are immutable'); END`,
	`CREATE TRIGGER facts_no_delete BEFORE DELETE ON facts
	BEGIN SELECT RAISE(ABORT, 'facts are immutable'); END`,
	`CREATE TRIGGER project_events_no_update BEFORE UPDATE ON project_events
	BEGIN SELECT RAISE(ABORT, 'project events are append-only'); END`,
	`CREATE TRIGGER project_events_no_delete BEFORE DELETE ON project_events
	BEGIN SELECT RAISE(ABORT, 'project events are append-only'); END`,
	`CREATE TRIGGER command_log_no_update BEFORE UPDATE ON command_log
	BEGIN SELECT RAISE(ABORT, 'command log is immutable'); END`,
	`CREATE TRIGGER command_log_no_delete BEFORE DELETE ON command_log
	BEGIN SELECT RAISE(ABORT, 'command log is immutable'); END`,
	`CREATE TRIGGER project_identity_immutable BEFORE UPDATE ON projects
	WHEN OLD.id <> NEW.id OR OLD.origin_fact_id <> NEW.origin_fact_id OR OLD.goal_fact_id <> NEW.goal_fact_id OR
		OLD.pack_id <> NEW.pack_id OR OLD.pack_version <> NEW.pack_version OR OLD.pack_digest <> NEW.pack_digest OR
		OLD.target_json <> NEW.target_json OR OLD.created_at <> NEW.created_at
	BEGIN SELECT RAISE(ABORT, 'project identity is immutable'); END`,
	`CREATE TRIGGER intent_from_no_update BEFORE UPDATE ON intent_from
	BEGIN SELECT RAISE(ABORT, 'intent sources are immutable'); END`,
	`CREATE TRIGGER intent_from_no_delete BEFORE DELETE ON intent_from
	BEGIN SELECT RAISE(ABORT, 'intent sources are immutable'); END`,
	`CREATE TRIGGER intent_conclusion_facts_no_update BEFORE UPDATE ON intent_conclusion_facts
	BEGIN SELECT RAISE(ABORT, 'intent conclusions are immutable'); END`,
	`CREATE TRIGGER intent_conclusion_facts_no_delete BEFORE DELETE ON intent_conclusion_facts
	BEGIN SELECT RAISE(ABORT, 'intent conclusions are immutable'); END`,
	`CREATE TRIGGER hints_no_delete BEFORE DELETE ON hints
	BEGIN SELECT RAISE(ABORT, 'hints are append-only'); END`,
	`CREATE TRIGGER hints_withdraw_only BEFORE UPDATE ON hints
	WHEN NOT (OLD.state = 'active' AND NEW.state = 'withdrawn' AND
		OLD.id = NEW.id AND OLD.project_id = NEW.project_id AND OLD.author = NEW.author AND
		OLD.body = NEW.body AND OLD.created_at = NEW.created_at)
	BEGIN SELECT RAISE(ABORT, 'hint update must be active -> withdrawn'); END`,
	`CREATE TRIGGER projects_status_transition BEFORE UPDATE OF status ON projects
	WHEN NOT (
		(OLD.status = 'active' AND NEW.status IN ('stopped', 'completed')) OR
		(OLD.status = 'completed' AND NEW.status IN ('stopped', 'active')) OR
		(OLD.status = 'stopped' AND NEW.status = 'active')
	)
	BEGIN SELECT RAISE(ABORT, 'invalid project status transition'); END`,
	`CREATE TRIGGER intents_state_transition BEFORE UPDATE OF state ON intents
	WHEN NOT (
		(OLD.state = 'open' AND NEW.state IN ('claimed', 'released')) OR
		(OLD.state = 'claimed' AND NEW.state IN ('open', 'concluded', 'released')) OR
		(OLD.state = 'concluded' AND NEW.state = 'superseded') OR
		(OLD.state = NEW.state AND OLD.state = 'claimed')
	)
	BEGIN SELECT RAISE(ABORT, 'invalid intent state transition'); END`,
}

func verifyExistingDatabase(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("open v6 database for schema check: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, `PRAGMA query_only=ON`); err != nil {
		return fmt.Errorf("configure v6 schema preflight: %w", err)
	}
	var applicationID int
	if err := db.QueryRowContext(ctx, `PRAGMA application_id`).Scan(&applicationID); err != nil {
		return fmt.Errorf("read sqlite application_id: %w", err)
	}
	if applicationID != ApplicationID {
		return fmt.Errorf("database application_id %d is not Red Harness v6 (%d)", applicationID, ApplicationID)
	}
	var version int
	if err := db.QueryRowContext(ctx, `SELECT version FROM schema_meta WHERE singleton = 1`).Scan(&version); err != nil {
		return fmt.Errorf("read v6 schema version: %w", err)
	}
	if version != SchemaVersion {
		return fmt.Errorf("unsupported v6 schema version %d (want %d)", version, SchemaVersion)
	}
	return nil
}

func cleanupFreshFiles(path string) {
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Remove(candidate)
	}
}
