package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// RunIndexStatus is the control-plane scheduling state. It is not a kernel Run
// phase and must never be used as a success authority.
type RunIndexStatus string

const (
	IndexQueued     RunIndexStatus = "queued"
	IndexRunning    RunIndexStatus = "running"
	IndexCancelling RunIndexStatus = "cancelling"
	IndexTerminal   RunIndexStatus = "terminal"
	IndexFailed     RunIndexStatus = "failed"
	IndexCancelled  RunIndexStatus = "cancelled"
)

// RunIndexRecord maps a control-plane request to its kernel Run ID and stores
// the request needed to requeue a Run that never reached SQLite.
type RunIndexRecord struct {
	RunID          string          `json:"run_id"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	RequestDigest  string          `json:"request_digest,omitempty"`
	PresetID       string          `json:"preset_id"`
	TargetID       string          `json:"target_id"`
	WorkspaceRoot  string          `json:"workspace_root,omitempty"`
	Actor          string          `json:"actor"`
	Status         RunIndexStatus  `json:"status"`
	Error          string          `json:"error,omitempty"`
	QueuedAt       string          `json:"queued_at"`
	UpdatedAt      string          `json:"updated_at"`
	Request        json.RawMessage `json:"request,omitempty"`
}

// AppendRunIndex durably records a new index projection version.
func (s *FileStore) AppendRunIndex(record RunIndexRecord) error {
	if record.RunID == "" || record.PresetID == "" || record.TargetID == "" || record.Actor == "" {
		return errors.New("run index requires run, preset, target and actor")
	}
	if record.Status == "" {
		record.Status = IndexQueued
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if record.QueuedAt == "" {
		record.QueuedAt = now
	}
	record.UpdatedAt = now
	s.mu.Lock()
	defer s.mu.Unlock()
	if previous, ok := s.index[record.RunID]; ok {
		if record.QueuedAt == "" {
			record.QueuedAt = previous.QueuedAt
		}
		if record.IdempotencyKey == "" {
			record.IdempotencyKey = previous.IdempotencyKey
		}
		if record.RequestDigest == "" {
			record.RequestDigest = previous.RequestDigest
		}
		if record.WorkspaceRoot == "" {
			record.WorkspaceRoot = previous.WorkspaceRoot
		}
		if len(record.Request) == 0 {
			record.Request = append(json.RawMessage(nil), previous.Request...)
		}
	}
	if record.IdempotencyKey != "" {
		if existing, ok := s.idem[record.IdempotencyKey]; ok && existing != record.RunID {
			return fmt.Errorf("%w: idempotency key already belongs to run %s", ErrConflict, existing)
		}
	}
	if err := appendLine(s.indexPath(), record); err != nil {
		return err
	}
	s.index[record.RunID] = record
	if record.IdempotencyKey != "" {
		s.idem[record.IdempotencyKey] = record.RunID
	}
	return nil
}

// RunIndex returns the newest projection for one Run.
func (s *FileStore) RunIndex(runID string) (RunIndexRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.index[runID]
	return record, ok
}

// RunIndexByIDempotency returns the Run associated with a key.
func (s *FileStore) RunIndexByIDempotency(key string) (RunIndexRecord, bool) {
	if key == "" {
		return RunIndexRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	runID, ok := s.idem[key]
	if !ok {
		return RunIndexRecord{}, false
	}
	record, ok := s.index[runID]
	return record, ok
}

// AllRunIndex returns all newest projections sorted by queue creation.
func (s *FileStore) AllRunIndex() []RunIndexRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RunIndexRecord, 0, len(s.index))
	for _, record := range s.index {
		out = append(out, record)
	}
	return out
}

func (s *FileStore) loadRunIndex() error {
	data, err := readBounded(s.indexPath(), 1<<30)
	if err != nil || len(data) == 0 {
		return err
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 64<<10), maxIndexLine)
	line := 0
	for scanner.Scan() {
		line++
		if len(strings.TrimSpace(scanner.Text())) == 0 {
			continue
		}
		var record RunIndexRecord
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return fmt.Errorf("decode run-index line %d: %w", line, err)
		}
		if record.RunID == "" || record.PresetID == "" || record.TargetID == "" || record.Actor == "" || !record.Status.valid() {
			return fmt.Errorf("run-index line %d is incomplete", line)
		}
		if record.IdempotencyKey != "" {
			if existing, ok := s.idem[record.IdempotencyKey]; ok && existing != record.RunID {
				return fmt.Errorf("duplicate idempotency key %q on line %d", record.IdempotencyKey, line)
			}
			s.idem[record.IdempotencyKey] = record.RunID
		}
		s.index[record.RunID] = record
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read run index: %w", err)
	}
	return nil
}

func (status RunIndexStatus) valid() bool {
	switch status {
	case IndexQueued, IndexRunning, IndexCancelling, IndexTerminal, IndexFailed, IndexCancelled:
		return true
	default:
		return false
	}
}

func (s *FileStore) indexFileExists() bool {
	_, err := os.Stat(s.indexPath())
	return err == nil
}
