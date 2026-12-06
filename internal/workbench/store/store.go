// Package store implements the workbench's control-plane metadata sidecar.
// It is deliberately separate from canonical Run persistence: targets,
// presets, the run index and operator audit never enter the Run journal.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/red-copilot/harness/core"
)

const (
	workbenchVersion = "workbench/v1"
	maxTargetFile    = 1 << 20
	maxPresetFile    = 4 << 20
	maxIndexLine     = 1 << 20
	maxAuditLine     = 1 << 20
)

var safeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// FileStore is the single-process sidecar implementation. A caller must hold
// the database lease for the lifetime of this store; the mutex only serializes
// goroutines inside that process.
type FileStore struct {
	root string

	mu      sync.Mutex
	targets map[string]Target

	presets []Preset
	preset  map[string]Preset

	index map[string]RunIndexRecord
	idem  map[string]string

	audit []AuditEntry
}

// Open loads and validates every sidecar file. Missing target/preset files are
// empty stores; existing malformed or oversized files fail closed.
func Open(root string) (*FileStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("workbench directory is required")
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create workbench directory: %w", err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return nil, fmt.Errorf("secure workbench directory: %w", err)
	}
	s := &FileStore{
		root: root, targets: map[string]Target{}, preset: map[string]Preset{},
		index: map[string]RunIndexRecord{}, idem: map[string]string{},
	}
	if err := s.loadTargets(); err != nil {
		return nil, err
	}
	if err := s.loadPresets(); err != nil {
		return nil, err
	}
	if err := s.loadRunIndex(); err != nil {
		return nil, err
	}
	if err := s.loadAudit(); err != nil {
		return nil, err
	}
	return s, nil
}

// Root returns the sidecar directory.
func (s *FileStore) Root() string { return s.root }

func (s *FileStore) targetsPath() string { return filepath.Join(s.root, "targets.yaml") }
func (s *FileStore) presetsPath() string { return filepath.Join(s.root, "presets.yaml") }
func (s *FileStore) indexPath() string   { return filepath.Join(s.root, "run-index.jsonl") }
func (s *FileStore) auditPath() string   { return filepath.Join(s.root, "audit.jsonl") }

func readBounded(path string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	if info.Size() > max {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, max)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary %s: %w", path, err)
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return fmt.Errorf("chmod temporary %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temporary %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temporary %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("close temporary %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

func appendLine(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxIndexLine {
		return fmt.Errorf("sidecar record exceeds %d bytes", maxIndexLine)
	}
	data = append(data, '\n')
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return fmt.Errorf("secure %s: %w", path, err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("append %s: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync %s: %w", path, err)
	}
	return file.Close()
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func contentETag(v any) (string, error) {
	data, err := core.CanonicalJSON(v)
	if err != nil {
		return "", err
	}
	return `"` + hashBytes(data) + `"`, nil
}

func validID(id string) bool { return safeID.MatchString(id) }

func copyTarget(t Target) Target {
	t.Addresses = append([]string(nil), t.Addresses...)
	return t
}

// TargetStore is the control-plane interface for external target metadata.
type TargetStore interface {
	ListTargets() []Target
	GetTarget(string) (Target, error)
	CreateTarget(Target) (Target, error)
	UpdateTarget(string, string, Target) (Target, error)
	DeleteTarget(string) error
}

// PresetStore is the read-only server-authored preset surface.
type PresetStore interface {
	Presets() []Preset
	Preset(string) (Preset, bool)
	EnsurePresetsFile() error
}

// RunIndexStore maps control-plane requests to kernel Run IDs.
type RunIndexStore interface {
	AppendRunIndex(RunIndexRecord) error
	RunIndex(string) (RunIndexRecord, bool)
	RunIndexByIDempotency(string) (RunIndexRecord, bool)
	AllRunIndex() []RunIndexRecord
}

// AuditStore is the independent operator audit hash chain.
type AuditStore interface {
	AppendAudit(AuditEntry) (AuditEntry, error)
	ListAudit(AuditFilter) []AuditEntry
	VerifyAudit() error
}

var (
	_ TargetStore   = (*FileStore)(nil)
	_ PresetStore   = (*FileStore)(nil)
	_ RunIndexStore = (*FileStore)(nil)
	_ AuditStore    = (*FileStore)(nil)
)
