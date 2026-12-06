package store

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
)

// AuditEntry is one operator action in the independent workbench audit chain.
type AuditEntry struct {
	Seq        int64  `json:"seq"`
	PrevHash   string `json:"prev_hash"`
	Hash       string `json:"hash"`
	Actor      string `json:"actor"`
	Role       string `json:"role"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	RequestID  string `json:"request_id"`
	RemoteAddr string `json:"remote_addr"`
	At         string `json:"at"`
	Outcome    string `json:"outcome"`
	Detail     string `json:"detail,omitempty"`
}

// AuditFilter selects audit entries.
type AuditFilter struct {
	After  int64
	Limit  int
	Actor  string
	Action string
	RunID  string
}

func auditHash(entry AuditEntry) (string, error) {
	entry.Hash = ""
	data, err := core.CanonicalJSON(entry)
	if err != nil {
		return "", err
	}
	return hashBytes(data), nil
}

// AppendAudit appends one chained audit record. A failed write leaves the
// in-memory head unchanged.
func (s *FileStore) AppendAudit(entry AuditEntry) (AuditEntry, error) {
	if strings.TrimSpace(entry.Actor) == "" || strings.TrimSpace(entry.Action) == "" {
		return AuditEntry{}, fmt.Errorf("audit actor and action are required")
	}
	if entry.At == "" {
		entry.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.audit) == 0 {
		entry.Seq, entry.PrevHash = 1, ""
	} else {
		last := s.audit[len(s.audit)-1]
		entry.Seq, entry.PrevHash = last.Seq+1, last.Hash
	}
	hash, err := auditHash(entry)
	if err != nil {
		return AuditEntry{}, err
	}
	entry.Hash = hash
	if err := appendLine(s.auditPath(), entry); err != nil {
		return AuditEntry{}, err
	}
	s.audit = append(s.audit, entry)
	return entry, nil
}

// ListAudit returns entries after the cursor, up to limit.
func (s *FileStore) ListAudit(filter AuditFilter) []AuditEntry {
	if filter.Limit <= 0 || filter.Limit > 2000 {
		filter.Limit = 500
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditEntry, 0, filter.Limit)
	for _, entry := range s.audit {
		if entry.Seq <= filter.After {
			continue
		}
		if filter.Actor != "" && entry.Actor != filter.Actor {
			continue
		}
		if filter.Action != "" && entry.Action != filter.Action {
			continue
		}
		if filter.RunID != "" && entry.Target != filter.RunID {
			continue
		}
		out = append(out, entry)
		if len(out) >= filter.Limit {
			break
		}
	}
	return out
}

// VerifyAudit checks the independent audit chain without mutating it.
func (s *FileStore) VerifyAudit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return verifyAuditChain(s.audit)
}

func verifyAuditChain(entries []AuditEntry) error {
	prev := ""
	for i, entry := range entries {
		wantSeq := int64(i + 1)
		if entry.Seq != wantSeq {
			return fmt.Errorf("audit sequence mismatch at %d: got %d", i, entry.Seq)
		}
		if entry.PrevHash != prev {
			return fmt.Errorf("audit prev_hash mismatch at seq %d", entry.Seq)
		}
		hash, err := auditHash(entry)
		if err != nil {
			return err
		}
		if entry.Hash != hash {
			return fmt.Errorf("audit hash mismatch at seq %d", entry.Seq)
		}
		prev = entry.Hash
	}
	return nil
}

func (s *FileStore) loadAudit() error {
	data, err := readBounded(s.auditPath(), 1<<30)
	if err != nil || len(data) == 0 {
		return err
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 64<<10), maxAuditLine)
	line := 0
	for scanner.Scan() {
		line++
		if len(strings.TrimSpace(scanner.Text())) == 0 {
			continue
		}
		var entry AuditEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			return fmt.Errorf("decode audit line %d: %w", line, err)
		}
		s.audit = append(s.audit, entry)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read audit: %w", err)
	}
	if err := verifyAuditChain(s.audit); err != nil {
		return fmt.Errorf("audit chain invalid: %w", err)
	}
	return nil
}
