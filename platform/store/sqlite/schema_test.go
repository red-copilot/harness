package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenFreshCreatesIndependentV6Schema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	db, err := OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if db.Path() != path {
		t.Fatalf("path = %q, want %q", db.Path(), path)
	}
	if err := db.VerifySchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	var applicationID int
	if err := db.DB().QueryRow(`PRAGMA application_id`).Scan(&applicationID); err != nil {
		t.Fatal(err)
	}
	if applicationID != ApplicationID {
		t.Fatalf("application_id = %d, want %d", applicationID, ApplicationID)
	}
	rows, err := db.DB().Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"command_log", "facts", "hints", "intent_conclusion_facts", "intent_from",
		"intents", "project_events", "projects", "schema_meta", "workers",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("tables = %v, want %v", names, want)
	}
	var foreignKeys int
	if err := db.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
}

func TestOpenFreshRefusesExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	db, err := OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFresh(path); err == nil {
		t.Fatal("OpenFresh overwrote an existing database")
	}
}

func TestOpenRejectsLegacyDatabaseWithoutMutatingJournalMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_meta (version INTEGER NOT NULL); INSERT INTO schema_meta(version) VALUES (8)`); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := raw.QueryRow(`PRAGMA journal_mode`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("Open accepted a legacy database")
	}
	raw, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var after string
	if err := raw.QueryRow(`PRAGMA journal_mode`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("legacy journal mode changed from %q to %q", before, after)
	}
}

func TestSchemaRejectsVersionMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	db, err := OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE schema_meta; CREATE TABLE schema_meta (singleton INTEGER PRIMARY KEY, version INTEGER NOT NULL); INSERT INTO schema_meta(singleton, version) VALUES (1, 2)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("Open accepted a future schema version")
	}
}

func TestSchemaFactsAndEventsAreAppendOnly(t *testing.T) {
	db := openTestDB(t)
	insertProject(t, db, "p-1")
	insertFact(t, db, "f-1", "p-1")
	if _, err := db.DB().Exec(`UPDATE facts SET kind = 'negative' WHERE id = 'f-1'`); err == nil {
		t.Fatal("fact update accepted")
	}
	if _, err := db.DB().Exec(`DELETE FROM facts WHERE id = 'f-1'`); err == nil {
		t.Fatal("fact delete accepted")
	}
	insertEvent(t, db, "p-1", 1, "e-hash-1", "g-hash-1")
	if _, err := db.DB().Exec(`UPDATE project_events SET actor = 'attacker' WHERE project_id = 'p-1' AND seq = 1`); err == nil {
		t.Fatal("event update accepted")
	}
	if _, err := db.DB().Exec(`DELETE FROM project_events WHERE project_id = 'p-1' AND seq = 1`); err == nil {
		t.Fatal("event delete accepted")
	}
}

func TestSchemaStatusAndIntentGuards(t *testing.T) {
	db := openTestDB(t)
	insertProject(t, db, "p-1")
	if _, err := db.DB().Exec(`UPDATE projects SET status = 'completed', completion_intent_id = 'i-1', revision = 2 WHERE id = 'p-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE projects SET status = 'stopped', completion_intent_id = '', revision = 3 WHERE id = 'p-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE projects SET status = 'completed' WHERE id = 'p-1'`); err == nil {
		t.Fatal("stopped -> completed accepted")
	}
	insertIntent(t, db, "i-1", "p-1", "open", 0)
	if _, err := db.DB().Exec(`UPDATE intents SET state = 'claimed', fence = 1, claimed_by = 'w', lease_token = 'l' WHERE id = 'i-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE intents SET state = 'open', claimed_by = '', lease_token = '' WHERE id = 'i-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE intents SET state = 'concluded' WHERE id = 'i-1'`); err == nil {
		t.Fatal("open -> concluded accepted")
	}
}

func TestSchemaIntentPriorityDefaultsAndRejectsNegative(t *testing.T) {
	db := openTestDB(t)
	insertProject(t, db, "p-1")
	insertIntent(t, db, "i-default", "p-1", "open", 0)
	var priority int
	if err := db.DB().QueryRow(`SELECT priority FROM intents WHERE id = 'i-default'`).Scan(&priority); err != nil {
		t.Fatal(err)
	}
	if priority != 0 {
		t.Fatalf("default intent priority = %d, want 0", priority)
	}
	if _, err := db.DB().Exec(
		`INSERT INTO intents(id, project_id, kind, action, priority, state, creator, fence, created_at, updated_at)
		 VALUES ('i-negative', 'p-1', 'explore', 'scan', -1, 'open', 'worker', 0, ?, ?)`,
		stamp(), stamp(),
	); err == nil {
		t.Fatal("negative intent priority was accepted")
	}
}

func TestSchemaHintsWithdrawWithoutDelete(t *testing.T) {
	db := openTestDB(t)
	insertProject(t, db, "p-1")
	if _, err := db.DB().Exec(`INSERT INTO hints(id, project_id, author, body, state, created_at) VALUES ('h-1','p-1','operator','hint','active',?)`, stamp()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE hints SET state = 'withdrawn', withdrawn_at = ?, reason = 'obsolete' WHERE id = 'h-1'`, stamp()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`DELETE FROM hints WHERE id = 'h-1'`); err == nil {
		t.Fatal("hint delete accepted")
	}
}

func openTestDB(t *testing.T) *Database {
	t.Helper()
	db, err := OpenFresh(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertProject(t *testing.T, db *Database, id string) {
	t.Helper()
	digest := "sha256:" + strings.Repeat("a", 64)
	_, err := db.DB().Exec(
		`INSERT INTO projects(id, origin_fact_id, goal_fact_id, pack_id, pack_version, pack_digest, target_json, status, revision, created_at, updated_at)
		 VALUES (?, 'f-origin', 'f-goal', 'pentest', '1', ?, ?, 'active', 1, ?, ?)`,
		id, digest, []byte(`{"id":"target"}`), stamp(), stamp(),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func insertFact(t *testing.T, db *Database, id, projectID string) {
	t.Helper()
	_, err := db.DB().Exec(
		`INSERT INTO facts(id, project_id, kind, description, payload, evidence_refs_json, asserted_by, created_at)
		 VALUES (?, ?, 'finding', 'finding', NULL, ?, 'worker', ?)`,
		id, projectID, []byte(`[]`), stamp(),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func insertEvent(t *testing.T, db *Database, projectID string, seq uint64, hash, prev string) {
	t.Helper()
	_, err := db.DB().Exec(
		`INSERT INTO project_events(project_id, seq, type, schema_version, at, command_id, actor, payload, prev_hash, hash)
		 VALUES (?, ?, 'worker.registered', 1, ?, 'c-1', 'server', ?, ?, ?)`,
		projectID, seq, stamp(), []byte(`{}`), paddedHash(prev), paddedHash(hash),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func paddedHash(value string) string {
	raw := strings.TrimPrefix(value, "sha256:")
	if len(raw) < 64 {
		raw += strings.Repeat("0", 64-len(raw))
	}
	return "sha256:" + raw[:64]
}

func insertIntent(t *testing.T, db *Database, id, projectID, state string, fence uint64) {
	t.Helper()
	_, err := db.DB().Exec(
		`INSERT INTO intents(id, project_id, kind, action, state, creator, fence, created_at, updated_at)
		 VALUES (?, ?, 'explore', 'scan', ?, 'worker', ?, ?, ?)`,
		id, projectID, state, fence, stamp(), stamp(),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func stamp() string {
	return time.Unix(1_800_000_000, 0).UTC().Format(time.RFC3339Nano)
}
