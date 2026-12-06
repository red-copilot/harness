package store

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Target is an operator-declared external target. It is authorization input,
// not a network ACL.
type Target struct {
	ID        string   `json:"id" yaml:"id"`
	Name      string   `json:"name" yaml:"name"`
	Addresses []string `json:"addresses" yaml:"addresses"`
	Notes     string   `json:"notes,omitempty" yaml:"notes,omitempty"`
	ETag      string   `json:"etag,omitempty" yaml:"-"`
}

type targetsFile struct {
	Version string   `yaml:"version"`
	Targets []Target `yaml:"targets"`
}

// ValidateTarget rejects malformed external target declarations.
func ValidateTarget(target Target) error {
	if !validID(strings.TrimSpace(target.ID)) {
		return errors.New("target id must match [A-Za-z0-9][A-Za-z0-9._-]{0,127}")
	}
	if strings.TrimSpace(target.Name) == "" {
		return errors.New("target name is required")
	}
	if len(target.Name) > 200 || len(target.Notes) > 8192 {
		return errors.New("target name or notes exceed the allowed size")
	}
	if len(target.Addresses) == 0 || len(target.Addresses) > 64 {
		return errors.New("target requires between 1 and 64 addresses")
	}
	for i, address := range target.Addresses {
		address = strings.TrimSpace(address)
		if address == "" || len(address) > 512 {
			return fmt.Errorf("target address %d is empty or too long", i)
		}
		for _, r := range address {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("target address %d contains control characters", i)
			}
		}
	}
	return nil
}

func normalizeTarget(target Target) Target {
	target.ID = strings.TrimSpace(target.ID)
	target.Name = strings.TrimSpace(target.Name)
	target.Notes = strings.TrimSpace(target.Notes)
	for i := range target.Addresses {
		target.Addresses[i] = strings.TrimSpace(target.Addresses[i])
	}
	target.ETag = ""
	return target
}

func (s *FileStore) loadTargets() error {
	data, err := readBounded(s.targetsPath(), maxTargetFile)
	if err != nil || len(data) == 0 {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file targetsFile
	if err := decoder.Decode(&file); err != nil {
		return fmt.Errorf("decode targets: %w", err)
	}
	if file.Version == "" {
		file.Version = workbenchVersion
	}
	if file.Version != workbenchVersion {
		return fmt.Errorf("unsupported targets version %q", file.Version)
	}
	for _, target := range file.Targets {
		target = normalizeTarget(target)
		if err := ValidateTarget(target); err != nil {
			return fmt.Errorf("target %q: %w", target.ID, err)
		}
		if _, exists := s.targets[target.ID]; exists {
			return fmt.Errorf("duplicate target id %q", target.ID)
		}
		target.ETag, err = contentETag(target)
		if err != nil {
			return err
		}
		s.targets[target.ID] = target
	}
	return nil
}

func (s *FileStore) writeTargetsLocked() error {
	targets := make([]Target, 0, len(s.targets))
	for _, target := range s.targets {
		targets = append(targets, target)
	}
	sortTargets(targets)
	data, err := yaml.Marshal(targetsFile{Version: workbenchVersion, Targets: targets})
	if err != nil {
		return fmt.Errorf("encode targets: %w", err)
	}
	return atomicWrite(s.targetsPath(), data, 0o600)
}
