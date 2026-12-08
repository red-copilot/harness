package arena

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// StaticArena is one already-provisioned target: an engagement or a
// reproduction, with no task pool and no submission API. Close is a no-op
// because there is nothing the adapter provided, and Submit is unsupported
// because a human judges a report, not a flag endpoint.
type StaticArena struct {
	cfg Config
}

// NewStatic validates a static config.
func NewStatic(cfg Config) (*StaticArena, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Kind != KindStatic {
		return nil, fmt.Errorf("arena: NewStatic requires kind static, have %q", cfg.Kind)
	}
	return &StaticArena{cfg: cfg}, nil
}

// Tasks returns the single engagement target.
func (s *StaticArena) Tasks(context.Context) ([]Task, error) {
	id := s.cfg.Static.ID
	if id == "" {
		id = "target"
	}
	weight := s.cfg.Static.Weight
	if weight == 0 {
		weight = 1
	}
	return []Task{{
		ID:      id,
		Prompt:  s.cfg.Static.Prompt,
		Targets: append([]string(nil), s.cfg.Static.Targets...),
		Weight:  weight,
	}}, nil
}

// Start returns the declared targets: the environment already exists.
func (s *StaticArena) Start(_ context.Context, id string) (Binding, error) {
	return Binding{TaskID: id, Targets: append([]string(nil), s.cfg.Static.Targets...)}, nil
}

// Submit reports that scoring is out of band.
func (s *StaticArena) Submit(context.Context, string, Submission) (Credit, error) {
	return Credit{}, fmt.Errorf("arena: submit: %w", ErrUnsupported)
}

// Close is a no-op: the adapter owns nothing to release.
func (s *StaticArena) Close(context.Context, string) error { return nil }

// Budget returns the declared budget when one is configured.
func (s *StaticArena) Budget(context.Context) (Budget, error) {
	declared := s.cfg.DeclaredBudget()
	if declared == (Budget{}) {
		return Budget{}, fmt.Errorf("arena: budget: %w", ErrUnsupported)
	}
	return declared, nil
}

// FileArena reads tasks from a list and appends submissions to a result file
// for a judge that runs later. It exists to prove the contract is not HTTP
// shaped: same five verbs, no network.
type FileArena struct {
	cfg Config
	mu  sync.Mutex
	now func() time.Time
}

// NewFile validates a file config.
func NewFile(cfg Config) (*FileArena, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Kind != KindFile {
		return nil, fmt.Errorf("arena: NewFile requires kind file, have %q", cfg.Kind)
	}
	return &FileArena{cfg: cfg, now: time.Now}, nil
}

type fileTask struct {
	ID        string   `json:"id" yaml:"id"`
	Prompt    string   `json:"prompt" yaml:"prompt"`
	Artifacts []string `json:"artifacts,omitempty" yaml:"artifacts,omitempty"`
	Targets   []string `json:"targets,omitempty" yaml:"targets,omitempty"`
	Weight    float64  `json:"weight,omitempty" yaml:"weight,omitempty"`
}

// Tasks loads the task list. Unknown fields are rejected so a misspelled key
// cannot silently drop an artifact.
func (f *FileArena) Tasks(context.Context) ([]Task, error) {
	raw, err := os.ReadFile(f.cfg.File.Tasks)
	if err != nil {
		return nil, fmt.Errorf("arena: read %s: %w", f.cfg.File.Tasks, err)
	}
	var listed []fileTask
	if err := decodeStrict(f.cfg.File.Tasks, raw, &listed); err != nil {
		return nil, err
	}
	tasks := make([]Task, 0, len(listed))
	for index, item := range listed {
		if item.ID == "" || item.Prompt == "" {
			return nil, fmt.Errorf("arena: %s: task %d needs id and prompt", f.cfg.File.Tasks, index)
		}
		tasks = append(tasks, Task{
			ID: item.ID, Prompt: item.Prompt,
			Artifacts: item.Artifacts, Targets: item.Targets, Weight: item.Weight,
		})
	}
	return tasks, nil
}

// Start is unsupported: a file arena's targets travel with each task.
func (f *FileArena) Start(context.Context, string) (Binding, error) {
	return Binding{}, fmt.Errorf("arena: start: %w", ErrUnsupported)
}

type fileSubmission struct {
	TaskID string `json:"task_id"`
	Kind   string `json:"kind,omitempty"`
	Value  string `json:"value"`
	At     string `json:"at"`
}

// Submit records the answer and reports it as pending. It never claims
// acceptance: only the offline judge may do that.
func (f *FileArena) Submit(_ context.Context, id string, submission Submission) (Credit, error) {
	record := fileSubmission{TaskID: id, Kind: submission.Kind, Value: submission.Value, At: f.now().UTC().Format(time.RFC3339)}
	line, err := json.Marshal(record)
	if err != nil {
		return Credit{}, fmt.Errorf("arena: encode submission: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	file, err := os.OpenFile(f.cfg.File.Results, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return Credit{}, fmt.Errorf("arena: open %s: %w", f.cfg.File.Results, err)
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return Credit{}, fmt.Errorf("arena: append %s: %w", f.cfg.File.Results, err)
	}
	return Credit{Pending: true, Code: "recorded", Message: "awaiting offline judge"}, nil
}

// Close is a no-op: files need no release.
func (f *FileArena) Close(context.Context, string) error { return nil }

// Budget returns the declared budget when one is configured.
func (f *FileArena) Budget(context.Context) (Budget, error) {
	declared := f.cfg.DeclaredBudget()
	if declared == (Budget{}) {
		return Budget{}, fmt.Errorf("arena: budget: %w", ErrUnsupported)
	}
	return declared, nil
}
