package v6

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// CommandReceipt is the durable result returned for a write command.
type CommandReceipt struct {
	ProjectID string `json:"project_id"`
	EventSeq  uint64 `json:"event_seq"`
	Revision  uint64 `json:"revision"`
}

// CommandRecord binds a command id to its first successful result and request
// fingerprint.
type CommandRecord struct {
	CommandID   string         `json:"command_id"`
	Fingerprint string         `json:"fingerprint"`
	Receipt     CommandReceipt `json:"receipt"`
}

// CommandIndex is a concurrency-safe in-memory realization of the first-wins
// idempotency rule. Persistent stores must enforce the same rule atomically.
type CommandIndex struct {
	mu      sync.RWMutex
	records map[string]CommandRecord
}

// NewCommandIndex returns an empty command index.
func NewCommandIndex() *CommandIndex {
	return &CommandIndex{records: make(map[string]CommandRecord)}
}

// Observe records a command result. The first result wins: later observations
// with the same command id return the original record with replayed=true, even
// when the request fingerprint differs. This preserves "dedupe before
// validation" semantics.
func (i *CommandIndex) Observe(record CommandRecord) (CommandRecord, bool, error) {
	if i == nil {
		return CommandRecord{}, false, errors.New("command index is nil")
	}
	if strings.TrimSpace(record.CommandID) == "" {
		return CommandRecord{}, false, errors.New("command id is required")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	// Dedupe precedes validation: a replay must return the first result even
	// when later request fields would fail today's validation.
	if existing, ok := i.records[record.CommandID]; ok {
		return existing, true, nil
	}
	if err := record.Validate(); err != nil {
		return CommandRecord{}, false, err
	}
	i.records[record.CommandID] = record
	return record, false, nil
}

// Lookup returns a previously recorded command result.
func (i *CommandIndex) Lookup(commandID string) (CommandRecord, bool) {
	if i == nil {
		return CommandRecord{}, false
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	record, ok := i.records[commandID]
	return record, ok
}

// Len returns the number of first-wins records.
func (i *CommandIndex) Len() int {
	if i == nil {
		return 0
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	return len(i.records)
}

// Validate checks a command record.
func (r CommandRecord) Validate() error {
	if strings.TrimSpace(r.CommandID) == "" {
		return errors.New("command id is required")
	}
	if !ValidChainHash(r.Fingerprint) {
		return fmt.Errorf("command fingerprint %q is invalid", r.Fingerprint)
	}
	if strings.TrimSpace(r.Receipt.ProjectID) == "" {
		return errors.New("command receipt project id is required")
	}
	if r.Receipt.EventSeq == 0 || r.Receipt.Revision == 0 {
		return errors.New("command receipt event_seq and revision are required")
	}
	return nil
}

// CommandFingerprint returns a deterministic request fingerprint. Stores may
// retain it for diagnostics, but duplicate command ids always replay first
// result rather than reject a changed fingerprint.
func CommandFingerprint(value any) (string, error) {
	data, err := canonicalJSON(value)
	if err != nil {
		return "", fmt.Errorf("encode command fingerprint: %w", err)
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
