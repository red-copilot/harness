package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/internal/config"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/verify"
)

// Preset is the server-authored execution configuration. Requests select a
// preset by ID and can never supply these fields themselves.
type Preset struct {
	ID            string               `yaml:"id"`
	Name          string               `yaml:"name"`
	Description   string               `yaml:"description,omitempty"`
	Reasoner      config.AgentFileSpec `yaml:"reasoner"`
	Executor      config.AgentFileSpec `yaml:"executor"`
	Policy        config.PolicyFile    `yaml:"policy,omitempty"`
	Budget        config.BudgetFile    `yaml:"budget,omitempty"`
	SecretEnv     []string             `yaml:"secret_env,omitempty"`
	WorkspaceRoot string               `yaml:"workspace_root,omitempty"`
	Verifier      *verify.Command      `yaml:"verifier,omitempty"`
}

// PresetView is the secret-free projection returned by the API.
type PresetView struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	SecretNames   []string          `json:"secret_names"`
	Policy        harness.RunPolicy `json:"policy"`
	WorkspaceRoot string            `json:"workspace_root,omitempty"`
}

type presetsFile struct {
	Version string   `yaml:"version"`
	Presets []Preset `yaml:"presets"`
}

// ValidatePreset enforces that only server-owned execution configuration can
// enter the supervisor. Secret values must be referenced through EnvFrom or
// SecretEnv; inline agent values and verifier literals are rejected.
func ValidatePreset(preset Preset) error {
	preset.ID = strings.TrimSpace(preset.ID)
	if !validID(preset.ID) {
		return errors.New("preset id must match [A-Za-z0-9][A-Za-z0-9._-]{0,127}")
	}
	if strings.TrimSpace(preset.Name) == "" {
		return errors.New("preset name is required")
	}
	if len(preset.Name) > 200 || len(preset.Description) > 4096 {
		return errors.New("preset name or description exceed the allowed size")
	}
	for role, agent := range map[string]config.AgentFileSpec{"reasoner": preset.Reasoner, "executor": preset.Executor} {
		if !validID(strings.TrimSpace(agent.ID)) {
			return fmt.Errorf("%s id is invalid", role)
		}
		if len(agent.Env) != 0 {
			return fmt.Errorf("%s env values are forbidden in presets; use env_from secret references", role)
		}
		for _, mount := range agent.Mounts {
			if err := docker.ValidateMount(mount); err != nil {
				return fmt.Errorf("%s mount: %w", role, err)
			}
		}
	}
	if preset.Verifier != nil {
		if strings.TrimSpace(preset.Verifier.Path) == "" {
			return errors.New("verifier path is required")
		}
		for _, entry := range preset.Verifier.Env {
			if strings.Contains(entry, "=") {
				return errors.New("verifier env must contain names only; values are resolved by the server")
			}
		}
	}
	if err := coreValidatePreset(preset); err != nil {
		return err
	}
	return nil
}

func coreValidatePreset(preset Preset) error {
	target := Target{ID: "preset-validation", Name: "preset-validation", Addresses: []string{"127.0.0.1"}}
	cfg := preset.FileConfig(target)
	_, err := cfg.ToKernelSpec(nil, "preset-validation")
	return err
}

// FileConfig combines the server preset with the operator-selected external
// target. The target provider remains nil because the workbench only accepts
// caller-managed external targets.
func (p Preset) FileConfig(target Target) *config.FileConfig {
	return &config.FileConfig{
		APIVersion: "harness/v4",
		Task:       harness.Task{},
		Target: config.TargetFileConfig{
			Kind: "external", ID: target.ID, Addresses: append([]string(nil), target.Addresses...),
			Isolation: string(harness.IsolationCallerManaged),
		},
		Reasoner: p.Reasoner, Executor: p.Executor, Policy: p.Policy, Budget: p.Budget,
		SecretEnv: append([]string(nil), p.SecretEnv...), WorkspaceRoot: p.WorkspaceRoot,
		Verifier: p.Verifier,
	}
}

// SecretNames returns only the names of referenced secrets.
func (p Preset) SecretNames() []string {
	seen := map[string]struct{}{}
	add := func(values ...string) {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" {
				seen[value] = struct{}{}
			}
		}
	}
	add(p.SecretEnv...)
	add(p.Reasoner.EnvFrom...)
	add(p.Executor.EnvFrom...)
	if p.Verifier != nil {
		add(p.Verifier.Env...)
	}
	out := make([]string, 0, len(seen))
	for value := range seen {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// View returns the API-safe projection.
func (p Preset) View() PresetView {
	policy := p.Policy.ToRunPolicy()
	policy.Budget = harness.Budget{
		WallTime:  time.Duration(p.Budget.WallTimeSeconds) * time.Second,
		MaxTokens: p.Budget.MaxTokens, MaxModelCalls: p.Budget.MaxModelCalls,
		MaxToolCalls: p.Budget.MaxToolCalls, MaxCostUSD: p.Budget.MaxCostUSD,
	}
	return PresetView{
		ID: p.ID, Name: p.Name, Description: p.Description,
		SecretNames: p.SecretNames(), Policy: policy,
		WorkspaceRoot: p.WorkspaceRoot,
	}
}

func (s *FileStore) loadPresets() error {
	data, err := readBounded(s.presetsPath(), maxPresetFile)
	if err != nil || len(data) == 0 {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file presetsFile
	if err := decoder.Decode(&file); err != nil {
		return fmt.Errorf("decode presets: %w", err)
	}
	if file.Version == "" {
		file.Version = workbenchVersion
	}
	if file.Version != workbenchVersion {
		return fmt.Errorf("unsupported presets version %q", file.Version)
	}
	for _, preset := range file.Presets {
		preset.ID = strings.TrimSpace(preset.ID)
		if err := ValidatePreset(preset); err != nil {
			return fmt.Errorf("preset %q: %w", preset.ID, err)
		}
		if _, exists := s.preset[preset.ID]; exists {
			return fmt.Errorf("duplicate preset id %q", preset.ID)
		}
		s.presets = append(s.presets, preset)
		s.preset[preset.ID] = preset
	}
	sort.Slice(s.presets, func(i, j int) bool { return s.presets[i].ID < s.presets[j].ID })
	return nil
}

// Presets returns a copy of all configured presets.
func (s *FileStore) Presets() []Preset {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Preset(nil), s.presets...)
}

// Preset returns one configured preset.
func (s *FileStore) Preset(id string) (Preset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	preset, ok := s.preset[id]
	return preset, ok
}

// EnsurePresetsFile is a startup helper for deployments that require a
// presets file to exist. It never writes an implicit preset.
func (s *FileStore) EnsurePresetsFile() error {
	info, err := os.Lstat(s.presetsPath())
	if err != nil {
		return fmt.Errorf("presets file is required: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("presets file must be a regular file")
	}
	return nil
}
