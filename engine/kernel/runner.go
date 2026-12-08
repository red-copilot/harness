package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// Runner owns v5 Run lifecycle and adapter composition.
type Runner struct {
	store         engine.V5Store
	clock         engine.Clock
	ids           engine.IDSource
	secrets       engine.SecretSource
	workspace     engine.Workspace
	workspaceRoot string
	maxSessions   int
	pollInterval  time.Duration
	closeTimeout  time.Duration
	finalizeWait  time.Duration
	slots         chan struct{}
	closed        chan struct{}
	closeOnce     sync.Once

	mu   sync.Mutex
	runs map[string]*Run
}

// New validates the composition and returns a Runner. It never inspects or
// mutates historical Runs: recovery is explicit and operator-driven.
func New(cfg Config) (*Runner, error) {
	if cfg.Store == nil {
		return nil, errors.New("runner store is required")
	}
	if cfg.Clock == nil {
		return nil, errors.New("runner clock is required")
	}
	if cfg.IDs == nil {
		return nil, errors.New("runner id source is required")
	}
	if cfg.Secrets == nil {
		return nil, errors.New("runner secret source is required")
	}
	if cfg.Workspace == nil {
		return nil, errors.New("runner workspace is required")
	}
	if cfg.MaxSessions < 0 || cfg.PollInterval < 0 || cfg.CloseTimeout < 0 || cfg.FinalizeTimeout < 0 {
		return nil, errors.New("runner durations and MaxSessions must not be negative")
	}
	if cfg.MaxSessions == 0 {
		cfg.MaxSessions = 4
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 500 * time.Millisecond
	}
	if cfg.CloseTimeout == 0 {
		cfg.CloseTimeout = 10 * time.Second
	}
	if cfg.FinalizeTimeout == 0 {
		cfg.FinalizeTimeout = 15 * time.Second
	}
	if cfg.WorkspaceRoot == "" {
		cfg.WorkspaceRoot = ".harness/workspaces"
	}
	return &Runner{
		store: cfg.Store, clock: cfg.Clock, ids: cfg.IDs, secrets: cfg.Secrets,
		workspace: cfg.Workspace, workspaceRoot: cfg.WorkspaceRoot,
		maxSessions: cfg.MaxSessions, pollInterval: cfg.PollInterval,
		closeTimeout: cfg.CloseTimeout, finalizeWait: cfg.FinalizeTimeout,
		slots: make(chan struct{}, cfg.MaxSessions), closed: make(chan struct{}),
		runs: map[string]*Run{},
	}, nil
}

// Start creates a Run and drives it asynchronously.
func (r *Runner) Start(ctx context.Context, spec Spec) (*Run, error) {
	runID, err := r.ids.NewRunID()
	if err != nil {
		return nil, err
	}
	return r.start(ctx, spec, runID)
}

// StartWithID creates a Run with a caller-selected identity. The control plane
// uses it so a queued request has a stable Run ID before a session slot is
// available; the ID still only enters the journal through this kernel boundary.
func (r *Runner) StartWithID(ctx context.Context, spec Spec, runID string) (*Run, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, errors.New("run id is required")
	}
	if runID != strings.TrimSpace(runID) || len(runID) > 128 {
		return nil, errors.New("run id must be trimmed and at most 128 characters")
	}
	if runID == "." || runID == ".." {
		return nil, errors.New("run id must be a single safe path segment")
	}
	for _, ch := range runID {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
			continue
		}
		return nil, errors.New("run id contains an unsupported character")
	}
	return r.start(ctx, spec, runID)
}

func (r *Runner) start(ctx context.Context, spec Spec, runID string) (*Run, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	spec.Policy = core.NormalizeRunPolicy(spec.Policy)
	sessions := RunSessionCount(spec.Policy)
	if sessions > r.maxSessions {
		return nil, fmt.Errorf("run requires %d sessions but runner allows %d", sessions, r.maxSessions)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	release, err := r.acquire(ctx, sessions)
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	now := r.clock.Now().UTC()
	// The authorization window is a creation-time check. Loading an expired Run
	// must still work, so the window is never re-checked on resume or replay.
	if err := spec.Scope.CheckWindow(now); err != nil {
		return nil, fmt.Errorf("scope window: %w", err)
	}
	redactor := r.redactorFor(spec)
	sealedManifest, err := redactor.SealManifest(spec.Manifest(runID, now))
	if err != nil {
		return nil, fmt.Errorf("seal manifest: %w", err)
	}
	manifest := sealedManifest.Manifest()
	digest, err := manifest.Digest()
	if err != nil {
		return nil, err
	}
	// Cite the sealed envelope, not the caller's copy: redaction may have
	// changed it, and the digest must identify what was actually persisted.
	scopeDigest, err := manifest.Scope.Digest()
	if err != nil {
		return nil, fmt.Errorf("scope digest: %w", err)
	}
	record, err := core.NewRecord(runID, 1, core.RecordRunCreated, now, core.RunCreatedRecord{
		TaskID: manifest.Task.ID, TargetID: manifest.Target.ID, ManifestDigest: digest,
		ScopeDigest: scopeDigest,
		ReasonerID:  manifest.Reasoner.ID, ExecutorID: manifest.Executor.ID,
	}, digest)
	if err != nil {
		return nil, err
	}
	first, err := redactor.SealBatch(core.Batch{
		RunID: runID, ExpectedHead: 0, State: &core.State{RunID: runID, Phase: core.PhaseQueued},
		BoardRevision: 0, Records: []core.Record{record},
	})
	if err != nil {
		return nil, err
	}
	state, err := r.store.Create(ctx, sealedManifest, first)
	if err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}
	runCtx, cancel := r.runContext(ctx, manifest.Policy.Budget.WallTime)
	active := r.newActiveRun(runCtx, cancel, spec, manifest, digest, scopeDigest, state, *core.NewBoard(runID), false)
	run := &Run{ID: runID, active: active}
	r.mu.Lock()
	r.runs[runID] = run
	r.mu.Unlock()
	started = true
	go func() {
		defer release()
		active.drive()
		r.mu.Lock()
		delete(r.runs, runID)
		r.mu.Unlock()
	}()
	return run, nil
}

// Run starts a Run and waits for its terminal result.
func (r *Runner) Run(ctx context.Context, spec Spec) (core.RunResult, error) {
	run, err := r.Start(ctx, spec)
	if err != nil {
		return core.RunResult{}, err
	}
	return run.Wait(ctx)
}

// Resume continues a non-terminal Run from its persisted manifest and journal.
// The caller supplies adapter bindings only; task, target, policy and agent
// identities come from the manifest and must match.
func (r *Runner) Resume(ctx context.Context, runID string, spec Spec) (*Run, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	live := r.runs[runID] != nil
	r.mu.Unlock()
	if live {
		return nil, fmt.Errorf("run %s is already active", runID)
	}
	restored, err := r.store.Replay(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("replay run %s: %w", runID, err)
	}
	if restored.State.Phase == core.PhaseTerminal {
		return nil, fmt.Errorf("run %s is already terminal", runID)
	}
	if err := r.bindingsMatch(restored.Manifest, spec); err != nil {
		return nil, err
	}
	sessions := RunSessionCount(restored.Manifest.Policy)
	if sessions > r.maxSessions {
		return nil, fmt.Errorf("run requires %d sessions but runner allows %d", sessions, r.maxSessions)
	}
	release, err := r.acquire(ctx, sessions)
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	manifest := restored.Manifest
	digest, err := manifest.Digest()
	if err != nil {
		return nil, err
	}
	scopeDigest, err := manifest.Scope.Digest()
	if err != nil {
		return nil, fmt.Errorf("scope digest: %w", err)
	}
	runCtx, cancel := r.runContext(ctx, manifest.Policy.Budget.WallTime)
	active := r.newActiveRun(runCtx, cancel, spec, manifest, digest, scopeDigest, restored.State, restored.Board, true)
	run := &Run{ID: runID, active: active}
	r.mu.Lock()
	if existing := r.runs[runID]; existing != nil {
		r.mu.Unlock()
		cancel()
		return nil, fmt.Errorf("run %s is already active", runID)
	}
	r.runs[runID] = run
	r.mu.Unlock()
	started = true
	go func() {
		defer release()
		active.drive()
		r.mu.Lock()
		delete(r.runs, runID)
		r.mu.Unlock()
	}()
	return run, nil
}

// Close cancels live Runs, waits for them to finalize, then closes the store.
func (r *Runner) Close(ctx context.Context) error {
	r.closeOnce.Do(func() { close(r.closed) })
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	runs := make([]*Run, 0, len(r.runs))
	for _, run := range r.runs {
		runs = append(runs, run)
	}
	r.mu.Unlock()
	for _, run := range runs {
		_ = run.Cancel(ctx)
	}
	waitCtx := ctx
	if r.closeTimeout > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, r.closeTimeout)
		defer cancel()
	}
	for _, run := range runs {
		select {
		case <-run.Done():
		case <-waitCtx.Done():
			return fmt.Errorf("close runner: run %s did not finish: %w", run.ID, waitCtx.Err())
		}
	}
	return r.store.Close()
}

func (r *Runner) runContext(ctx context.Context, wall time.Duration) (context.Context, context.CancelFunc) {
	if wall > 0 {
		base, timeoutCancel := context.WithTimeout(ctx, wall)
		child, cancel := context.WithCancel(base)
		return child, func() { cancel(); timeoutCancel() }
	}
	return context.WithCancel(ctx)
}

func (r *Runner) redactorFor(spec Spec) *core.Redactor {
	values := append([]string(nil), spec.KnownSecrets...)
	lookup := func(string) (string, bool) { return "", false }
	if r.secrets != nil {
		lookup = r.secrets.LookupEnv
	}
	agents := []engine.AgentSpec{spec.Reasoner, spec.Executor}
	for _, key := range spec.SecretEnv {
		if value, ok := lookup(key); ok {
			values = append(values, value)
		}
		for _, agent := range agents {
			if value, ok := agent.Env[key]; ok {
				values = append(values, value)
			}
		}
	}
	// EnvFrom values are injected into the agent environment just like
	// SecretEnv values, so they must be registered for redaction too.
	for _, agent := range agents {
		for _, key := range agent.EnvFrom {
			if value, ok := lookup(key); ok {
				values = append(values, value)
			}
		}
	}
	return core.NewRedactor(values...)
}

func (r *Runner) newActiveRun(ctx context.Context, cancel context.CancelFunc, spec Spec, manifest core.Manifest, digest, scopeDigest string, state core.State, board core.Board, resumed bool) *activeRun {
	root := spec.WorkspaceRoot
	if root == "" {
		root = r.workspaceRoot
	}
	events := make(chan core.Record, 256)
	active := &activeRun{
		runner: r, id: manifest.RunID, spec: spec, manifest: manifest, digest: digest,
		scopeDigest: scopeDigest,
		ctx:         ctx, cancel: cancel, events: events, done: make(chan struct{}),
		root: root, resumed: resumed, sessions: map[string]engine.AgentSession{},
		active:   make(map[string]*activeSlot),
		resultCh: make(chan attemptResult, RunSessionCount(manifest.Policy)+2), reasonCh: make(chan reasonResult, 1),
	}
	active.writer = newWriter(r.store, r.redactorFor(spec), r.clock, manifest, digest, state, board, func(record core.Record) {
		select {
		case events <- record:
		default:
		}
	})
	if source, ok := r.ids.(entityIDSource); ok {
		active.writer.newEntity = source.NewEntityID
	}
	return active
}

type entityIDSource interface {
	NewEntityID(runID, kind string) (string, error)
}

// RunSessionCount is the number of agent sessions one Run needs: one planner
// plus one per Executor slot.
func RunSessionCount(policy core.RunPolicy) int {
	slots := core.NormalizeRunPolicy(policy).Exploration.MaxConcurrentAttempts
	if slots < 1 {
		slots = 1
	}
	return 1 + slots
}

// bindingsMatch requires the caller's adapters to match the persisted, already
// redacted manifest. Comparing only IDs let an operator keep an ID while
// changing the image, command, mounts, capabilities, environment, runtime
// config or verifier command.
func (r *Runner) bindingsMatch(manifest core.Manifest, spec Spec) error {
	redactor := r.redactorFor(spec)
	for _, binding := range []struct {
		role      string
		persisted core.AgentDescriptor
		current   core.AgentDescriptor
	}{
		{role: "reasoner", persisted: manifest.Reasoner, current: spec.Reasoner.Descriptor()},
		{role: "executor", persisted: manifest.Executor, current: spec.Executor.Descriptor()},
	} {
		current, err := redactDescriptor(redactor, binding.current)
		if err != nil {
			return fmt.Errorf("%s binding: %w", binding.role, err)
		}
		want, err := core.CanonicalJSON(binding.persisted)
		if err != nil {
			return fmt.Errorf("%s binding: %w", binding.role, err)
		}
		got, err := core.CanonicalJSON(current)
		if err != nil {
			return fmt.Errorf("%s binding: %w", binding.role, err)
		}
		if string(got) != string(want) {
			return fmt.Errorf("%s binding changed since the Run started; resume requires an identical descriptor (image, command, mounts, network, capabilities, environment and runtime config)", binding.role)
		}
	}
	verifierID := strings.TrimSpace(spec.VerifierID)
	if verifierID == "" {
		verifierID = "verifier"
	}
	if manifest.Verifier.ID != verifierID {
		return fmt.Errorf("verifier %q does not match manifest %q", verifierID, manifest.Verifier.ID)
	}
	switch {
	case manifest.Verifier.ConfigDigest == "":
		if spec.Verifier != nil {
			return errors.New("manifest has no verifier binding; a verifier cannot be added on resume")
		}
	case spec.Verifier == nil:
		return errors.New("manifest binds a verifier; resume requires the same verifier")
	case strings.TrimSpace(spec.VerifierDigest) == "":
		return errors.New("resume requires the verifier config digest")
	case spec.VerifierDigest != manifest.Verifier.ConfigDigest:
		return fmt.Errorf("verifier config digest %q does not match manifest %q", spec.VerifierDigest, manifest.Verifier.ConfigDigest)
	}
	return nil
}

func redactDescriptor(redactor *core.Redactor, descriptor core.AgentDescriptor) (core.AgentDescriptor, error) {
	data, err := core.CanonicalJSON(descriptor)
	if err != nil {
		return core.AgentDescriptor{}, err
	}
	redacted := redactor.RedactJSON(data)
	if !json.Valid(redacted) {
		return core.AgentDescriptor{}, errors.New("descriptor became invalid after redaction")
	}
	var out core.AgentDescriptor
	if err := json.Unmarshal(redacted, &out); err != nil {
		return core.AgentDescriptor{}, fmt.Errorf("decode redacted descriptor: %w", err)
	}
	return out, nil
}

func (r *Runner) acquire(ctx context.Context, count int) (func(), error) {
	select {
	case <-r.closed:
		return nil, errors.New("runner is closed")
	default:
	}
	release := func(acquired int) func() {
		return func() {
			for i := 0; i < acquired; i++ {
				<-r.slots
			}
		}
	}
	acquired := 0
	for acquired < count {
		select {
		case r.slots <- struct{}{}:
			acquired++
		case <-ctx.Done():
			release(acquired)()
			return nil, ctx.Err()
		case <-r.closed:
			release(acquired)()
			return nil, errors.New("runner is closed")
		}
	}
	return release(acquired), nil
}
