package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/red-copilot/harness/internal/lease"
)

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// cutoverOps is the I/O seam for cutover fault-injection tests.
type cutoverOps struct {
	rename          func(string, string) error
	syncFile        func(string) error
	syncDir         func(string) error
	initializeFresh func(string) error
	openFresh       func(string, *lease.Handle) (*V5Store, error)
	beforeArchive   func() error
	afterArchive    func() error
}

func defaultCutoverOps() cutoverOps {
	return cutoverOps{
		rename:          os.Rename,
		syncFile:        syncFile,
		syncDir:         syncDir,
		initializeFresh: initializeV5File,
		openFresh:       openV5WriterWithLease,
	}
}

// CutoverV5 is the one-way v8 -> v5 operator path. It verifies the v8 backup
// manifest, archives the live v8 database and sidecars, and creates a fresh
// schema-6 database at the same path. The cutover holds the writer lease from
// preflight through publication and rolls the archive back on any failure.
func CutoverV5(databasePath, manifestPath, archiveDir string) (*V5Store, error) {
	return cutoverV5(databasePath, manifestPath, archiveDir, defaultCutoverOps())
}

func cutoverV5(databasePath, manifestPath, archiveDir string, ops cutoverOps) (*V5Store, error) {
	if databasePath == "" || manifestPath == "" || archiveDir == "" {
		return nil, errors.New("database, manifest and archive paths are required")
	}
	manifest, err := VerifyBackupManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	if filepath.Clean(manifest.Source) != filepath.Clean(databasePath) {
		return nil, fmt.Errorf("backup manifest source %q does not match database %q", manifest.Source, databasePath)
	}
	// The lease covers inspection, archiving, fresh creation and publication.
	handle, err := lease.Acquire(databasePath + ".lock")
	if err != nil {
		return nil, err
	}
	releaseOnError := true
	defer func() {
		if releaseOnError {
			_ = handle.Release()
		}
	}()

	// Re-check under the lease: a crashed predecessor may have left staging
	// between an unguarded preflight and this acquisition.
	if err := refuseStaleCutoverArtifacts(databasePath, archiveDir); err != nil {
		return nil, err
	}
	if err := inspectV8Database(databasePath); err != nil {
		return nil, err
	}
	if ops.beforeArchive != nil {
		if err := ops.beforeArchive(); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(archiveDir, 0o700); err != nil {
		return nil, fmt.Errorf("create archive directory: %w", err)
	}
	stagingDir := filepath.Join(archiveDir, fmt.Sprintf(".cutover-staging-%d", time.Now().UnixNano()))
	if err := os.Mkdir(stagingDir, 0o700); err != nil {
		return nil, fmt.Errorf("create cutover staging directory: %w", err)
	}

	moved := make([]archivedMove, 0, 3)
	rollback := func() error {
		return rollbackMoves(ops, moved)
	}
	if err := archiveDatabase(databasePath, stagingDir, ops, &moved); err != nil {
		return nil, errors.Join(err, rollback(), os.Remove(stagingDir))
	}
	if err := ops.syncDir(stagingDir); err != nil {
		return nil, errors.Join(fmt.Errorf("sync staging directory: %w", err), rollback(), os.Remove(stagingDir))
	}
	if err := ops.syncDir(filepath.Dir(databasePath)); err != nil {
		return nil, errors.Join(fmt.Errorf("sync database directory: %w", err), rollback(), os.Remove(stagingDir))
	}
	if ops.afterArchive != nil {
		if err := ops.afterArchive(); err != nil {
			return nil, errors.Join(err, rollback(), os.Remove(stagingDir))
		}
	}

	tempDB := fmt.Sprintf("%s.cutover-tmp-%d", databasePath, time.Now().UnixNano())
	if err := ops.initializeFresh(tempDB); err != nil {
		return nil, errors.Join(fmt.Errorf("initialize fresh v5 database: %w", err), removeDatabaseFiles(tempDB), rollback(), os.Remove(stagingDir))
	}
	if err := ops.syncFile(tempDB); err != nil {
		return nil, errors.Join(fmt.Errorf("sync fresh v5 database: %w", err), removeDatabaseFiles(tempDB), rollback(), os.Remove(stagingDir))
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(tempDB + suffix); err == nil {
			return nil, errors.Join(fmt.Errorf("fresh v5 database left a %s sidecar", suffix), removeDatabaseFiles(tempDB), rollback(), os.Remove(stagingDir))
		}
	}
	if err := ops.rename(tempDB, databasePath); err != nil {
		return nil, errors.Join(fmt.Errorf("publish fresh v5 database: %w", err), removeDatabaseFiles(tempDB), rollback(), os.Remove(stagingDir))
	}
	if err := ops.syncDir(filepath.Dir(databasePath)); err != nil {
		return nil, errors.Join(fmt.Errorf("sync published database directory: %w", err), removeDatabaseFiles(databasePath), rollback(), os.Remove(stagingDir))
	}

	store, err := ops.openFresh(databasePath, handle)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create fresh v5 database after archiving %d files: %w", len(moved), err), removeDatabaseFiles(databasePath), rollback(), os.Remove(stagingDir))
	}

	// Promotion is the last file-moving step: staged archives land beside the
	// cutover record in archiveDir. Any failure undoes promotion, removes the
	// published database and restores the v8 files.
	archived, promoted, err := promoteArchive(archiveDir, moved, ops)
	if err != nil {
		_ = store.closeDB()
		return nil, errors.Join(err, undoPromoted(ops, promoted), removeDatabaseFiles(databasePath), rollback(), os.Remove(stagingDir))
	}
	record := map[string]any{
		"schema_version":    v5SchemaVersion,
		"source":            manifest.Source,
		"backup":            manifest.Backup,
		"backup_sha256":     manifest.SHA256,
		"backup_size_bytes": manifest.SizeBytes,
		"archived":          archived,
		"cutover_at":        time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := writeCutoverRecord(filepath.Join(archiveDir, "cutover.json"), record, ops); err != nil {
		// The fresh database is not yet a completed cutover: close it without
		// releasing the lease, remove it, and restore the archived v8 files.
		_ = store.closeDB()
		return nil, errors.Join(fmt.Errorf("write cutover record: %w", err), undoPromoted(ops, promoted), removeDatabaseFiles(databasePath), rollback(), os.Remove(stagingDir))
	}
	if err := os.Remove(stagingDir); err != nil && !os.IsNotExist(err) {
		_ = store.closeDB()
		return nil, errors.Join(fmt.Errorf("remove cutover staging directory: %w", err), undoPromoted(ops, promoted), removeDatabaseFiles(databasePath), rollback(), os.Remove(stagingDir))
	}
	releaseOnError = false
	return store, nil
}

type archivedMove struct{ source, destination string }

func archiveDatabase(databasePath, stagingDir string, ops cutoverOps, moved *[]archivedMove) error {
	// Sidecars move first so the main database is the last file to disappear.
	for _, suffix := range []string{"-wal", "-shm", ""} {
		source := databasePath + suffix
		if _, err := os.Lstat(source); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("inspect %s: %w", source, err)
		}
		destination := filepath.Join(stagingDir, filepath.Base(source))
		if _, err := os.Lstat(destination); err == nil {
			return fmt.Errorf("archive target already exists: %s", destination)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect archive target %s: %w", destination, err)
		}
		if err := ops.rename(source, destination); err != nil {
			return fmt.Errorf("archive %s: %w", source, err)
		}
		*moved = append(*moved, archivedMove{source: source, destination: destination})
	}
	return nil
}

// promoteArchive moves staged files into archiveDir and returns the final
// archive paths plus the reversible promotion moves.
func promoteArchive(archiveDir string, staged []archivedMove, ops cutoverOps) ([]string, []archivedMove, error) {
	archived := make([]string, 0, len(staged))
	promoted := make([]archivedMove, 0, len(staged))
	for _, move := range staged {
		destination := filepath.Join(archiveDir, filepath.Base(move.destination))
		if _, err := os.Lstat(destination); err == nil {
			return nil, promoted, fmt.Errorf("archive target already exists: %s", destination)
		} else if !os.IsNotExist(err) {
			return nil, promoted, fmt.Errorf("inspect archive target %s: %w", destination, err)
		}
		if err := ops.rename(move.destination, destination); err != nil {
			return nil, promoted, fmt.Errorf("archive %s: %w", move.source, err)
		}
		promoted = append(promoted, archivedMove{source: move.destination, destination: destination})
		archived = append(archived, destination)
	}
	if err := ops.syncDir(archiveDir); err != nil {
		return nil, promoted, fmt.Errorf("sync archive directory: %w", err)
	}
	return archived, promoted, nil
}

// undoPromoted moves promoted archive files back into staging.
func undoPromoted(ops cutoverOps, promoted []archivedMove) error {
	var errs []error
	for i := len(promoted) - 1; i >= 0; i-- {
		if err := ops.rename(promoted[i].destination, promoted[i].source); err != nil {
			errs = append(errs, fmt.Errorf("un-promote %s: %w", promoted[i].destination, err))
		}
	}
	return errors.Join(errs...)
}

// rollbackMoves restores archived files in reverse order.
func rollbackMoves(ops cutoverOps, moved []archivedMove) error {
	var errs []error
	for i := len(moved) - 1; i >= 0; i-- {
		if err := ops.rename(moved[i].destination, moved[i].source); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", moved[i].source, err))
		}
	}
	return errors.Join(errs...)
}

func refuseStaleCutoverArtifacts(databasePath, archiveDir string) error {
	staging, err := filepath.Glob(filepath.Join(archiveDir, ".cutover-staging-*"))
	if err != nil {
		return fmt.Errorf("inspect cutover staging: %w", err)
	}
	if len(staging) > 0 {
		return fmt.Errorf("stale cutover staging directory %s; resolve the previous cutover before retrying", staging[0])
	}
	temps, err := filepath.Glob(databasePath + ".cutover-tmp-*")
	if err != nil {
		return fmt.Errorf("inspect cutover temp files: %w", err)
	}
	if len(temps) > 0 {
		return fmt.Errorf("stale cutover temp database %s; resolve the previous cutover before retrying", temps[0])
	}
	return nil
}

func removeDatabaseFiles(path string) error {
	var errs []error
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func writeCutoverRecord(path string, record map[string]any, ops cutoverOps) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	temp := fmt.Sprintf("%s.tmp-%d", path, time.Now().UnixNano())
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	if err := ops.syncFile(temp); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if err := ops.rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return ops.syncDir(filepath.Dir(path))
}

// initializeV5File creates a closed, sidecar-free schema-6 database at path.
// Publication is a single rename, so the fresh file must not leave WAL/SHM.
func initializeV5File(path string) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create v5 database directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("create fresh v5 database file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close fresh v5 database file: %w", err)
	}
	db, err := sql.Open("sqlite", v5DSN(path, false))
	if err != nil {
		return fmt.Errorf("open fresh v5 sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &V5Store{db: db, path: path}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.initializeSchema(ctx); err != nil {
		_ = db.Close()
		return err
	}
	// Deliberately no WAL here: a clean close must leave exactly one file.
	for _, pragma := range []string{"PRAGMA busy_timeout=5000", "PRAGMA foreign_keys=ON"} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			_ = db.Close()
			return fmt.Errorf("%s: %w", pragma, err)
		}
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close fresh v5 sqlite: %w", err)
	}
	return nil
}

func inspectV8Database(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("inspect live database: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("open live database: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_meta LIMIT 1`).Scan(&version); err != nil {
		return fmt.Errorf("live database is not a readable v8 database: %w", err)
	}
	if version != 8 {
		return fmt.Errorf("live database schema version is %d, want 8", version)
	}
	return nil
}
