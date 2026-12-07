package v6backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/red-copilot/harness/internal/lease"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
)

const (
	// ManifestFormat identifies the v6 backup manifest schema.
	ManifestFormat = "red-harness-v6-backup"
	// ManifestVersion is the current backup manifest generation.
	ManifestVersion = 1
)

// Manifest records the integrity metadata required to verify a v6 backup and
// restore it without treating unverified files as Platform history.
type Manifest struct {
	Format          string `json:"format"`
	ManifestVersion int    `json:"manifest_version"`
	Source          string `json:"source"`
	Backup          string `json:"backup"`
	CreatedAt       string `json:"created_at"`
	SHA256          string `json:"sha256"`
	SizeBytes       int64  `json:"size_bytes"`
	SchemaVersion   int    `json:"schema_version"`
	ApplicationID   int    `json:"application_id"`
	ProjectCount    int64  `json:"project_count"`
}

type databaseInfo struct {
	SchemaVersion int
	ApplicationID int
	ProjectCount  int64
}

// DefaultManifestPath returns the operator-visible manifest location used when
// --manifest is omitted.
func DefaultManifestPath(backupPath string) string {
	return backupPath + ".manifest.json"
}

// Create holds the v6 writer lease, copies the database with VACUUM INTO, and
// writes a strict manifest containing digest, size, schema identity and Project
// count. Existing backup or manifest files are never overwritten.
func Create(ctx context.Context, databasePath, backupPath, manifestPath string) (manifest Manifest, err error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(backupPath) == "" {
		return Manifest{}, errors.New("database and backup paths are required")
	}
	if strings.TrimSpace(manifestPath) == "" {
		manifestPath = DefaultManifestPath(backupPath)
	}
	databasePath, err = cleanAbsolute(databasePath)
	if err != nil {
		return Manifest{}, err
	}
	backupPath, err = cleanAbsolute(backupPath)
	if err != nil {
		return Manifest{}, err
	}
	manifestPath, err = cleanAbsolute(manifestPath)
	if err != nil {
		return Manifest{}, err
	}
	if databasePath == backupPath || databasePath == manifestPath || backupPath == manifestPath {
		return Manifest{}, errors.New("database, backup and manifest paths must be distinct")
	}

	lock, err := lease.Acquire(databasePath + ".lock")
	if err != nil {
		return Manifest{}, fmt.Errorf("acquire v6 database lease: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()

	if err := requireRegular(databasePath, "database"); err != nil {
		return Manifest{}, err
	}
	for _, candidate := range []string{backupPath, backupPath + "-wal", backupPath + "-shm"} {
		if err := refuseExisting(candidate, "backup"); err != nil {
			return Manifest{}, err
		}
	}
	if err := refuseExisting(manifestPath, "manifest"); err != nil {
		return Manifest{}, err
	}
	if err := ensureParent(backupPath); err != nil {
		return Manifest{}, err
	}
	if err := ensureParent(manifestPath); err != nil {
		return Manifest{}, err
	}

	sourceInfo, err := inspectV6(ctx, databasePath)
	if err != nil {
		return Manifest{}, fmt.Errorf("inspect source database: %w", err)
	}
	cleanupBackup := true
	defer func() {
		if cleanupBackup {
			_ = removeDatabaseFiles(backupPath)
		}
	}()
	if err := vacuumInto(ctx, databasePath, backupPath); err != nil {
		return Manifest{}, err
	}
	if err := os.Chmod(backupPath, 0o600); err != nil {
		return Manifest{}, fmt.Errorf("secure backup permissions: %w", err)
	}
	if err := syncFile(backupPath); err != nil {
		return Manifest{}, fmt.Errorf("sync backup file: %w", err)
	}
	digest, size, err := digestFile(backupPath)
	if err != nil {
		return Manifest{}, err
	}
	backupInfo, err := inspectV6(ctx, backupPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("inspect created backup: %w", err)
	}
	if backupInfo != sourceInfo {
		return Manifest{}, fmt.Errorf("backup metadata mismatch: source=%+v backup=%+v", sourceInfo, backupInfo)
	}

	manifest = Manifest{
		Format:          ManifestFormat,
		ManifestVersion: ManifestVersion,
		Source:          databasePath,
		Backup:          backupPath,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
		SHA256:          digest,
		SizeBytes:       size,
		SchemaVersion:   backupInfo.SchemaVersion,
		ApplicationID:   backupInfo.ApplicationID,
		ProjectCount:    backupInfo.ProjectCount,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, fmt.Errorf("encode backup manifest: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileExclusive(manifestPath, data, 0o600); err != nil {
		return Manifest{}, err
	}
	manifestCreated := true
	defer func() {
		if err != nil && manifestCreated {
			_ = os.Remove(manifestPath)
		}
	}()
	if err := syncDirectory(filepath.Dir(backupPath)); err != nil {
		return Manifest{}, err
	}
	if filepath.Dir(manifestPath) != filepath.Dir(backupPath) {
		if err := syncDirectory(filepath.Dir(manifestPath)); err != nil {
			return Manifest{}, err
		}
	}
	cleanupBackup = false
	return manifest, nil
}

// Verify validates a manifest, its backup bytes and the database metadata it
// claims. It only opens the backup read-only.
func Verify(ctx context.Context, manifestPath string) (Manifest, error) {
	manifest, err := readManifest(manifestPath)
	if err != nil {
		return Manifest{}, err
	}
	if err := requireRegular(manifest.Backup, "backup"); err != nil {
		return Manifest{}, err
	}
	info, err := os.Stat(manifest.Backup)
	if err != nil {
		return Manifest{}, fmt.Errorf("stat backup: %w", err)
	}
	if info.Size() != manifest.SizeBytes {
		return Manifest{}, fmt.Errorf("backup size mismatch: manifest=%d actual=%d", manifest.SizeBytes, info.Size())
	}
	digest, size, err := digestFile(manifest.Backup)
	if err != nil {
		return Manifest{}, err
	}
	if size != manifest.SizeBytes {
		return Manifest{}, fmt.Errorf("backup size changed while hashing: manifest=%d actual=%d", manifest.SizeBytes, size)
	}
	if digest != manifest.SHA256 {
		return Manifest{}, fmt.Errorf("backup sha256 mismatch: manifest=%s actual=%s", manifest.SHA256, digest)
	}
	databaseInfo, err := inspectV6(ctx, manifest.Backup)
	if err != nil {
		return Manifest{}, fmt.Errorf("inspect backup database: %w", err)
	}
	if databaseInfo.SchemaVersion != manifest.SchemaVersion {
		return Manifest{}, fmt.Errorf("backup schema version mismatch: manifest=%d actual=%d", manifest.SchemaVersion, databaseInfo.SchemaVersion)
	}
	if databaseInfo.ApplicationID != manifest.ApplicationID {
		return Manifest{}, fmt.Errorf("backup application id mismatch: manifest=%d actual=%d", manifest.ApplicationID, databaseInfo.ApplicationID)
	}
	if databaseInfo.ProjectCount != manifest.ProjectCount {
		return Manifest{}, fmt.Errorf("backup project count mismatch: manifest=%d actual=%d", manifest.ProjectCount, databaseInfo.ProjectCount)
	}
	return manifest, nil
}

// Restore verifies a backup, stages it next to the target, verifies every
// Project chain, publishes it with fsync+rename and verifies the published
// database again. Existing targets require force and target SQLite sidecars are
// removed while the writer lease is held.
func Restore(ctx context.Context, databasePath, manifestPath string, force bool) (err error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(manifestPath) == "" {
		return errors.New("database and manifest paths are required")
	}
	databasePath, err = cleanAbsolute(databasePath)
	if err != nil {
		return err
	}
	manifestPath, err = cleanAbsolute(manifestPath)
	if err != nil {
		return err
	}

	lock, err := lease.Acquire(databasePath + ".lock")
	if err != nil {
		return fmt.Errorf("acquire v6 database lease: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()

	manifest, err := Verify(ctx, manifestPath)
	if err != nil {
		return err
	}
	if databasePath == manifest.Backup {
		return errors.New("restore target must differ from the backup source file")
	}
	if err := checkRestoreTarget(databasePath, force); err != nil {
		return err
	}
	if err := ensureParent(databasePath); err != nil {
		return err
	}

	staging, err := os.CreateTemp(filepath.Dir(databasePath), "."+filepath.Base(databasePath)+".restore-*.tmp")
	if err != nil {
		return fmt.Errorf("create restore staging file: %w", err)
	}
	stagingPath := staging.Name()
	published := false
	defer func() {
		if !published {
			_ = removeDatabaseFiles(stagingPath)
		}
	}()
	if err := staging.Chmod(0o600); err != nil {
		_ = staging.Close()
		return fmt.Errorf("secure restore staging file: %w", err)
	}
	if err := copyBackup(staging, manifest); err != nil {
		_ = staging.Close()
		return err
	}
	if err := staging.Sync(); err != nil {
		_ = staging.Close()
		return fmt.Errorf("sync restore staging file: %w", err)
	}
	if err := staging.Close(); err != nil {
		return fmt.Errorf("close restore staging file: %w", err)
	}
	if err := verifyDatabaseChains(ctx, stagingPath, manifest.ProjectCount); err != nil {
		return fmt.Errorf("verify staged restore: %w", err)
	}
	if err := removeDatabaseSidecars(stagingPath); err != nil {
		return fmt.Errorf("clean staged restore sidecars: %w", err)
	}
	if err := syncFile(stagingPath); err != nil {
		return fmt.Errorf("sync verified restore: %w", err)
	}

	if force {
		if err := removeDatabaseSidecars(databasePath); err != nil {
			return fmt.Errorf("remove target SQLite sidecars: %w", err)
		}
	}
	if err := os.Rename(stagingPath, databasePath); err != nil {
		return fmt.Errorf("publish restored database: %w", err)
	}
	published = true
	if err := syncDirectory(filepath.Dir(databasePath)); err != nil {
		return err
	}
	if err := verifyDatabaseChains(ctx, databasePath, manifest.ProjectCount); err != nil {
		return fmt.Errorf("verify restored database: %w", err)
	}
	if err := removeDatabaseSidecars(databasePath); err != nil {
		return fmt.Errorf("clean restored database sidecars: %w", err)
	}
	return nil
}

func cleanAbsolute(path string) (string, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("resolve path %s: %w", path, err)
	}
	return absolute, nil
}

func requireRegular(path, label string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect %s %s: %w", label, path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s %s is not a regular file", label, path)
	}
	return nil
}

func refuseExisting(path, label string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("refusing to overwrite existing %s %s", label, path)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect %s %s: %w", label, path, err)
	}
	return nil
}

func ensureParent(path string) error {
	dir := filepath.Dir(path)
	if dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create parent directory %s: %w", dir, err)
	}
	return nil
}

func vacuumInto(ctx context.Context, sourcePath, backupPath string) error {
	db, err := sql.Open("sqlite", sourcePath)
	if err != nil {
		return fmt.Errorf("open source database for backup: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `PRAGMA busy_timeout=5000`); err != nil {
		return fmt.Errorf("configure source database for backup: %w", err)
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backupPath); err != nil {
		return fmt.Errorf("vacuum database into backup: %w", err)
	}
	return nil
}

func inspectV6(ctx context.Context, path string) (databaseInfo, error) {
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return databaseInfo{}, fmt.Errorf("open read-only sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	var info databaseInfo
	if err := db.QueryRowContext(ctx, `PRAGMA application_id`).Scan(&info.ApplicationID); err != nil {
		return databaseInfo{}, fmt.Errorf("read application id: %w", err)
	}
	if info.ApplicationID != sqlitev6.ApplicationID {
		return databaseInfo{}, fmt.Errorf("database application_id %d is not Red Harness v6 (%d)", info.ApplicationID, sqlitev6.ApplicationID)
	}
	if err := db.QueryRowContext(ctx, `SELECT version FROM schema_meta WHERE singleton = 1`).Scan(&info.SchemaVersion); err != nil {
		return databaseInfo{}, fmt.Errorf("read schema version: %w", err)
	}
	if info.SchemaVersion != sqlitev6.SchemaVersion {
		return databaseInfo{}, fmt.Errorf("unsupported v6 schema version %d (want %d)", info.SchemaVersion, sqlitev6.SchemaVersion)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM projects`).Scan(&info.ProjectCount); err != nil {
		return databaseInfo{}, fmt.Errorf("count projects: %w", err)
	}
	return info, nil
}

func readOnlyDSN(path string) string {
	absolute, _ := filepath.Abs(path)
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}
	query := u.Query()
	query.Set("mode", "ro")
	query.Add("_pragma", "query_only(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = query.Encode()
	return u.String()
}

func digestFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("open file for digest: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, fmt.Errorf("hash file %s: %w", path, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func copyBackup(destination *os.File, manifest Manifest) error {
	source, err := os.Open(manifest.Backup)
	if err != nil {
		return fmt.Errorf("open backup for restore: %w", err)
	}
	defer source.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(destination, hash), source)
	if err != nil {
		return fmt.Errorf("copy backup for restore: %w", err)
	}
	if size != manifest.SizeBytes {
		return fmt.Errorf("backup size changed during restore: manifest=%d actual=%d", manifest.SizeBytes, size)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if digest != manifest.SHA256 {
		return fmt.Errorf("backup sha256 changed during restore: manifest=%s actual=%s", manifest.SHA256, digest)
	}
	return nil
}

func checkRestoreTarget(path string, force bool) error {
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect restore target %s: %w", candidate, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("restore target %s is not a regular file", candidate)
		}
		if !force {
			return fmt.Errorf("refusing to overwrite existing restore target %s", candidate)
		}
	}
	return nil
}

func verifyDatabaseChains(ctx context.Context, path string, expectedProjects int64) error {
	database, err := sqlitev6.Open(path)
	if err != nil {
		return err
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		_ = database.Close()
		return err
	}
	rows, err := database.DB().QueryContext(ctx, `SELECT id FROM projects ORDER BY id`)
	if err != nil {
		_ = store.Close()
		return fmt.Errorf("list restored projects: %w", err)
	}
	var projectIDs []string
	for rows.Next() {
		var projectID string
		if err := rows.Scan(&projectID); err != nil {
			_ = rows.Close()
			_ = store.Close()
			return fmt.Errorf("scan restored project: %w", err)
		}
		projectIDs = append(projectIDs, projectID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = store.Close()
		return fmt.Errorf("iterate restored projects: %w", err)
	}
	if err := rows.Close(); err != nil {
		_ = store.Close()
		return fmt.Errorf("close restored project rows: %w", err)
	}
	if int64(len(projectIDs)) != expectedProjects {
		_ = store.Close()
		return fmt.Errorf("restored project count mismatch: manifest=%d actual=%d", expectedProjects, len(projectIDs))
	}
	for _, projectID := range projectIDs {
		if err := store.Verify(ctx, projectID); err != nil {
			_ = store.Close()
			return fmt.Errorf("verify restored project %s: %w", projectID, err)
		}
	}
	var busy, logFrames, checkpointed int
	checkpointErr := database.DB().QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed)
	closeErr := store.Close()
	if checkpointErr != nil {
		return fmt.Errorf("checkpoint restored database: %w", checkpointErr)
	}
	if busy != 0 || checkpointed != logFrames {
		return fmt.Errorf("checkpoint restored database incomplete: busy=%d log_frames=%d checkpointed=%d", busy, logFrames, checkpointed)
	}
	if closeErr != nil {
		return fmt.Errorf("close restored database: %w", closeErr)
	}
	return nil
}

func removeDatabaseFiles(path string) error {
	var errs []error
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func removeDatabaseSidecars(path string) error {
	var errs []error
	for _, candidate := range []string{path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("remove %s: %w", candidate, err))
		}
	}
	return errors.Join(errs...)
}

func writeFileExclusive(path string, data []byte, mode os.FileMode) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("refusing to overwrite existing file %s", path)
		}
		return fmt.Errorf("create file %s: %w", path, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write file %s: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync file %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close file %s: %w", path, err)
	}
	cleanup = false
	return nil
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open directory %s: %w", path, err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync directory %s: %w", path, err)
	}
	return nil
}

func readManifest(path string) (Manifest, error) {
	if strings.TrimSpace(path) == "" {
		return Manifest{}, errors.New("manifest path is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("open backup manifest: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode backup manifest: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return Manifest{}, errors.New("backup manifest must contain exactly one JSON object")
		}
		return Manifest{}, fmt.Errorf("decode trailing backup manifest JSON: %w", err)
	}
	if err := validateManifest(manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func validateManifest(manifest Manifest) error {
	if manifest.Format != ManifestFormat {
		return fmt.Errorf("unsupported backup manifest format %q", manifest.Format)
	}
	if manifest.ManifestVersion != ManifestVersion {
		return fmt.Errorf("unsupported backup manifest version %d", manifest.ManifestVersion)
	}
	if strings.TrimSpace(manifest.Source) == "" || strings.TrimSpace(manifest.Backup) == "" {
		return errors.New("backup manifest source and backup paths are required")
	}
	if manifest.SizeBytes <= 0 {
		return errors.New("backup manifest size must be positive")
	}
	if len(manifest.SHA256) != sha256.Size*2 {
		return errors.New("backup manifest sha256 is invalid")
	}
	if _, err := hex.DecodeString(manifest.SHA256); err != nil {
		return errors.New("backup manifest sha256 is invalid")
	}
	if manifest.SchemaVersion != sqlitev6.SchemaVersion {
		return fmt.Errorf("backup manifest schema version %d is not supported", manifest.SchemaVersion)
	}
	if manifest.ApplicationID != sqlitev6.ApplicationID {
		return fmt.Errorf("backup manifest application id %d is not supported", manifest.ApplicationID)
	}
	if manifest.ProjectCount < 0 {
		return errors.New("backup manifest project count must not be negative")
	}
	if _, err := time.Parse(time.RFC3339Nano, manifest.CreatedAt); err != nil {
		return fmt.Errorf("backup manifest created_at is invalid: %w", err)
	}
	return nil
}
