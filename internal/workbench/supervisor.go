// Package workbench is the stateful control plane around kernel.Runner. It
// never writes the Journal directly: Run mutations cross only the Runner port.
package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
	"github.com/red-copilot/harness/sandbox/docker"
	"github.com/red-copilot/harness/store/sqlite"
	"github.com/red-copilot/harness/verify"
)

// RecoveryPolicy controls startup treatment of non-terminal Runs.
type RecoveryPolicy string

const (
	RecoveryInterrupt RecoveryPolicy = "interrupt"
	RecoveryResume    RecoveryPolicy = "resume"
	RecoveryNone      RecoveryPolicy = "none"
)

// Config wires the supervisor. ReadStore is an independent read-only
// connection; WriteStore is owned by Runner.Close.
type Config struct {
	Sidecar     *store.FileStore
	Bridge      *sqlite.V4Bridge
	ReadStore   *sqlite.Store
	Runner      *kernel.Runner
	Starter     *docker.Runner
	IDs         engine.IDSource
	Secrets     engine.SecretSource
	Owner       string
	MaxRuns     int
	MaxQueued   int
	Recovery    RecoveryPolicy
	BaseContext context.Context
}

// Supervisor owns the queue, active Run map and control-plane metadata.
type Supervisor struct {
	sidecar   *store.FileStore
	bridge    *sqlite.V4Bridge
	readStore *sqlite.Store
	runner    *kernel.Runner
	starter   *docker.Runner
	ids       engine.IDSource
	secrets   engine.SecretSource
	owner     string
	maxRuns   int
	maxQueued int
	recovery  RecoveryPolicy

	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	queue     []*queuedRun
	queued    map[string]*queuedRun
	active    map[string]*activeRun
	closed    bool
	wake      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

type queuedRun struct {
	request StartRequest
	actor   auth.Principal
	runID   string
	// target pins the authorization input accepted with the request.
	target *store.Target
}

type activeRun struct {
	run             *kernel.Run
	cancelRequested bool
}

// New validates dependencies and returns a supervisor ready for recovery.
func New(cfg Config) (*Supervisor, error) {
	if cfg.Sidecar == nil || cfg.Bridge == nil || cfg.ReadStore == nil || cfg.Runner == nil || cfg.Starter == nil || cfg.IDs == nil {
		return nil, errors.New("workbench supervisor dependencies are required")
	}
	if cfg.MaxRuns < 0 || cfg.MaxQueued < 0 {
		return nil, errors.New("max runs and max queued must not be negative")
	}
	if cfg.MaxRuns == 0 {
		cfg.MaxRuns = 2
	}
	if cfg.MaxQueued == 0 {
		cfg.MaxQueued = 8
	}
	if cfg.Recovery == "" {
		cfg.Recovery = RecoveryInterrupt
	}
	switch cfg.Recovery {
	case RecoveryInterrupt, RecoveryResume, RecoveryNone:
	default:
		return nil, fmt.Errorf("unsupported recovery policy %q", cfg.Recovery)
	}
	if cfg.BaseContext == nil {
		cfg.BaseContext = context.Background()
	}
	ctx, cancel := context.WithCancel(cfg.BaseContext)
	return &Supervisor{
		sidecar: cfg.Sidecar, bridge: cfg.Bridge, readStore: cfg.ReadStore, runner: cfg.Runner,
		starter: cfg.Starter, ids: cfg.IDs, secrets: cfg.Secrets, owner: cfg.Owner,
		maxRuns: cfg.MaxRuns, maxQueued: cfg.MaxQueued, recovery: cfg.Recovery, ctx: ctx, cancel: cancel,
		queued: map[string]*queuedRun{}, active: map[string]*activeRun{}, wake: make(chan struct{}, 1),
	}, nil
}

// Sidecar exposes the metadata store to composition roots and health handlers.
func (s *Supervisor) Sidecar() *store.FileStore { return s.sidecar }

// Start validates and durably queues a Run, then wakes the scheduler. Request
// context is intentionally not used for the Run lifetime.
func (s *Supervisor) Start(_ context.Context, actor auth.Principal, req StartRequest) (StartResult, error) {
	req.PresetID = strings.TrimSpace(req.PresetID)
	req.TargetID = strings.TrimSpace(req.TargetID)
	req.Task.ID = strings.TrimSpace(req.Task.ID)
	req.Task.Objective = strings.TrimSpace(req.Task.Objective)
	if req.PresetID == "" || req.TargetID == "" || req.Task.Objective == "" {
		return StartResult{}, NewError("invalid_request", "preset_id, target_id and task.objective are required")
	}
	if len(req.Task.Objective) > 64<<10 || len(req.Task.ID) > 256 {
		return StartResult{}, NewError("invalid_request", "task objective or id exceeds the allowed size")
	}
	preset, ok := s.sidecar.Preset(req.PresetID)
	if !ok {
		return StartResult{}, NewError("not_found", "preset not found")
	}
	target, err := s.sidecar.GetTarget(req.TargetID)
	if err != nil {
		return StartResult{}, NewError("not_found", "target not found")
	}
	// Snapshot the authorization input at acceptance time. Operators may edit
	// target addresses later; a queued Run must keep the addresses it was
	// authorized against.
	targetSnapshot := target
	requestRaw, err := core.CanonicalJSON(req)
	if err != nil {
		return StartResult{}, err
	}
	requestDigest := sha256.Sum256(requestRaw)
	digest := hex.EncodeToString(requestDigest[:])
	if req.IdempotencyKey != "" {
		if existing, ok := s.sidecar.RunIndexByIDempotency(req.IdempotencyKey); ok {
			return s.reuseResult(existing, digest)
		}
	}
	runID, err := s.ids.NewRunID()
	if err != nil {
		return StartResult{}, err
	}
	if req.Task.ID == "" {
		suffix := runID
		if len(suffix) > 12 {
			suffix = suffix[:12]
		}
		req.Task.ID = "task-" + suffix
	}
	if _, err := s.specFor(req, runID, &targetSnapshot); err != nil {
		return StartResult{}, err
	}
	payload, err := json.Marshal(QueuedRequest{
		Request: req, Actor: actor.Name, ActorRole: string(actor.Role), TaskID: req.Task.ID,
		Target: &targetSnapshot,
	})
	if err != nil {
		return StartResult{}, err
	}
	record := store.RunIndexRecord{
		RunID: runID, IdempotencyKey: req.IdempotencyKey, RequestDigest: digest,
		PresetID: req.PresetID, TargetID: req.TargetID, WorkspaceRoot: preset.WorkspaceRoot,
		Actor: actor.Name, Status: store.IndexQueued, Request: payload,
	}
	item := &queuedRun{request: req, actor: actor, runID: runID, target: &targetSnapshot}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return StartResult{}, NewError("run_not_live", "control plane is shutting down")
	}
	if len(s.queue) >= s.maxQueued {
		s.mu.Unlock()
		return StartResult{}, &Error{Code: "capacity_exhausted", Message: "workbench queue is full", RetryAfter: 5}
	}
	if err := s.sidecar.AppendRunIndex(record); err != nil {
		s.mu.Unlock()
		if errors.Is(err, store.ErrConflict) && req.IdempotencyKey != "" {
			if existing, ok := s.sidecar.RunIndexByIDempotency(req.IdempotencyKey); ok {
				// Two concurrent requests can both pass the pre-check. The
				// loser must only reuse a Run when it is the same request;
				// otherwise it would act under another request's run.
				return s.reuseResult(existing, digest)
			}
		}
		return StartResult{}, err
	}
	s.queue = append(s.queue, item)
	s.queued[runID] = item
	s.mu.Unlock()
	s.signal()
	return StartResult{RunID: runID, Phase: string(store.IndexQueued), StreamURL: "/api/runs/" + runID + "/stream"}, nil
}

// reuseResult returns the existing Run for an idempotency key only when the
// recorded request digest matches. A mismatched digest is a conflict, never a
// silent reuse under another request's authorization.
func (s *Supervisor) reuseResult(existing store.RunIndexRecord, digest string) (StartResult, error) {
	if existing.RequestDigest != "" && existing.RequestDigest != digest {
		return StartResult{}, NewError("conflict", "idempotency key was used with a different request")
	}
	return StartResult{
		RunID: existing.RunID, Phase: string(existing.Status),
		StreamURL: "/api/runs/" + existing.RunID + "/stream", Reused: true,
	}, nil
}

func (s *Supervisor) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run starts the scheduler loop.
func (s *Supervisor) Run() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-s.wake:
				s.dispatch()
			}
		}
	}()
}

func (s *Supervisor) dispatch() {
	for {
		s.mu.Lock()
		if s.closed || len(s.active) >= s.maxRuns || len(s.queue) == 0 {
			s.mu.Unlock()
			return
		}
		item := s.queue[0]
		s.queue = s.queue[1:]
		delete(s.queued, item.runID)
		s.active[item.runID] = &activeRun{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.startQueued(item)
	}
}

func (s *Supervisor) startQueued(item *queuedRun) {
	defer s.wg.Done()
	spec, err := s.specFor(item.request, item.runID, item.target)
	if err != nil {
		s.finishFailed(item.runID, err)
		return
	}
	run, err := s.runner.StartWithID(s.ctx, spec, item.runID)
	if err != nil {
		s.finishFailed(item.runID, err)
		return
	}
	s.mu.Lock()
	active := s.active[item.runID]
	if active != nil {
		active.run = run
	}
	cancelRequested := active != nil && active.cancelRequested
	s.mu.Unlock()
	if cancelRequested {
		_ = run.Cancel(context.Background())
	}
	_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: item.runID, PresetID: item.request.PresetID, TargetID: item.request.TargetID,
		Actor: item.actor.Name, Status: store.IndexRunning,
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.waitRun(item.runID, run, item.actor)
	}()
}

func (s *Supervisor) waitRun(runID string, run *kernel.Run, actor auth.Principal) {
	result, _ := run.Wait(context.Background())
	status := store.IndexTerminal
	if result.Outcome == core.OutcomeCancelled {
		status = store.IndexCancelled
	}
	_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: runID, PresetID: indexValue(s.sidecar, runID, "preset"), TargetID: indexValue(s.sidecar, runID, "target"),
		Actor: actor.Name, Status: status,
	})
	s.mu.Lock()
	delete(s.active, runID)
	s.mu.Unlock()
	s.signal()
}

func indexValue(sidecar *store.FileStore, runID, field string) string {
	record, _ := sidecar.RunIndex(runID)
	if field == "preset" {
		return record.PresetID
	}
	return record.TargetID
}

func (s *Supervisor) finishFailed(runID string, err error) {
	record, _ := s.sidecar.RunIndex(runID)
	message := err.Error()
	if len(message) > 4096 {
		message = message[:4096]
	}
	_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: runID, PresetID: record.PresetID, TargetID: record.TargetID,
		Actor: record.Actor, Status: store.IndexFailed, Error: message, QueuedAt: record.QueuedAt,
	})
	s.mu.Lock()
	delete(s.active, runID)
	s.mu.Unlock()
	s.signal()
}

// Cancel cancels a queued or live Run owned by this process.
func (s *Supervisor) Cancel(_ context.Context, runID string) error {
	runID = strings.TrimSpace(runID)
	s.mu.Lock()
	if s.queued[runID] != nil {
		record, _ := s.sidecar.RunIndex(runID)
		// Persist the cancellation before dropping the in-memory queue entry.
		// If this write fails the caller sees an error and the Run stays
		// queued; if the process dies after it succeeds, recovery will not
		// resurrect the Run.
		if err := s.sidecar.AppendRunIndex(store.RunIndexRecord{
			RunID: runID, PresetID: record.PresetID, TargetID: record.TargetID,
			Actor: record.Actor, Status: store.IndexCancelled, QueuedAt: record.QueuedAt,
		}); err != nil {
			s.mu.Unlock()
			return err
		}
		for i, candidate := range s.queue {
			if candidate.runID == runID {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				break
			}
		}
		delete(s.queued, runID)
		s.mu.Unlock()
		s.signal()
		return nil
	}
	active := s.active[runID]
	if active == nil {
		s.mu.Unlock()
		return NewError("run_not_live", "run is not live in this control plane")
	}
	record, _ := s.sidecar.RunIndex(runID)
	// A durable cancellation intent is what recovery consults. Without it a
	// crash between here and the terminal journal write could restart the Run.
	if err := s.sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: runID, PresetID: record.PresetID, TargetID: record.TargetID,
		Actor: record.Actor, Status: store.IndexCancelling, QueuedAt: record.QueuedAt,
	}); err != nil {
		s.mu.Unlock()
		return err
	}
	active.cancelRequested = true
	run := active.run
	s.mu.Unlock()
	if run == nil {
		return nil
	}
	return run.Cancel(context.Background())
}

// Resume starts a previously interrupted Run through kernel.Runner.Resume.
func (s *Supervisor) Resume(ctx context.Context, runID, presetID string) error {
	runID = strings.TrimSpace(runID)
	record, ok := s.sidecar.RunIndex(runID)
	if !ok {
		return NewError("not_found", "run index entry not found")
	}
	if presetID != "" && presetID != record.PresetID {
		return NewError("conflict", "preset binding does not match the run index")
	}
	state, err := s.bridge.State(ctx, runID)
	if err != nil {
		return NewError("not_found", "run not found")
	}
	if state.Phase == core.PhaseTerminal {
		return NewError("conflict", "run is already terminal")
	}
	var queued QueuedRequest
	if len(record.Request) == 0 || json.Unmarshal(record.Request, &queued) != nil {
		return NewError("conflict", "run index has no resumable request")
	}
	spec, err := s.specFor(queued.Request, runID, queued.Target)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.active[runID] != nil || s.queued[runID] != nil {
		s.mu.Unlock()
		return NewError("conflict", "run is already active")
	}
	s.active[runID] = &activeRun{}
	s.mu.Unlock()
	s.wg.Add(1)
	go s.resumeRun(runID, record, queued, spec)
	return nil
}

func (s *Supervisor) resumeRun(runID string, record store.RunIndexRecord, queued QueuedRequest, spec kernel.Spec) {
	defer s.wg.Done()
	run, err := s.runner.Resume(s.ctx, runID, spec)
	if err != nil {
		s.finishFailed(runID, err)
		return
	}
	s.mu.Lock()
	active := s.active[runID]
	if active != nil {
		active.run = run
	}
	cancelRequested := active != nil && active.cancelRequested
	s.mu.Unlock()
	if cancelRequested {
		_ = run.Cancel(context.Background())
	}
	_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
		RunID: runID, PresetID: record.PresetID, TargetID: record.TargetID,
		Actor: queued.Actor, Status: store.IndexRunning, QueuedAt: record.QueuedAt,
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.waitRun(runID, run, auth.Principal{Name: queued.Actor, Role: auth.Role(queued.ActorRole)})
	}()
}

// InjectHint atomically rewrites the configured workspace-relative hint file.
func (s *Supervisor) InjectHint(_ context.Context, runID, text string) error {
	runID = strings.TrimSpace(runID)
	text = strings.TrimSpace(text)
	if runID == "" || text == "" || len(text) > 64<<10 {
		return NewError("invalid_request", "run id and a bounded hint are required")
	}
	s.mu.Lock()
	active := s.active[runID]
	live := active != nil && active.run != nil
	s.mu.Unlock()
	if !live {
		return NewError("run_not_live", "run is not live in this control plane")
	}
	manifest, err := s.bridge.Manifest(context.Background(), runID)
	if err != nil {
		return err
	}
	rel := strings.TrimSpace(manifest.Policy.Exploration.HintFile)
	if rel == "" {
		return NewError("conflict", "preset does not declare a hint_file")
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return NewError("conflict", "hint_file escapes the run workspace")
	}
	record, _ := s.sidecar.RunIndex(runID)
	preset, ok := s.sidecar.Preset(record.PresetID)
	if !ok {
		return NewError("conflict", "preset no longer exists")
	}
	root := record.WorkspaceRoot
	if root == "" {
		root = preset.WorkspaceRoot
	}
	if root == "" {
		root = ".harness/workspaces"
	}
	dir := filepath.Join(root, runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create hint directory: %w", err)
	}
	path := filepath.Join(dir, clean)
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("create hint parent: %w", err)
	}
	evalRoot, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve hint workspace: %w", err)
	}
	evalParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("resolve hint parent: %w", err)
	}
	relParent, err := filepath.Rel(evalRoot, evalParent)
	if err != nil || relParent == ".." || strings.HasPrefix(relParent, ".."+string(filepath.Separator)) {
		return NewError("conflict", "hint path escapes the run workspace")
	}
	path = filepath.Join(evalParent, filepath.Base(clean))
	tmp, err := os.CreateTemp(evalParent, ".hint-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(text + "\n"); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// InterruptRun finalizes an unowned Run as interrupted through the sealed
// bridge path. It refuses when this process has any queued or active runner.
func (s *Supervisor) InterruptRun(ctx context.Context, runID string) error {
	s.mu.Lock()
	occupied := s.active[runID] != nil || s.queued[runID] != nil
	s.mu.Unlock()
	if occupied {
		return NewError("run_not_live", "run is owned by this control plane; use cancel")
	}
	state, err := s.bridge.State(ctx, runID)
	if err != nil {
		return NewError("not_found", "run not found")
	}
	if state.Phase == core.PhaseTerminal {
		return NewError("conflict", "run is already terminal")
	}
	return interruptBridgeRun(ctx, s.bridge, state, "operator interrupt")
}

func interruptBridgeRun(ctx context.Context, bridge *sqlite.V4Bridge, state core.State, reason string) error {
	now := time.Now().UTC()
	record, err := core.NewRecord(state.RunID, state.HeadSeq+1, core.RecordRunInterrupted, now, core.RunInterruptedRecord{
		Reason: reason, Operator: "workbench", At: now,
	}, state.HeadHash)
	if err != nil {
		return err
	}
	sealed, err := core.NewRedactor().SealFinalization(core.Finalization{
		RunID: state.RunID, ExpectedHead: state.HeadSeq, Outcome: core.OutcomeInterrupted,
		Error: reason, Records: []core.Record{record}, FinishedAt: now,
	})
	if err != nil {
		return err
	}
	if _, err := bridge.Interrupt(ctx, sealed); err != nil {
		if errors.Is(err, core.ErrStaleHead) || errors.Is(err, core.ErrTerminal) {
			return NewError("conflict", "run changed while interrupting")
		}
		return err
	}
	return nil
}

// Recover applies the configured startup recovery policy.
func (s *Supervisor) Recover(ctx context.Context) error {
	switch s.configRecovery() {
	case RecoveryNone:
		for _, record := range s.sortedIndex() {
			if record.Status != store.IndexQueued {
				continue
			}
			if err := s.enqueueRecovered(record); err != nil {
				return fmt.Errorf("requeue run %s: %w", record.RunID, err)
			}
		}
		return nil
	case RecoveryInterrupt:
		states, err := s.bridge.NonTerminal(ctx)
		if err != nil {
			return err
		}
		for _, state := range states {
			if err := interruptBridgeRun(ctx, s.bridge, state, "workbench startup recovery"); err != nil {
				_ = s.auditSystem("run.recover.interrupt", state.RunID, "failure", err.Error())
				return fmt.Errorf("interrupt run %s: %w", state.RunID, err)
			}
			if err := s.auditSystem("run.recover.interrupt", state.RunID, "success", "startup recovery"); err != nil {
				return err
			}
			if record, ok := s.sidecar.RunIndex(state.RunID); ok {
				status := store.IndexTerminal
				if record.Status == store.IndexCancelling {
					status = store.IndexCancelled
				}
				_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
					RunID: record.RunID, PresetID: record.PresetID, TargetID: record.TargetID,
					Actor: record.Actor, Status: status, Error: "startup recovery interrupted", QueuedAt: record.QueuedAt,
				})
			}
		}
		for _, record := range s.sortedIndex() {
			if record.Status == store.IndexQueued {
				_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
					RunID: record.RunID, PresetID: record.PresetID, TargetID: record.TargetID,
					Actor: record.Actor, Status: store.IndexCancelled, QueuedAt: record.QueuedAt,
				})
			}
		}
		return nil
	case RecoveryResume:
		states, err := s.bridge.NonTerminal(ctx)
		if err != nil {
			return err
		}
		stateIDs := make(map[string]struct{}, len(states))
		for _, state := range states {
			stateIDs[state.RunID] = struct{}{}
			record, ok := s.sidecar.RunIndex(state.RunID)
			if !ok {
				return fmt.Errorf("run %s has no workbench preset/target binding", state.RunID)
			}
			if record.Status == store.IndexCancelling {
				// The operator cancelled before the crash. Finish the intent
				// durably instead of resurrecting the Run.
				if err := interruptBridgeRun(ctx, s.bridge, state, "cancellation completed during recovery"); err != nil {
					return fmt.Errorf("cancel run %s during recovery: %w", state.RunID, err)
				}
				_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
					RunID: record.RunID, PresetID: record.PresetID, TargetID: record.TargetID,
					Actor: record.Actor, Status: store.IndexCancelled,
					Error: "cancellation completed during recovery", QueuedAt: record.QueuedAt,
				})
				_ = s.auditSystem("run.recover.cancel", state.RunID, "success", "cancellation completed during recovery")
				continue
			}
			if _, err := s.specForRequestJSON(record.Request, state.RunID); err != nil {
				return fmt.Errorf("run %s cannot resume: %w", state.RunID, err)
			}
			if err := s.Resume(ctx, state.RunID, record.PresetID); err != nil {
				_ = s.auditSystem("run.recover.resume", state.RunID, "failure", err.Error())
				return fmt.Errorf("resume run %s: %w", state.RunID, err)
			}
			if err := s.auditSystem("run.recover.resume", state.RunID, "success", "startup recovery"); err != nil {
				return err
			}
		}
		for _, record := range s.sortedIndex() {
			if record.Status != store.IndexQueued {
				continue
			}
			if _, exists := stateIDs[record.RunID]; exists {
				continue
			}
			if err := s.enqueueRecovered(record); err != nil {
				return fmt.Errorf("requeue run %s: %w", record.RunID, err)
			}
		}
		return nil
	default:
		return errors.New("unknown recovery policy")
	}
}

func (s *Supervisor) auditSystem(action, target, outcome, detail string) error {
	_, err := s.sidecar.AppendAudit(store.AuditEntry{
		Actor: "system", Role: string(auth.RoleAdmin), Action: action, Target: target,
		RequestID: "startup", RemoteAddr: "local", Outcome: outcome, Detail: detail,
	})
	return err
}

func (s *Supervisor) enqueueRecovered(record store.RunIndexRecord) error {
	var queued QueuedRequest
	if len(record.Request) == 0 || json.Unmarshal(record.Request, &queued) != nil {
		return errors.New("run index request is malformed")
	}
	target := queued.Target
	if target == nil {
		// Legacy index entries predate the snapshot. Pin the current target now
		// rather than resolving it again at dispatch time.
		current, err := s.sidecar.GetTarget(queued.Request.TargetID)
		if err != nil {
			return err
		}
		target = &current
	}
	if _, err := s.specFor(queued.Request, record.RunID, target); err != nil {
		return err
	}
	role := auth.Role(queued.ActorRole)
	if _, ok := auth.ScopesForRole(role); !ok {
		role = auth.RoleOperator
	}
	item := &queuedRun{
		request: queued.Request, actor: auth.Principal{Name: queued.Actor, Role: role},
		runID: record.RunID, target: target,
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("control plane is closed")
	}
	if len(s.queue) >= s.maxQueued {
		s.mu.Unlock()
		return errors.New("queue is full")
	}
	s.queue = append(s.queue, item)
	s.queued[record.RunID] = item
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *Supervisor) configRecovery() RecoveryPolicy {
	if s.recovery == "" {
		return RecoveryInterrupt
	}
	return s.recovery
}

// Close stops queued work, cancels active Runs through Runner.Close and waits
// for scheduling goroutines. Runner.Close also closes the write connection.
func (s *Supervisor) Close(ctx context.Context) error {
	var err error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		queued := append([]*queuedRun(nil), s.queue...)
		s.queue = nil
		s.queued = map[string]*queuedRun{}
		s.mu.Unlock()
		for _, item := range queued {
			record, _ := s.sidecar.RunIndex(item.runID)
			_ = s.sidecar.AppendRunIndex(store.RunIndexRecord{
				RunID: item.runID, PresetID: record.PresetID, TargetID: record.TargetID,
				Actor: record.Actor, Status: store.IndexCancelled, QueuedAt: record.QueuedAt,
			})
		}
		s.cancel()
		err = s.runner.Close(ctx)
		s.wg.Wait()
	})
	return err
}

func (s *Supervisor) specFor(req StartRequest, runID string, snapshot *store.Target) (kernel.Spec, error) {
	preset, ok := s.sidecar.Preset(req.PresetID)
	if !ok {
		return kernel.Spec{}, NewError("not_found", "preset not found")
	}
	var target store.Target
	if snapshot != nil {
		target = *snapshot
		if target.ID != req.TargetID {
			return kernel.Spec{}, NewError("conflict", "target snapshot does not match the request")
		}
	} else {
		var err error
		target, err = s.sidecar.GetTarget(req.TargetID)
		if err != nil {
			return kernel.Spec{}, NewError("not_found", "target not found")
		}
	}
	cfg := preset.FileConfig(target)
	cfg.Task = core.Task{ID: req.Task.ID, Objective: req.Task.Objective}
	spec, err := cfg.ToKernelSpec(s.starter, s.owner)
	if err != nil {
		return kernel.Spec{}, err
	}
	if verifier, ok := spec.Verifier.(verify.Command); ok {
		for i, key := range verifier.Env {
			key = strings.TrimSpace(key)
			if key == "" {
				return kernel.Spec{}, NewError("invalid_request", "verifier env name is empty")
			}
			value, found := "", false
			if s.secrets != nil {
				value, found = s.secrets.LookupEnv(key)
			}
			if !found {
				return kernel.Spec{}, NewError("invalid_request", "verifier secret "+key+" is unavailable")
			}
			verifier.Env[i] = key + "=" + value
			spec.KnownSecrets = append(spec.KnownSecrets, value)
		}
		spec.Verifier = verifier
	}
	spec.Policy = applyPolicyOverride(spec.Policy, req.Policy)
	if err := core.ValidateRunPolicy(spec.Policy); err != nil {
		return kernel.Spec{}, NewError("invalid_request", err.Error())
	}
	if err := spec.Validate(); err != nil {
		return kernel.Spec{}, NewError("invalid_request", err.Error())
	}
	return spec, nil
}

func (s *Supervisor) specForRequestJSON(raw json.RawMessage, runID string) (kernel.Spec, error) {
	var queued QueuedRequest
	if len(raw) == 0 || json.Unmarshal(raw, &queued) != nil {
		return kernel.Spec{}, errors.New("run index request is malformed")
	}
	return s.specFor(queued.Request, runID, queued.Target)
}

func applyPolicyOverride(policy core.RunPolicy, override *PolicyOverride) core.RunPolicy {
	policy = core.NormalizeRunPolicy(policy)
	if override == nil {
		return policy
	}
	if override.MaxTotalIntents != nil {
		policy.Exploration.MaxTotalIntents = *override.MaxTotalIntents
	}
	if override.MaxAttemptsPerIntent != nil {
		policy.Exploration.MaxAttemptsPerIntent = *override.MaxAttemptsPerIntent
	}
	if override.MaxConcurrentAttempts != nil {
		policy.Exploration.MaxConcurrentAttempts = *override.MaxConcurrentAttempts
	}
	if override.MaxWallTimePerAttempt != nil {
		policy.Exploration.MaxWallTimePerAttempt = time.Duration(*override.MaxWallTimePerAttempt)
	}
	if override.Budget != nil && override.Budget.WallTime != nil {
		policy.Budget.WallTime = time.Duration(*override.Budget.WallTime)
	} else if override.BudgetWallTime != nil {
		policy.Budget.WallTime = time.Duration(*override.BudgetWallTime)
	}
	return core.NormalizeRunPolicy(policy)
}

func (s *Supervisor) sortedIndex() []store.RunIndexRecord {
	out := s.sidecar.AllRunIndex()
	sort.Slice(out, func(i, j int) bool {
		if out[i].QueuedAt == out[j].QueuedAt {
			return out[i].RunID < out[j].RunID
		}
		return out[i].QueuedAt < out[j].QueuedAt
	})
	return out
}
