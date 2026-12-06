package store

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotFound is returned when a sidecar object does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned for stale ETags and immutable reference conflicts.
var ErrConflict = errors.New("conflict")

// ErrValidation marks a caller-supplied value that failed validation, as
// opposed to a storage or I/O failure.
var ErrValidation = errors.New("validation failed")

// ListTargets returns targets sorted by ID.
func (s *FileStore) ListTargets() []Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Target, 0, len(s.targets))
	for _, target := range s.targets {
		out = append(out, copyTarget(target))
	}
	sortTargets(out)
	return out
}

// GetTarget returns one target and its content ETag.
func (s *FileStore) GetTarget(id string) (Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.targets[id]
	if !ok {
		return Target{}, fmt.Errorf("%w: target %s", ErrNotFound, id)
	}
	return copyTarget(target), nil
}

// CreateTarget validates and atomically creates an external target.
func (s *FileStore) CreateTarget(target Target) (Target, error) {
	target = normalizeTarget(target)
	if err := ValidateTarget(target); err != nil {
		return Target{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.targets[target.ID]; exists {
		return Target{}, fmt.Errorf("%w: target %s already exists", ErrConflict, target.ID)
	}
	target.ETag, _ = contentETag(target)
	s.targets[target.ID] = target
	if err := s.writeTargetsLocked(); err != nil {
		delete(s.targets, target.ID)
		return Target{}, err
	}
	return copyTarget(target), nil
}

// UpdateTarget applies a whole-target replacement only when the caller's ETag
// matches the current content hash. IDs cannot be renamed because the path is
// the identity and Run references use it.
func (s *FileStore) UpdateTarget(id, ifMatch string, target Target) (Target, error) {
	target.ID = strings.TrimSpace(id)
	target = normalizeTarget(target)
	if target.ID != strings.TrimSpace(id) {
		return Target{}, fmt.Errorf("%w: target id cannot change", ErrValidation)
	}
	if ifMatch == "" {
		return Target{}, fmt.Errorf("%w: If-Match is required", ErrConflict)
	}
	if err := ValidateTarget(target); err != nil {
		return Target{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.targets[id]
	if !ok {
		return Target{}, fmt.Errorf("%w: target %s", ErrNotFound, id)
	}
	if strings.TrimSpace(ifMatch) != current.ETag {
		return Target{}, fmt.Errorf("%w: target %s changed", ErrConflict, id)
	}
	target.ETag, _ = contentETag(target)
	s.targets[id] = target
	if err := s.writeTargetsLocked(); err != nil {
		s.targets[id] = current
		return Target{}, err
	}
	return copyTarget(target), nil
}

// DeleteTarget removes a target unless any indexed Run references it.
func (s *FileStore) DeleteTarget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.targets[id]; !ok {
		return fmt.Errorf("%w: target %s", ErrNotFound, id)
	}
	for _, record := range s.index {
		if record.TargetID == id {
			return fmt.Errorf("%w: target %s is referenced by run %s", ErrConflict, id, record.RunID)
		}
	}
	removed := s.targets[id]
	delete(s.targets, id)
	if err := s.writeTargetsLocked(); err != nil {
		s.targets[id] = removed
		return err
	}
	return nil
}
