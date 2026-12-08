package kernel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

// activeRun is the single controller for one Run. Only this goroutine advances
// the lifecycle; turn goroutines deliver results and persist agent events
// through the serialized writer.
type activeRun struct {
	runner   *Runner
	id       string
	spec     Spec
	manifest core.Manifest
	digest   string
	// scopeDigest identifies the authorization envelope this Run was created
	// under. Empty when the Run declared no scope; every denial cites it.
	scopeDigest string
	ctx         context.Context
	cancel      context.CancelFunc
	writer      *writer
	events      chan core.Record
	done        chan struct{}

	root        string
	dirs        engine.RunDirs
	target      core.TargetBinding
	targetOwned bool

	sessions   map[string]engine.AgentSession
	sessionIDs []string
	planner    engine.AgentSession
	// executors holds one session per Executor slot, keyed by session ID
	// ("executor-1".."executor-N"). A slot runs at most one attempt at a time.
	executors map[string]engine.AgentSession

	resultCh chan attemptResult
	reasonCh chan reasonResult

	// active holds every in-flight attempt keyed by attempt ID. len(active) is
	// the number of occupied Executor slots.
	active         map[string]*activeSlot
	reasonInFlight bool
	stopped        bool
	goalCandidate  bool
	stagnated      bool
	nonGrowth      int
	reasonFailures int
	resumed        bool
	// hintSeen is the last hint content already recorded as a graph node. The
	// operator rewrites the hint file; each distinct content becomes one hint
	// node so a repeated read never duplicates it.
	hintSeen string
	// plannedSituation is the situationSignature captured at the last planning
	// round. The planner is woken only when this changes.
	plannedSituation string
	// lastPlannedAt bounds how long a frozen situation can go unplanned.
	lastPlannedAt time.Time
	// settlingSince is when the Run entered its settle grace period after a
	// proven goal. Zero means the grace period has not started.
	settlingSince time.Time
	// objective is the verified completion state. A proven goal is a candidate,
	// not the end: an arena with several flags keeps going until the verifier
	// says the objective is complete.
	objective objectiveState
	// cachedVerdict is the verdict the objective check already obtained. The
	// finish path must reuse it instead of asking the arena twice.
	cachedVerdict *core.Verdict
	// recentFailures is the tail of attempt errors, newest last. The planner
	// reads them: an unattributed failure is retried identically, which is how
	// a Run burns its budget on the same wall twice.
	recentFailures []string

	errMu      sync.Mutex
	controlErr error
	// cleanupErr is shutdown noise: a session that refused to abort, a target
	// that would not stop. It is recorded, never used to explain the outcome:
	// a real failure must not be overwritten by the teardown that follows it.
	cleanupErr error
	budgetErr  error
	// usageMu serializes the usage read-modify-write across concurrent turns.
	usageMu sync.Mutex

	resultMu  sync.RWMutex
	result    core.RunResult
	resultErr error
}

func (r *activeRun) policy() core.RunPolicy { return r.manifest.Policy }

// admitIntent is the dispatch gate. It runs before an Intent is claimed, so an
// out-of-scope direction never consumes an Executor slot, never starts a
// session and never produces evidence that would have to be thrown away.
func (r *activeRun) admitIntent(intent core.Intent) (string, bool) {
	decision := r.scopeDecision(intent)
	if decision.Allow {
		return "", true
	}
	return decision.Reason, false
}

// scopeDecision resolves the Intent's destination and asks the envelope. An
// Intent that names no destination acts on the Run's own bound target, and every
// bound address must then be inside the envelope.
func (r *activeRun) scopeDecision(intent core.Intent) core.ScopeDecision {
	scope := r.manifest.Scope
	if scope == nil {
		return core.ScopeAllow
	}
	now := r.now()
	if target := strings.TrimSpace(intent.Target); target != "" {
		return scope.Check(target, intent.Class, now)
	}
	addresses := r.target.Addresses
	if len(addresses) == 0 {
		return core.ScopeDecision{Reason: core.ScopeReasonOutOfScope}
	}
	for _, address := range addresses {
		if decision := scope.Check(address, intent.Class, now); !decision.Allow {
			return decision
		}
	}
	return core.ScopeAllow
}

// recordDenial writes the audit record for a refused proposal. It carries the
// scope digest so a denial can be replayed against the exact envelope.
func (r *activeRun) recordDenial(intent core.Intent, reason string, at time.Time) entry {
	return entry{core.RecordIntentDenied, core.IntentDeniedRecord{
		IntentID: intent.ID, Description: intent.Description, Class: intent.Class,
		Target: intent.Target, Reason: reason, ScopeDigest: r.scopeDigest, At: at,
	}}
}

func (r *activeRun) now() time.Time {
	if r.runner.clock == nil {
		return time.Time{}
	}
	return r.runner.clock.Now().UTC()
}

func (r *activeRun) drive() {
	defer close(r.done)
	if err := runSafely(r.lifecycle); err != nil {
		r.setControlError(err)
	}
	if err := runSafely(r.finish); err != nil {
		result := core.RunResult{RunID: r.id, Phase: r.writer.stateSnapshot().Phase, Error: r.writer.redactor.Redact(err.Error())}
		r.setResult(result, r.redactError(err))
	}
}

func (r *activeRun) lifecycle() error {
	if err := r.prepareInitial(); err != nil {
		return err
	}
	if r.writer.stateSnapshot().Phase == core.PhaseVerifying {
		return nil
	}
	// A Run persisted as stagnated must finalize without dispatching more work.
	if r.stopped {
		return nil
	}
	if err := r.startSessions(); err != nil {
		return err
	}
	return r.loop()
}

func (r *activeRun) prepareInitial() error {
	if err := r.prepareWorkspace(); err != nil {
		return err
	}
	state := r.writer.stateSnapshot()
	if r.resumed {
		if _, err := r.writer.resume(r.ctx, r.now()); err != nil {
			return err
		}
		state = r.writer.stateSnapshot()
		r.adoptPersistedState(state)
	}
	switch state.Phase {
	case core.PhaseQueued:
		return r.startFresh()
	case core.PhaseProvisioning:
		if err := r.attachTarget(r.ctx); err != nil {
			return err
		}
		entries := []entry{{core.RecordTargetProvisioned, core.TargetProvisionedRecord{Binding: r.target}}}
		if !hasClaim(r.writer.boardSnapshot(), "goal") {
			entries = append(entries, r.goalClaim(r.now())...)
		}
		_, err := r.writer.advance(r.ctx, core.Transition{Kind: core.TransitionProvisioned, At: r.now()}, entries...)
		return err
	case core.PhaseRunning:
		if err := r.attachTarget(r.ctx); err != nil {
			return err
		}
		_, err := r.writer.append(r.ctx, r.now(), entry{core.RecordTargetProvisioned, core.TargetProvisionedRecord{Binding: r.target}})
		return err
	case core.PhaseVerifying:
		if err := r.attachTarget(r.ctx); err != nil {
			return err
		}
		_, err := r.writer.append(r.ctx, r.now(), entry{core.RecordTargetProvisioned, core.TargetProvisionedRecord{Binding: r.target}})
		return err
	default:
		return fmt.Errorf("cannot resume from phase %q", state.Phase)
	}
}

// adoptPersistedState copies the persisted exploration budgets into the live
// controller. Resuming a crashed Run must not refill stagnation rounds or the
// reasoner-failure allowance, and a Run persisted as stagnated must not resume
// exploration.
func (r *activeRun) adoptPersistedState(state core.State) {
	r.goalCandidate = state.GoalCandidate
	r.nonGrowth = state.NonGrowthRounds
	r.reasonFailures = state.ReasonFailures
	r.stagnated = state.Stagnated
	r.stopped = state.Stagnated
}

func (r *activeRun) startFresh() error {
	at := r.now()
	if _, err := r.writer.advance(r.ctx, core.Transition{Kind: core.TransitionStart, At: at}, r.originClaim(at)...); err != nil {
		return err
	}
	if err := r.attachTarget(r.ctx); err != nil {
		return err
	}
	at = r.now()
	entries := []entry{
		{core.RecordTargetProvisioned, core.TargetProvisionedRecord{Binding: r.target}},
	}
	entries = append(entries, r.goalClaim(at)...)
	_, err := r.writer.advance(r.ctx, core.Transition{Kind: core.TransitionProvisioned, At: at}, entries...)
	return err
}

func (r *activeRun) prepareWorkspace() error {
	dirs, err := r.runner.workspace.PrepareRun(r.ctx, r.root, r.id, r.spec.MaterializeSkills)
	if err != nil {
		return fmt.Errorf("prepare workspace: %w", err)
	}
	r.dirs = dirs
	return nil
}

// originClaim records the task description as both a Claim and the graph's
// origin fact, so every intent can trace a derived_from edge back to it.
func (r *activeRun) originClaim(at time.Time) []entry {
	claim := core.Claim{
		ID: "origin", RunID: r.id, TaskID: r.manifest.Task.ID, Kind: core.ClaimOrigin,
		Description: r.manifest.Task.Objective, CreatedAt: at,
	}
	return append([]entry{{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: claim}}},
		r.graphOriginNodes(claim, core.NodeFact, at)...)
}

// goalClaim records the run objective as both a Claim and the graph's goal
// node. The goal node is what a prove_goal transition later marks met.
func (r *activeRun) goalClaim(at time.Time) []entry {
	claim := core.Claim{
		ID: "goal", RunID: r.id, TaskID: r.manifest.Task.ID, Kind: core.ClaimGoal,
		Description: r.manifest.Task.Objective, CreatedAt: at,
	}
	return append([]entry{{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: claim}}},
		r.graphOriginNodes(claim, core.NodeGoal, at)...)
}

// graphOriginNodes mirrors an origin or goal Claim as a graph node, plus the
// goal node's spawns relation to the origin fact when both exist.
func (r *activeRun) graphOriginNodes(claim core.Claim, kind core.NodeKind, at time.Time) []entry {
	state := core.NodeConfirmed
	if kind == core.NodeGoal {
		state = core.NodeOpen
	}
	payload, err := core.CanonicalJSON(map[string]any{"claim_id": claim.ID, "description": claim.Description})
	if err != nil {
		return nil
	}
	entries := []entry{{core.RecordNodeCreated, core.NodeCreatedRecord{Node: core.Node{
		ID: claim.ID, RunID: r.id, Kind: kind, State: state,
		Payload: payload, CreatedAt: at, UpdatedAt: at,
	}}}}
	if kind == core.NodeGoal && hasNode(r.writer.boardSnapshot(), "origin") {
		entries = append(entries, entry{core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{
			RunID: r.id, From: "origin", Rel: core.EdgeSpawns, To: claim.ID, CreatedAt: at,
		}}})
	}
	return entries
}

func hasClaim(board core.Board, id string) bool {
	for _, claim := range board.Claims {
		if claim.ID == id {
			return true
		}
	}
	return false
}

func (r *activeRun) attachTarget(ctx context.Context) error {
	binding, err := r.provision(ctx)
	if err != nil {
		return err
	}
	r.target = binding
	r.targetOwned = r.spec.Provisioner != nil
	return nil
}

func (r *activeRun) provision(ctx context.Context) (core.TargetBinding, error) {
	spec := r.manifest.Target
	if r.spec.Provisioner == nil {
		return core.TargetBinding{
			TargetID: core.TargetFingerprint(spec), Addresses: append([]string(nil), spec.Addresses...),
			Isolation: spec.Isolation,
		}, nil
	}
	binding, err := r.spec.Provisioner.Provision(ctx, core.ProvisionRequest{RunID: r.id, Task: r.manifest.Task, Target: spec})
	if err != nil {
		return core.TargetBinding{}, fmt.Errorf("provision target: %w", err)
	}
	if binding.TargetID == "" {
		binding.TargetID = core.TargetFingerprint(spec)
	}
	if len(binding.Addresses) == 0 {
		binding.Addresses = append([]string(nil), spec.Addresses...)
	}
	if binding.Isolation == "" {
		binding.Isolation = spec.Isolation
	}
	if err := core.ValidateTargetBinding(spec, binding); err != nil {
		return core.TargetBinding{}, err
	}
	return binding, nil
}

func (r *activeRun) startSessions() error {
	planner, err := r.startSession("planner", core.AgentRoleReasoner, r.spec.Reasoner)
	if err != nil {
		return err
	}
	r.planner = planner
	r.executors = make(map[string]engine.AgentSession, r.slotCount())
	for i := 1; i <= r.slotCount(); i++ {
		sessionID := executorSessionID(i)
		session, err := r.startSession(sessionID, core.AgentRoleExecutor, r.spec.Executor)
		if err != nil {
			return err
		}
		r.executors[sessionID] = session
	}
	return nil
}

// defaultMaxPartialRounds bounds how many times a partial verdict may send the
// Run back to work. Without it a verifier that never reports completion turns
// the loop into an expensive treadmill.
const defaultMaxPartialRounds = 2

type objectiveState struct {
	checked  bool
	complete bool
	accepted int
	total    int
	rounds   int
	sinceRev uint64
}

// slotCount is the configured number of Executor slots for this Run.
func (r *activeRun) slotCount() int {
	count := r.policy().Exploration.MaxConcurrentAttempts
	if count <= 0 {
		return 1
	}
	return count
}

// executorSessionID names the Nth Executor slot.
func executorSessionID(index int) string { return fmt.Sprintf("executor-%d", index) }

// idleExecutor returns the first Executor slot that has no in-flight attempt.
func (r *activeRun) idleExecutor() (string, engine.AgentSession, bool) {
	busy := make(map[string]bool, len(r.active))
	for _, slot := range r.active {
		busy[slot.attempt.SessionID] = true
	}
	for i := 1; i <= r.slotCount(); i++ {
		sessionID := executorSessionID(i)
		if busy[sessionID] {
			continue
		}
		session, ok := r.executors[sessionID]
		if !ok {
			continue
		}
		return sessionID, session, true
	}
	return "", nil, false
}

func (r *activeRun) startSession(sessionID string, role core.AgentRole, agent engine.AgentSpec) (engine.AgentSession, error) {
	if agent.Runtime == nil {
		return nil, fmt.Errorf("%s runtime is required", role)
	}
	if r.dirs == nil {
		return nil, errors.New("run workspace is not prepared")
	}
	workspaceDir, err := r.dirs.PrepareSession(r.ctx, sessionID)
	if err != nil {
		return nil, err
	}
	env := buildEnvironment(r.id, sessionID, r.spec, agent, r.target, workspaceDir, r.dirs.TaskDir(), r.dirs.SkillsDir(), r.runner.secrets)
	session, err := agent.Runtime.NewSession(r.ctx, engine.RuntimeRequest{
		RunID: r.id, SessionID: sessionID, Role: role, Agent: agent, Task: r.manifest.Task,
		Target: r.target, WorkspaceDir: workspaceDir, TaskDir: r.dirs.TaskDir(), SkillsDir: r.dirs.SkillsDir(),
		Env: env, Redactor: r.writer.redactor,
	})
	if err != nil {
		return nil, fmt.Errorf("start %s session: %w", role, err)
	}
	r.sessions[sessionID] = session
	r.sessionIDs = append(r.sessionIDs, sessionID)
	if logs := session.Logs(); logs != nil {
		go r.pumpLogs(sessionID, logs)
	}
	return session, nil
}

func (r *activeRun) pumpLogs(sessionID string, logs <-chan core.LogEvent) {
	_ = runSafely(func() error {
		for log := range logs {
			if r.ctx.Err() != nil {
				return nil
			}
			if err := r.writer.appendLog(r.ctx, core.LogRecord{
				RunID: r.id, SessionID: sessionID, Stream: log.Stream, Time: r.now(), Text: log.Text,
			}); err != nil {
				if r.ctx.Err() == nil && !errors.Is(err, core.ErrTerminal) && !errors.Is(err, ErrRunClosed) {
					r.setControlError(err)
				}
				return nil
			}
		}
		return nil
	})
}

func (r *activeRun) loop() error {
	interval := r.policy().Exploration.EnginePollInterval
	if interval <= 0 {
		interval = core.DefaultRunPolicy().Exploration.EnginePollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if r.ctx.Err() != nil {
			return nil
		}
		if len(r.active) == 0 && !r.reasonInFlight && r.goalCandidate {
			done, err := r.checkObjective()
			if err != nil {
				return err
			}
			if done {
				return nil
			}
			// Partial: goalCandidate is cleared inside the check, so the loop
			// continues and the planner is asked for the rest.
		}
		if len(r.active) == 0 && !r.reasonInFlight && (r.stopped || (r.objective.checked && r.objective.complete)) {
			return nil
		}
		// A proven goal closes the Run. Stop dispatching immediately, but let an
		// in-flight attempt settle for a short grace period: it may already hold
		// evidence worth archiving. Past the grace period it is cancelled, which
		// bounds the verdict against a turn that never settles. Without the
		// bound a single stalled attempt held the verdict open until the wall
		// clock, which is exactly what happened on the bench.
		if r.goalCandidate || r.stopped {
			if len(r.active) > 0 && r.reachedSettleGrace() {
				r.cancelActive("run reached its goal")
			}
			select {
			case <-r.ctx.Done():
				return nil
			case result := <-r.resultCh:
				if err := r.handleAttempt(result); err != nil {
					return err
				}
			case result := <-r.reasonCh:
				if err := r.handleReason(result); err != nil {
					return err
				}
			case <-ticker.C:
			}
			continue
		}
		if !r.stopped && !r.goalCandidate {
			// Operator guidance is ingested before dispatch so the round that
			// starts because of it already sees the hint in its graph.
			if err := r.ingestHint(); err != nil {
				return err
			}
			// Fill every idle Executor slot from the open-intent frontier. Stop when
			// the slot is full: an open Intent that cannot be claimed must not
			// be retried in this same turn, or the loop never reaches select.
			for r.freeSlots() > 0 {
				intent, ok := r.openIntent()
				if !ok {
					break
				}
				activeBefore := len(r.active)
				if err := r.startAttempt(intent); err != nil {
					return err
				}
				if len(r.active) == activeBefore {
					if next, still := r.openIntent(); still && next.ID == intent.ID {
						break
					}
				}
			}
			// Planning only runs when the situation changed or the heartbeat fired.
			// Frontier mode adds one more gate: an open Intent is already the
			// next unit of work, so Reason waits until that frontier drains.
			// The gate is off unless max_proposals is set.
			if !r.reasonInFlight && r.plannerHasNewInput() && !r.frontierOpen() {
				if err := r.startReason(); err != nil {
					return err
				}
			}
		}
		select {
		case <-r.ctx.Done():
			return nil
		case result := <-r.resultCh:
			if err := r.handleAttempt(result); err != nil {
				return err
			}
		case result := <-r.reasonCh:
			if err := r.handleReason(result); err != nil {
				return err
			}
		case <-ticker.C:
		}
	}
}

func (r *activeRun) openIntent() (core.Intent, bool) {
	for _, intent := range r.writer.boardSnapshot().Intents {
		if intent.State == core.IntentOpen {
			return intent, true
		}
	}
	return core.Intent{}, false
}

func (r *activeRun) startAttempt(intent core.Intent) error {
	// Defence in depth: the proposal gate already refused what the scope does
	// not allow, but a resumed journal can carry open Intents created before
	// the envelope existed, and a window can close mid-Run. Either way the
	// Intent must leave the frontier without starting a session.
	if reason, ok := r.admitIntent(intent); !ok {
		now := r.now()
		entries := []entry{
			r.recordDenial(intent, reason, now),
			{core.RecordIntentAbandoned, core.IntentAbandonedRecord{IntentID: intent.ID, Reason: reason, At: now}},
		}
		// The Intent was mirrored as a graph node when it was proposed. Abandon
		// both or the planner keeps seeing an open node for work that can never
		// run.
		if e, ok := intentNodeTransitionEntry(r.writer.boardSnapshot(), intent.ID, core.NodeAbandoned, reason, now); ok {
			entries = append(entries, e)
		}
		_, err := r.writer.append(r.ctx, now, entries...)
		return err
	}
	sessionID, session, ok := r.idleExecutor()
	if !ok {
		return nil
	}
	now := r.now()
	claimed := intent
	claimed.State = core.IntentClaimed
	claimed.ExecutorID = sessionID
	claimed.ClaimedAt = &now
	attemptID, err := r.writer.entity("attempt")
	if err != nil {
		return err
	}
	attempt := core.IntentAttempt{
		ID: attemptID, RunID: r.id, IntentID: intent.ID, SessionID: sessionID,
		Phase: core.IntentAttemptRunning, StartedAt: now,
	}
	board := r.writer.boardSnapshot()
	entries := []entry{
		{core.RecordIntentClaimed, core.IntentClaimedRecord{IntentID: intent.ID, ExecutorID: sessionID, At: now}},
		{core.RecordAttemptStarted, core.AttemptStartedRecord{Attempt: attempt}},
	}
	if e, ok := intentNodeTransitionEntry(board, intent.ID, core.NodeRunning, "", now); ok {
		entries = append(entries, e)
	}
	if _, err := r.writer.append(r.ctx, now, entries...); err != nil {
		return err
	}
	attemptCtx, cancel := childContext(r.ctx, r.policy().Exploration.MaxWallTimePerAttempt)
	slot := &activeSlot{cancel: cancel, intent: claimed, attempt: attempt}
	r.active[attemptID] = slot
	go func() {
		usageBefore := session.Usage()
		var report core.AttemptReport
		var conclusion string
		var runErr error
		func() {
			defer capturePanic(&runErr)
			if err := session.Reset(attemptCtx); err != nil {
				runErr = err
				return
			}
			report, conclusion, runErr = engine.RunExploreAttempt(
				attemptCtx, session, r.exploreRequest(claimed, sessionID),
				core.TurnLimits{
					MaxToolCalls:      r.policy().Exploration.MaxToolCallsPerAttempt,
					MaxAssistantBytes: r.policy().Context.MaxAssistantBytes,
					StopWhen:          r.stopProbe(sessionID),
				},
				r.policy().Exploration.ConcludeTimeout, r.eventSink(attemptCtx),
				r.exploreStrategy(), r.runner.clock, r.runner.workspace,
			)
		}()
		usage := usageDelta(usageBefore, session.Usage())
		r.deliverAttempt(attemptCtx, attemptResult{
			intent: claimed, attempt: attempt, report: report,
			conclusion: conclusion, usage: usage, err: runErr,
		})
	}()
	return nil
}

// deliverAttempt hands an attempt result to the loop. It must not drop the
// result: the loop removes the slot from r.active only when it consumes the
// result, so a dropped delivery leaves a permanent entry and the loop never
// satisfies its `len(active)==0` exit condition. resultCh is buffered for
// N+2, which covers every live attempt plus a finalization race, so a blocking
// send terminates promptly; the ctx branch is a last resort that still retries
// once more rather than discarding.
func (r *activeRun) deliverAttempt(ctx context.Context, result attemptResult) {
	select {
	case r.resultCh <- result:
	case <-ctx.Done():
		// The loop is still draining during shutdown; give it a bounded chance
		// to take the result so accounting lands, then accept a lost delivery
		// only after the Run is already being torn down.
		select {
		case r.resultCh <- result:
		case <-time.After(2 * time.Second):
		}
	}
}

func (r *activeRun) startReason() error {
	if r.reasonInFlight {
		return nil
	}
	board := r.writer.boardSnapshot()
	freeSlots := r.freeSlots()
	r.reasonInFlight = true
	// Mark this situation as planned so the loop does not immediately re-plan
	// the same board while this turn is in flight.
	r.plannedSituation = situationSignature(board)
	r.lastPlannedAt = r.now()
	revision := board.Revision
	request := r.reasonRequest(board, freeSlots)
	if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonStarted, core.ReasonStartedRecord{
		BoardRevision: revision, CanCreateIntent: request.CanCreateIntent,
	}}); err != nil {
		r.reasonInFlight = false
		return err
	}
	go func() {
		reasonCtx, cancel := childContext(r.ctx, r.policy().Exploration.MaxReasonerWallTime)
		defer cancel()
		usageBefore := r.planner.Usage()
		var report core.ReasonReport
		var runErr error
		func() {
			defer capturePanic(&runErr)
			if err := r.planner.Reset(reasonCtx); err != nil {
				runErr = err
				return
			}
			prompt, err := r.reasonStrategy().Prompt(request)
			if err != nil {
				runErr = err
				return
			}
			if err := r.runner.workspace.ClearReport(reasonCtx, r.dirs.SessionDir("planner")); err != nil {
				runErr = err
				return
			}
			turn, err := engine.RunAgentTurn(reasonCtx, r.planner, prompt, core.TurnLimits{
				MaxToolCalls:      r.policy().Exploration.MaxReasonerToolCalls,
				MaxAssistantBytes: r.policy().Context.MaxAssistantBytes,
			}, r.eventSink(reasonCtx), r.runner.clock)
			if err != nil {
				runErr = err
				return
			}
			turn.Report, runErr = r.runner.workspace.ReadReport(reasonCtx, r.dirs.SessionDir("planner"), r.policy().Evidence.MaxReportBytes)
			if runErr != nil {
				// The planner may answer inline instead of writing report.json.
				// Its strategy still validates the payload strictly, so fall back
				// to the assistant text rather than burning a reasoner failure.
				if errors.Is(runErr, fs.ErrNotExist) {
					runErr = nil
					turn.Report = []byte(strings.TrimSpace(turn.AssistantText))
				}
				if runErr != nil {
					return
				}
			}
			report, runErr = r.reasonStrategy().Parse(request, turn)
		}()
		usage := usageDelta(usageBefore, r.planner.Usage())
		result := reasonResult{report: report, boardRevision: revision, freeSlots: freeSlots, usage: usage, err: runErr}
		// Same rule as deliverAttempt: a dropped reason result leaves
		// r.reasonInFlight set forever, and the loop's exit condition requires it
		// to be clear.
		select {
		case r.reasonCh <- result:
		case <-reasonCtx.Done():
			select {
			case r.reasonCh <- result:
			case <-time.After(2 * time.Second):
			}
		}
	}()
	return nil
}

func (r *activeRun) handleReason(result reasonResult) error {
	r.reasonInFlight = false
	if err := r.addUsage(r.ctx, result.usage); err != nil {
		return err
	}
	if result.err != nil {
		if isPanic(result.err) {
			r.setControlError(result.err)
			return result.err
		}
		return r.rejectReason(result, result.err)
	}
	board := r.writer.boardSnapshot()
	// Concurrent attempts advance the board while the planner thinks, so the
	// report stays valid as long as it read a revision at or after the one
	// captured at turn start.
	if result.report.BoardRevision != 0 && result.report.BoardRevision < result.boardRevision {
		return r.rejectReason(result, fmt.Errorf("stale reason board revision %d, want at least %d", result.report.BoardRevision, result.boardRevision))
	}
	if result.report.GoalCandidate != nil {
		// A goal candidate means "the evidence would satisfy the objective".
		// What it cannot mean is "verify a Run that has recorded nothing":
		// origin and goal claims restate the objective and carry no provenance,
		// so a candidate built only from them asserts evidence that does not
		// exist. On the bench that closed a challenge whose three attempts were
		// still running, one second after claiming them, with the verdict "no
		// flag in evidence".
		//
		// This is an early judgement, not a protocol violation, so it is not a
		// reasoner failure: a planner that says "I believe this is done" while
		// the evidence is still landing is entitled to be told "not yet"
		// without burning its failure budget. A busy board is neither progress
		// nor a stall -- the attempts are working -- so only a candidate
		// repeated while a slot is free counts against stagnation_rounds.
		if err := r.validateGoalCandidate(board, result.report.GoalCandidate); err != nil {
			r.plannedSituation = ""
			if _, appendErr := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{}}); appendErr != nil {
				return appendErr
			}
			if result.freeSlots <= 0 {
				return nil
			}
			return r.noProgress(err.Error())
		}
		r.reasonFailures = 0
		r.goalCandidate = true
		_, err := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{GoalCandidate: true}})
		return err
	}
	// prove_goal is the in-graph success authority: mark goals met, then let the
	// normal goal-candidate transition carry the Run into verification.
	if len(result.report.Proofs) > 0 {
		if err := r.applyProofs(result.report.Proofs); err != nil {
			// A proof that cites nothing observed is an early judgement for the
			// same reason: wait for evidence, do not charge a failure.
			r.plannedSituation = ""
			if _, appendErr := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{}}); appendErr != nil {
				return appendErr
			}
			return r.noProgress(err.Error())
		}
		r.reasonFailures = 0
		board := r.writer.boardSnapshot()
		if board.GoalsMet() {
			r.goalCandidate = true
		}
		_, err := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{GoalCandidate: r.goalCandidate}})
		return err
	}
	// The planner may now be woken while every slot is busy, because proving a
	// goal is its authority and new evidence must not wait for the board to
	// drain. Judge its proposals against the ceiling it was shown. That ceiling
	// is the free-slot count, unless frontier mode (max_proposals) raised it:
	// surplus Intents then stay open until a slot frees. Dropping a plan
	// because a slot filled up mid-turn discarded work the planner could not
	// know was late.
	shownSlots := result.freeSlots
	if shownSlots < 0 {
		shownSlots = 0
	}
	ceiling := shownSlots
	if limit := r.policy().Exploration.MaxProposals; limit > 0 {
		ceiling = limit
	}
	if ceiling <= 0 && len(result.report.Intents) > 0 {
		r.recordTruncation("reason:intents-full", len(result.report.Intents), 0, len(result.report.Intents))
		result.report.Intents = nil
	}
	if len(result.report.Intents) == 0 {
		if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{}}); err != nil {
			return err
		}
		// Judge stagnation against the slot count the planner was *shown*, not
		// the current one. Attempts can finish while the planner is thinking, so
		// a round that was told "no slot is free, do not propose an Intent" and
		// correctly complied must not be called stagnant just because a slot
		// freed up in the meantime.
		if result.freeSlots <= 0 {
			// The planner was told not to propose and complied. That is neither
			// progress nor a stall: attempts are still running, so the Run is
			// working. Counting it as no-progress would end a healthy saturated
			// board after `stagnation_rounds` quiet rounds.
			return nil
		}
		// A planner that returns nothing while work is available is a miss, not
		// proof the Run is over. Give it the patience the operator configured
		// (stagnation_rounds) instead of ending the Run on the first empty reply;
		// smaller models routinely emit one empty round before producing a plan.
		// Clear the planned marker so the loop actually wakes it again: the
		// situation signature is unchanged, so nothing else would.
		r.plannedSituation = ""
		return r.noProgress("reason produced no intents while executor slots were free")
	}
	// Validate against the ceiling the planner was shown, not the slot count
	// at completion. Attempts finish while the planner is thinking, so a report
	// that was correct for its own snapshot can exceed the current free slots.
	// Proposals beyond that ceiling stay rejected wholesale.
	if err := core.ValidateReasonReport(result.report, ceiling > 0, ceiling); err != nil {
		return r.rejectReason(result, err)
	}
	// Hitting the Intent ceiling is a resource limit, not a control failure. The
	// Run may already hold the evidence it needs, so hand the decision to the
	// graph authority instead of discarding the Run: if every goal is proven the
	// Run succeeds, and if not the normal verification path applies.
	if max := r.policy().Exploration.MaxTotalIntents; max > 0 && len(board.Intents)+len(result.report.Intents) > max {
		r.reasonFailures = 0
		r.goalCandidate = true
		_, err := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{GoalCandidate: true}})
		return err
	}
	now := r.now()
	entries := make([]entry, 0, len(result.report.Intents)*4+1)
	intentIDs := make([]string, 0, len(result.report.Intents))
	denied := 0
	for _, proposal := range result.report.Intents {
		candidate := core.Intent{
			RunID: r.id, FromClaimIDs: append([]string(nil), proposal.From...),
			Description: proposal.Description, Class: proposal.Class, Target: proposal.Target,
		}
		// The gate runs before an identity is allocated: a refused proposal has
		// no board identity, so it must not consume an Intent id that later
		// reads as a gap in the frontier.
		if reason, ok := r.admitIntent(candidate); !ok {
			entries = append(entries, r.recordDenial(candidate, reason, now))
			denied++
			continue
		}
		intentID, err := r.writer.entity("intent")
		if err != nil {
			return err
		}
		intent := core.Intent{
			ID: intentID, RunID: r.id, FromClaimIDs: append([]string(nil), proposal.From...),
			Description: proposal.Description, Class: proposal.Class, Target: proposal.Target,
			State: core.IntentOpen, CreatedAt: now,
		}
		if err := core.ValidateIntent(intent); err != nil {
			return r.rejectReason(result, err)
		}
		for _, claimID := range intent.FromClaimIDs {
			if !hasClaim(board, claimID) {
				return r.rejectReason(result, fmt.Errorf("intent source claim %q does not exist", claimID))
			}
		}
		entries = append(entries, entry{core.RecordIntentProposed, core.IntentProposedRecord{Intent: intent}})
		entries = append(entries, r.graphIntentNode(intent, now)...)
		intentIDs = append(intentIDs, intent.ID)
	}
	r.reasonFailures = 0
	// A round whose every proposal was refused is not a protocol failure: the
	// planner answered correctly and the envelope said no. It is still no
	// progress, so it counts against stagnation_rounds and the Run converges to
	// `stagnated` instead of spinning on the same refused direction.
	if len(intentIDs) == 0 && denied > 0 {
		entries = append(entries, entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{}})
		if _, err := r.writer.append(r.ctx, now, entries...); err != nil {
			return err
		}
		r.plannedSituation = ""
		return r.noProgress("every proposed intent was denied by scope")
	}
	entries = append(entries, entry{core.RecordReasonCompleted, core.ReasonCompletedRecord{IntentIDs: intentIDs}})
	_, err := r.writer.append(r.ctx, now, entries...)
	return err
}

// graphIntentNode mirrors a proposed Intent as an exploration-graph node so the
// board carries both the claim/intent lifecycle and the reasoning trail.
func (r *activeRun) graphIntentNode(intent core.Intent, now time.Time) []entry {
	payload, err := core.CanonicalJSON(map[string]any{"description": intent.Description})
	if err != nil {
		return nil
	}
	node := core.Node{
		ID: intent.ID, RunID: r.id, Kind: core.NodeIntent, State: core.NodeOpen,
		Payload: payload, CreatedAt: now, UpdatedAt: now,
	}
	entries := []entry{{core.RecordNodeCreated, core.NodeCreatedRecord{Node: node}}}
	entries = append(entries, r.graphDerivedFromEdges(intent, now)...)
	return entries
}

// graphWriteBack mirrors a concluded Intent's Claim as a fact or finding node
// yielded by the intent.
func (r *activeRun) graphWriteBack(intentID string, claim core.Claim, now time.Time) []entry {
	kind := core.NodeFact
	if claim.Kind == core.ClaimFinding {
		kind = core.NodeFinding
	}
	payload, err := core.CanonicalJSON(map[string]any{
		"claim_id": claim.ID, "description": claim.Description,
	})
	if err != nil {
		return nil
	}
	node := core.Node{
		ID: claim.ID, RunID: r.id, Kind: kind, State: core.NodeConfirmed,
		Payload: payload, CreatedAt: now, UpdatedAt: now, SourceIntentID: intentID,
	}
	return []entry{
		{core.RecordNodeCreated, core.NodeCreatedRecord{Node: node}},
		{core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{
			RunID: r.id, From: intentID, Rel: core.EdgeYields, To: claim.ID, CreatedAt: now,
		}}},
	}
}

// intentNodeTransitionEntry mirrors an Intent state change onto its graph node
// as one entry, so the caller can commit it in the same journal batch as the
// Intent/Attempt record it describes. A missing node or an already-target state
// yields no entry.
func intentNodeTransitionEntry(board core.Board, intentID string, to core.NodeState, reason string, at time.Time) (entry, bool) {
	_, node, ok := board.FindNode(intentID)
	if !ok {
		return entry{}, false // not a graph-mirrored intent
	}
	if node.State == to {
		return entry{}, false
	}
	return entry{core.RecordNodeStateChanged, core.NodeStateChangedRecord{
		NodeID: intentID, From: node.State, To: to, Reason: reason, At: at,
	}}, true
}

// canceledAttemptEntries builds the atomic cancellation batch for one attempt:
// the cancelled attempt, the intent abandonment when it is still claimed, and
// the matching graph node transition.
func canceledAttemptEntries(board core.Board, attemptID, intentID, reason string, at time.Time) []entry {
	entries := []entry{{core.RecordAttemptCancelled, core.AttemptCancelledRecord{AttemptID: attemptID, At: at}}}
	abandoned := false
	for _, intent := range board.Intents {
		if intent.ID == intentID && intent.State == core.IntentClaimed {
			entries = append(entries, entry{core.RecordIntentAbandoned, core.IntentAbandonedRecord{IntentID: intentID, Reason: reason, At: at}})
			abandoned = true
			break
		}
	}
	if abandoned {
		if e, ok := intentNodeTransitionEntry(board, intentID, core.NodeAbandoned, reason, at); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

// graphDerivedFromEdges connects a new intent to the claims (and thus graph
// nodes) it was reasoned from.
func (r *activeRun) graphDerivedFromEdges(intent core.Intent, now time.Time) []entry {
	entries := make([]entry, 0, len(intent.FromClaimIDs))
	for _, claimID := range intent.FromClaimIDs {
		entries = append(entries, entry{core.RecordEdgeCreated, core.EdgeCreatedRecord{Edge: core.Edge{
			RunID: r.id, From: claimID, Rel: core.EdgeDerivedFrom, To: intent.ID, CreatedAt: now,
		}}})
	}
	return entries
}

// validateGoalCandidate rejects a goal candidate while the Run has recorded
// nothing an attempt actually observed.
//
// On the bench the planner asked for verification one second after claiming
// three attempts and before any of them had settled; the Run finalized with the
// verdict "no flag in evidence" while the attempts that would have found it
// were still running. Origin and goal claims restate the objective and carry no
// observations or artifacts, so citing them asserts evidence that does not
// exist.
//
// What this checks is whether the Run can be judged at all, which is a
// coordination concern the code owns. Whether a particular finding is
// convincing stays with the model.
func (r *activeRun) validateGoalCandidate(board core.Board, candidate *core.GoalCandidate) error {
	cited := false
	for _, id := range candidate.From {
		_, claim, ok := board.FindClaim(id)
		if !ok {
			return fmt.Errorf("goal candidate cites claim %q, which does not exist", id)
		}
		if claim.Kind.RequiresEvidence() &&
			(len(claim.ObservationIDs) > 0 || len(claim.ArtifactIDs) > 0) &&
			claimHasConfirmedEvidenceNode(board, claim.ID) {
			cited = true
		}
	}
	if cited {
		return nil
	}
	if len(r.active) > 0 {
		return fmt.Errorf("%d attempt(s) are still running and no cited evidence has landed yet; the goal cannot be judged before it reports", len(r.active))
	}
	return fmt.Errorf("goal candidate cited no claim with observations or artifacts; nothing has been observed yet")
}

// applyProofs records each prove_goal atomically. A proof that names a missing
// node or an already-met goal fails the whole batch.
//
// The evidence node must be a finding or fact with real provenance: a node whose
// payload names a claim that carries observations or artifacts. Origin is
// mirrored as a fact node, so "fact or finding" alone accepted the origin node
// -- the objective restated -- as proof of the objective. That is the same
// artifact-free-success hole as a goal_candidate citing the goal claim, so both
// paths share one rule: success needs something observed.
func (r *activeRun) applyProofs(proofs []core.GoalProof) error {
	board := r.writer.boardSnapshot()
	entries := make([]entry, 0, len(proofs))
	now := r.now()
	for _, proof := range proofs {
		_, goal, ok := board.FindNode(proof.GoalID)
		if !ok {
			return fmt.Errorf("proof goal %q does not exist", proof.GoalID)
		}
		if goal.Kind != core.NodeGoal {
			return fmt.Errorf("proof target %q is a %s node, not a goal", proof.GoalID, goal.Kind)
		}
		_, evidence, ok := board.FindNode(proof.EvidenceID)
		if !ok {
			return fmt.Errorf("proof evidence %q does not exist", proof.EvidenceID)
		}
		switch evidence.Kind {
		case core.NodeFinding, core.NodeFact:
		default:
			return fmt.Errorf("proof evidence %q is a %s node; cite a finding or fact that records what was observed", proof.EvidenceID, evidence.Kind)
		}
		if evidence.State != core.NodeConfirmed {
			return fmt.Errorf("proof evidence %q is %s, not confirmed", proof.EvidenceID, evidence.State)
		}
		if !nodeHasProvenance(board, evidence) {
			return fmt.Errorf("proof evidence %q records no observation or artifact; prove the goal from evidence an attempt actually archived", proof.EvidenceID)
		}
		entries = append(entries, entry{core.RecordGoalMet, core.GoalMetRecord{
			GoalID: proof.GoalID, EvidenceID: proof.EvidenceID, Reason: proof.Reason, At: now,
		}})
	}
	_, err := r.writer.append(r.ctx, now, entries...)
	return err
}

// nodeHasProvenance reports whether a fact/finding node's payload names a claim
// that carries observations or artifacts. Payload is opaque to the graph, so an
// unparseable or claim-less payload is treated as no provenance and fails
// closed.
func nodeHasProvenance(board core.Board, node core.Node) bool {
	claimID, ok := core.NodeClaimID(node)
	if !ok {
		return false
	}
	_, claim, ok := board.FindClaim(claimID)
	if !ok {
		return false
	}
	return len(claim.ObservationIDs) > 0 || len(claim.ArtifactIDs) > 0
}

// claimHasConfirmedEvidenceNode reports whether the board holds a confirmed
// fact or finding node whose payload names claimID and which carries real
// provenance. A goal candidate must cite such a claim, not merely any claim
// somewhere on the board.
func claimHasConfirmedEvidenceNode(board core.Board, claimID string) bool {
	for _, node := range board.Nodes {
		if node.Kind != core.NodeFact && node.Kind != core.NodeFinding {
			continue
		}
		if node.State != core.NodeConfirmed {
			continue
		}
		if id, ok := core.NodeClaimID(node); !ok || id != claimID {
			continue
		}
		if nodeHasProvenance(board, node) {
			return true
		}
	}
	return false
}

func hasNode(board core.Board, id string) bool {
	_, _, ok := board.FindNode(id)
	return ok
}

// stopProbe returns a predicate that reports whether this slot's declared stop
// signal has appeared in its workspace. Nil means the policy disables early
// stopping, which keeps the previous "explore until budget" behaviour.
func (r *activeRun) stopProbe(sessionID string) func() bool {
	rel := strings.TrimSpace(r.policy().Exploration.StopSignalFile)
	if rel == "" {
		return nil
	}
	dir := r.dirs.SessionDir(sessionID)
	return func() bool {
		info, err := os.Stat(filepath.Join(dir, rel))
		return err == nil && info.Mode().IsRegular() && info.Size() > 0
	}
}

// situationSignature summarises the information the planner can act on. It
// deliberately excludes Intent/Attempt churn: an Intent moving open->claimed is
// the expected consequence of the planner's own dispatch and tells it nothing
// it does not already know, so counting it would burn a planning round per
// dispatch. What does matter is new evidence (findings, negative claims, hints)
// and goal state.
//
// This mirrors the trigger sets of the systems this loop was compared against:
// ARTEX wakes the planner on done/finding/goal/hint, Cairn on a fact or hint
// count increase.
func situationSignature(board core.Board) string {
	var findings, hints, metGoals, totalGoals, settled int
	for _, claim := range board.Claims {
		if claim.Kind == core.ClaimFinding || claim.Kind == core.ClaimNegative {
			findings++
		}
	}
	for _, attempt := range board.Attempts {
		if attempt.Phase != core.IntentAttemptRunning {
			settled++
		}
	}
	for _, node := range board.Nodes {
		switch node.Kind {
		case core.NodeHint:
			hints++
		case core.NodeGoal:
			totalGoals++
			if node.State == core.NodeMet {
				metGoals++
			}
		}
	}
	return fmt.Sprintf("findings=%d hints=%d goals=%d/%d settled=%d", findings, hints, metGoals, totalGoals, settled)
}

// plannerHasNewInput reports whether a planning round is warranted. Planning is
// woken by a change in the situation, not by an idle slot: a finding arriving
// while every Executor slot is busy is exactly when the planner needs to run,
// because proving a goal is a planner authority and a saturated board is the
// normal state of a healthy parallel Run.
//
// The earlier form required a free slot, which deadlocked: attempts stayed
// claimed until their own turn ended, so new evidence could never be proven
// until every worker had stopped, and a long attempt held the verdict hostage.
func (r *activeRun) plannerHasNewInput() bool {
	if situationSignature(r.writer.boardSnapshot()) != r.plannedSituation {
		return true
	}
	// Heartbeat fallback: a board whose signature stopped changing can still be
	// stuck, because the signature only counts states and a worker that is
	// burning its whole budget without producing a finding leaves it identical.
	// Waking the planner anyway lets it re-judge the goal against evidence the
	// graph already holds. ARTEX does the same with a 600s planner heartbeat.
	heartbeat := r.policy().Exploration.PlannerHeartbeat
	if heartbeat <= 0 || r.lastPlannedAt.IsZero() {
		return false
	}
	return r.now().Sub(r.lastPlannedAt) >= heartbeat
}

// ingestHint records operator guidance as a hint graph node. The operator
// rewrites <run root>/<HintFile>; each distinct content is recorded once so the
// planner and workers see it, and repeated reads stay cheap.
func (r *activeRun) ingestHint() error {
	rel := strings.TrimSpace(r.policy().Exploration.HintFile)
	if rel == "" {
		return nil
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("hint file %q escapes the run directory", rel)
	}
	data, err := os.ReadFile(filepath.Join(r.dirs.Root(), clean))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read hint file: %w", err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" || text == r.hintSeen {
		return nil
	}
	nodeID, err := r.writer.entity("hint")
	if err != nil {
		return err
	}
	payload, err := core.CanonicalJSON(map[string]any{"description": truncate(text, 4<<10)})
	if err != nil {
		return err
	}
	now := r.now()
	node := core.Node{
		ID: nodeID, RunID: r.id, Kind: core.NodeHint, State: core.NodeActive,
		Payload: payload, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := r.writer.append(r.ctx, now, entry{core.RecordNodeCreated, core.NodeCreatedRecord{Node: node}}); err != nil {
		return err
	}
	r.hintSeen = text
	return nil
}

func (r *activeRun) rejectReason(result reasonResult, err error) error {
	r.reasonFailures++
	// A rejected report must not count as "this situation was considered":
	// clear the marker so the loop retries the same board.
	r.plannedSituation = ""
	redacted := r.writer.redactor.Redact(err.Error())
	if _, appendErr := r.writer.append(r.ctx, r.now(), entry{core.RecordReasonRejected, core.ReasonRejectedRecord{Error: redacted, At: r.now()}}); appendErr != nil {
		return appendErr
	}
	if max := r.policy().Exploration.MaxReasonerFailures; max > 0 && r.reasonFailures >= max {
		return r.stagnate("reasoner failures reached the configured maximum")
	}
	return nil
}

func (r *activeRun) handleAttempt(result attemptResult) error {
	// Clear only the slot this result belongs to; other attempts keep running.
	if slot, ok := r.active[result.attempt.ID]; ok {
		slot.cancel()
		delete(r.active, result.attempt.ID)
	}
	if err := r.addUsage(r.ctx, result.usage); err != nil {
		return err
	}
	result.attempt.FinishedAt = r.now()
	result.attempt.Conclusion = result.conclusion
	if result.err != nil {
		if isPanic(result.err) {
			r.setControlError(result.err)
			return result.err
		}
		return r.failAttempt(result, r.writer.redactor.Redact(result.err.Error()), false)
	}
	if result.report.Claim == nil {
		return r.failAttempt(result, "attempt produced no claim", false)
	}
	now := r.now()
	claimProposal := result.report.Claim
	if !claimProposal.Kind.RequiresEvidence() {
		return r.failAttempt(result, "attempt produced an unsupported claim kind", false)
	}
	selected := referencedObservations(result.report)
	var side evidenceArchive
	observations, err := archiveEvidence(r.ctx, r.runner.store, r.writer.redactor, r.runner.workspace, core.EvidenceArchiveRequest{
		Now: now, RunID: r.id, IntentID: result.intent.ID, AttemptID: result.attempt.ID,
		SessionID: result.attempt.SessionID, WorkspaceDir: r.dirs.SessionDir(result.attempt.SessionID),
		Target: r.target, Observations: selected,
		MaxFiles:     r.policy().Evidence.MaxEvidenceFilesPerAttempt,
		MaxFileBytes: r.policy().Evidence.MaxArtifactBytes, MaxTotalBytes: r.policy().Evidence.MaxAttemptArtifactBytes,
	}, &side)
	if err != nil {
		var storeErr *ArtifactStoreError
		if errors.As(err, &storeErr) {
			r.setControlError(err)
			return err
		}
		// A fact the kernel cannot trace to this observation's archived files is
		// not a retryable report error: accepting it would put an unsourced
		// assertion on the board, so the attempt fails closed.
		if errors.Is(err, core.ErrFactProvenance) {
			// Keep the detail: "fact 2 cites X" tells the planner what to fix,
			// the constant only tells it that something went wrong.
			return r.failAttempt(result, r.writer.redactor.Redact("fact_provenance_missing: "+err.Error()), false)
		}
		return r.failAttempt(result, r.writer.redactor.Redact(err.Error()), false)
	}
	claimID, err := r.writer.entity("claim")
	if err != nil {
		return err
	}
	entries := make([]entry, 0, len(observations)*2+3+len(side.Rejections))
	for _, rejection := range side.Rejections {
		entries = append(entries, entry{core.RecordFactRejected, core.FactRejectedRecord{
			AttemptID: result.attempt.ID, Observation: rejection.Observation,
			Index: rejection.Index, Reason: r.writer.redactor.Redact(rejection.Reason), At: now,
		}})
	}
	observationRecords, observationIDs, artifactIDs := observationEntries(observations)
	entries = append(entries, observationRecords...)
	claim := core.Claim{
		ID: claimID, RunID: r.id, TaskID: r.manifest.Task.ID, Kind: claimProposal.Kind,
		Description: claimProposal.Description, SourceIntentID: result.intent.ID,
		ObservationIDs: observationIDs, ArtifactIDs: artifactIDs, CreatedAt: now,
	}
	if err := core.ValidateClaim(claim); err != nil {
		return r.failAttempt(result, r.writer.redactor.Redact(err.Error()), false)
	}
	result.attempt.Phase = core.IntentAttemptConcluded
	entries = append(entries,
		entry{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: claim}},
		entry{core.RecordAttemptConcluded, core.AttemptConcludedRecord{AttemptID: result.attempt.ID, Conclusion: result.conclusion, At: now}},
		entry{core.RecordIntentConcluded, core.IntentConcludedRecord{IntentID: result.intent.ID, ResultClaimID: claim.ID, At: now}},
	)
	entries = append(entries, r.graphWriteBack(result.intent.ID, claim, now)...)
	if e, ok := intentNodeTransitionEntry(r.writer.boardSnapshot(), result.intent.ID, core.NodeDone, "", now); ok {
		entries = append(entries, e)
	}
	if _, err := r.writer.append(r.ctx, now, entries...); err != nil {
		return err
	}
	r.nonGrowth = 0
	return nil
}

func referencedObservations(report core.AttemptReport) []core.ObservationProposal {
	if report.Claim == nil || len(report.Claim.ObservationRefs) == 0 {
		return nil
	}
	byID := make(map[string]core.ObservationProposal, len(report.Observations))
	for _, observation := range report.Observations {
		byID[observation.LocalID] = observation
	}
	selected := make([]core.ObservationProposal, 0, len(report.Claim.ObservationRefs))
	for _, ref := range report.Claim.ObservationRefs {
		if observation, ok := byID[ref]; ok {
			selected = append(selected, observation)
		}
	}
	return selected
}

func (r *activeRun) failAttempt(result attemptResult, errorText string, control bool) error {
	now := r.now()
	if text := strings.TrimSpace(errorText); text != "" {
		r.recentFailures = append(r.recentFailures, truncate(text, 240))
		if len(r.recentFailures) > 3 {
			r.recentFailures = r.recentFailures[len(r.recentFailures)-3:]
		}
	}
	result.attempt.Phase = core.IntentAttemptFailed
	result.attempt.Error = errorText
	result.attempt.FinishedAt = now
	// A late failure on a Run whose goal is already proven must not reopen the
	// Intent: the verdict is being finalized from the graph and reopening work
	// would contradict it. Usage was already accounted by the caller. Resume
	// replays a board that may carry a goal candidate, so this only fires once a
	// goal has actually been proven and no planning round is in flight.
	//
	// The Attempt is still recorded as cancelled. Returning without a record
	// left it `running` forever in the board and store, which made every
	// post-mortem of a proven Run report attempts that were still in flight
	// after the Run had finalized.
	if r.goalCandidate && !r.reasonInFlight && !r.settlingSince.IsZero() {
		result.attempt.Phase = core.IntentAttemptCancelled
		board := r.writer.boardSnapshot()
		entries := canceledAttemptEntries(board, result.attempt.ID, result.intent.ID, "goal proven before attempt settled", now)
		_, err := r.writer.append(r.ctx, now, entries...)
		return err
	}
	board := r.writer.boardSnapshot()
	entries := []entry{{core.RecordAttemptFailed, core.AttemptFailedRecord{AttemptID: result.attempt.ID, Error: errorText, At: now}}}
	attempts := len(r.attemptsFor(result.intent.ID))
	reopened := attempts < r.policy().Exploration.MaxAttemptsPerIntent
	nodeState := core.NodeAbandoned
	if reopened {
		entries = append(entries, entry{core.RecordIntentReopened, core.IntentReopenedRecord{IntentID: result.intent.ID, At: now}})
		nodeState = core.NodeOpen
	} else {
		entries = append(entries, entry{core.RecordIntentAbandoned, core.IntentAbandonedRecord{IntentID: result.intent.ID, Reason: errorText, At: now}})
	}
	if e, ok := intentNodeTransitionEntry(board, result.intent.ID, nodeState, errorText, now); ok {
		entries = append(entries, e)
	}
	if _, err := r.writer.append(r.ctx, now, entries...); err != nil {
		return err
	}
	if control {
		return fmt.Errorf("attempt failed: %s", errorText)
	}
	// A failed attempt is not a stagnation round. Repeated failure is already
	// bounded upstream by `max_attempts_per_intent`, which abandons the Intent
	// once exhausted; the frontier then shrinks and the planner's own empty
	// reply is what legitimately signals a stall. Counting each failure here as
	// well double-bounded the same signal and killed healthy Runs in three
	// rounds, because a cancelled or unparseable attempt is common and transient.
	return nil
}

func (r *activeRun) attemptsFor(intentID string) []core.IntentAttempt {
	var out []core.IntentAttempt
	for _, attempt := range r.writer.boardSnapshot().Attempts {
		if attempt.IntentID == intentID {
			out = append(out, attempt)
		}
	}
	return out
}

// noProgress counts a round that produced nothing usable. The Run only ends as
// stagnant once `stagnation_rounds` such rounds accumulate; growth resets the
// counter. This is the coordination envelope doing its job: code bounds how
// long a stall is tolerated, while the model decides whether work remains.
func (r *activeRun) noProgress(reason string) error {
	r.nonGrowth++
	limit := r.policy().Exploration.StagnationRounds
	if limit <= 0 {
		limit = core.DefaultRunPolicy().Exploration.StagnationRounds
	}
	if _, err := r.writer.round(r.ctx, r.now(), r.writer.stateSnapshot().Usage, r.nonGrowth, r.reasonFailures, false); err != nil {
		return err
	}
	if r.nonGrowth < limit {
		return nil
	}
	return r.stagnate(reason)
}

func (r *activeRun) stagnate(reason string) error {
	if r.stopped {
		return nil
	}
	r.stopped = true
	r.stagnated = true
	state := r.writer.stateSnapshot()
	if _, err := r.writer.round(r.ctx, r.now(), state.Usage, r.nonGrowth, r.reasonFailures, true); err != nil {
		return err
	}
	return nil
}

// addUsage accumulates one turn's usage. Concurrent attempts and the planner
// all report usage, so the read-modify-write is serialized: writer.round
// rejects a total that decreases, and two racers reading the same base would
// produce exactly that.
func (r *activeRun) addUsage(ctx context.Context, delta core.Usage) error {
	if delta == (core.Usage{}) {
		return nil
	}
	r.usageMu.Lock()
	defer r.usageMu.Unlock()
	state := r.writer.stateSnapshot()
	next := addUsage(state.Usage, delta)
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), 5*time.Second)
	defer cancel()
	if _, err := r.writer.round(recordCtx, r.now(), next, r.nonGrowth, r.reasonFailures, r.stagnated); err != nil {
		r.setControlError(err)
		return err
	}
	if breach := budgetBreach(r.policy().Budget, next); breach != nil {
		r.setBudgetError(breach)
		r.cancel()
	}
	return nil
}

// reachedSettleGrace reports whether a settled Run has waited long enough for
// in-flight attempts to land their own result. The first call starts the clock.
func (r *activeRun) reachedSettleGrace() bool {
	grace := r.policy().Exploration.SettleGrace
	if grace <= 0 {
		grace = core.DefaultRunPolicy().Exploration.SettleGrace
	}
	now := r.now()
	if r.settlingSince.IsZero() {
		r.settlingSince = now
		return false
	}
	return now.Sub(r.settlingSince) >= grace
}

// cancelActive cancels every in-flight attempt without draining it. Slots stay
// in r.active until their results arrive on resultCh, so the loop keeps
// recording usage and cancellation events while the verdict path proceeds.
func (r *activeRun) cancelActive(reason string) {
	for _, slot := range r.active {
		slot.cancel()
		slot.cancelReason = reason
	}
}

// stopWork cancels every in-flight attempt and the planner turn, then drains
// their results so usage and cancellation records still land.
func (r *activeRun) stopWork() {
	drain := r.policy().Exploration.DrainTimeout
	if drain <= 0 {
		drain = core.DefaultRunPolicy().Exploration.DrainTimeout
	}
	pending := make(map[string]*activeSlot, len(r.active))
	for attemptID, slot := range r.active {
		slot.cancel()
		pending[attemptID] = slot
	}
	deadline := time.After(drain)
	for len(pending) > 0 {
		select {
		case result := <-r.resultCh:
			if _, ok := pending[result.attempt.ID]; !ok {
				continue
			}
			delete(pending, result.attempt.ID)
			delete(r.active, result.attempt.ID)
			_ = r.addUsage(context.Background(), result.usage)
			r.recordCanceledAttempt(result)
		case <-deadline:
			for attemptID, slot := range pending {
				delete(r.active, attemptID)
				r.recordCanceledSlot(slot)
			}
			pending = map[string]*activeSlot{}
		}
	}
	if r.reasonInFlight {
		select {
		case result := <-r.reasonCh:
			r.reasonInFlight = false
			_ = r.addUsage(context.Background(), result.usage)
		case <-time.After(drain):
		}
	}
}

func (r *activeRun) recordCanceledAttempt(result attemptResult) {
	result.attempt.Phase = core.IntentAttemptCancelled
	result.attempt.FinishedAt = r.now()
	if result.err != nil {
		result.attempt.Error = r.writer.redactor.Redact(result.err.Error())
	}
	r.recordCanceledSlot(&activeSlot{intent: result.intent, attempt: result.attempt})
}

func (r *activeRun) recordCanceledSlot(slot *activeSlot) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := r.now()
	attempt := slot.attempt
	attempt.Phase = core.IntentAttemptCancelled
	attempt.FinishedAt = now
	board := r.writer.boardSnapshot()
	entries := canceledAttemptEntries(board, attempt.ID, attempt.IntentID, "run canceled before conclusion", now)
	if _, err := r.writer.append(ctx, now, entries...); err != nil {
		if !errors.Is(err, ErrRunClosed) {
			r.setControlError(err)
		}
	}
}

func (r *activeRun) cleanupSessions() error {
	var errs []error
	for _, sessionID := range r.sessionIDs {
		session := r.sessions[sessionID]
		if session == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.runner.closeTimeout)
		abortErr := session.Abort(ctx)
		closeErr := session.Close(ctx)
		cancel()
		if abortErr != nil {
			errs = append(errs, fmt.Errorf("abort session %s: %w", sessionID, abortErr))
		}
		if closeErr != nil {
			errs = append(errs, fmt.Errorf("close session %s: %w", sessionID, closeErr))
		}
	}
	return errors.Join(errs...)
}

func (r *activeRun) cleanupTarget() error {
	if !r.targetOwned || r.spec.Provisioner == nil {
		return nil
	}
	r.targetOwned = false
	ctx, cancel := context.WithTimeout(context.Background(), r.runner.closeTimeout)
	defer cancel()
	if err := r.spec.Provisioner.Close(ctx, r.target); err != nil {
		return fmt.Errorf("close target: %w", err)
	}
	return nil
}

func (r *activeRun) finish() error {
	r.stopWork()
	if err := errors.Join(r.cleanupSessions(), r.cleanupTarget()); err != nil {
		r.setCleanupError(err)
	}
	// Look for the objective artefact the agent may have produced without
	// archiving it. Harvest adds evidence and a claim; whether it counts is
	// still the verifier's call.
	if found, harvestErr := r.harvestObjective(context.WithoutCancel(r.ctx)); harvestErr != nil {
		r.setCleanupError(fmt.Errorf("harvest: %w", harvestErr))
	} else if found > 0 {
		r.goalCandidate = true
	}
	outcome, verdict, errorText, decisionErr := r.decide()
	if outcome == core.OutcomeSucceeded && (verdict == nil || !verdict.Success) {
		outcome, errorText = core.OutcomeFailed, "success requires a successful graph or verifier verdict"
		decisionErr = errors.New(errorText)
	}
	// A non-success outcome may never advertise a successful verdict.
	if outcome != core.OutcomeSucceeded && verdict != nil && verdict.Success {
		verdict = nil
	}
	finalizeErr := r.persistTerminal(outcome, verdict, errorText)
	if finalizeErr != nil {
		verdict = nil
	}
	result := core.RedactRunResult(r.writer.redactor, core.ResultFrom(r.writer.stateSnapshot(), r.writer.boardSnapshot(), verdict))
	r.setResult(result, r.redactError(errors.Join(decisionErr, finalizeErr)))
	r.cancel()
	return nil
}

func (r *activeRun) decide() (core.Outcome, *core.Verdict, string, error) {
	if err := r.controlError(); err != nil {
		return core.OutcomeFailed, nil, err.Error(), err
	}
	if breach := r.budgetError(); breach != nil {
		return core.OutcomeFailed, nil, breach.Error(), breach
	}
	if err := r.ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// A Run that ran out of time may still hold the answer. Judging it
			// now is the difference between "timed out" and "solved, late".
			if outcome, verdict, message, judged := r.judgeOnTimeout(); judged {
				return outcome, verdict, message, nil
			}
			return core.OutcomeTimedOut, nil, "run wall time exceeded", err
		}
		return core.OutcomeCancelled, nil, "run canceled", err
	}
	if r.stagnated {
		if r.objective.accepted > 0 {
			return core.OutcomeFailed, nil,
				fmt.Sprintf("partial %d/%d: the Run stopped before the objective was complete", r.objective.accepted, r.objective.total), nil
		}
		return core.OutcomeStagnated, nil, "run stagnated without proving its goals or obtaining a verifier verdict", nil
	}
	if r.goalCandidate {
		return r.verify()
	}
	// Teardown failures only explain a Run that has nothing else to say.
	if err := r.cleanupError(); err != nil {
		return core.OutcomeFailed, nil, err.Error(), err
	}
	err := errors.New("run ended without a goal candidate")
	return core.OutcomeFailed, nil, err.Error(), err
}

func (r *activeRun) verify() (core.Outcome, *core.Verdict, string, error) {
	state := r.writer.stateSnapshot()
	switch state.Phase {
	case core.PhaseRunning:
		if _, err := r.writer.advance(r.ctx, core.Transition{Kind: core.TransitionGoalCandidate, At: r.now()}); err != nil {
			return core.OutcomeFailed, nil, err.Error(), err
		}
		state = r.writer.stateSnapshot()
	case core.PhaseVerifying:
	default:
		err := fmt.Errorf("run cannot verify from phase %q", state.Phase)
		return core.OutcomeFailed, nil, err.Error(), err
	}
	if !state.GoalCandidate {
		err := errors.New("verification requires a goal candidate")
		return core.OutcomeFailed, nil, err.Error(), err
	}
	// The exploration graph is a first-class success authority: when every goal
	// node is met with a proving edge, the graph itself closes the Run.
	board := r.writer.boardSnapshot()
	if board.GoalsMet() {
		level, claims := graphVerification(board)
		verdict := core.Verdict{
			Authority: core.VerdictAuthorityGraph, Success: true, Score: 100,
			Level:   level,
			Claims:  claims,
			Message: "every goal is met by an evidenced prove_goal",
		}
		// Board metadata cannot detect a deleted or tampered artifact blob, so
		// reopen and re-hash the evidence every proving edge actually cites.
		if err := r.verifyProofArtifacts(board); err != nil {
			return core.OutcomeFailed, nil, err.Error(), err
		}
		// A configured verifier is a required negative check, not a no-op: a
		// rejection, panic, timeout or error fails the Run.
		if r.spec.Verifier != nil {
			ok, verifierVerdict, message, err := r.runOptionalVerifier()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					return core.OutcomeTimedOut, nil, "run wall time exceeded", err
				}
				if errors.Is(err, context.Canceled) {
					return core.OutcomeCancelled, nil, "run canceled", err
				}
				return core.OutcomeFailed, nil, message, err
			}
			if !ok {
				return core.OutcomeFailed, verifierVerdict, message, nil
			}
		}
		// A proven goal is still only as strong as its evidence. With a
		// configured minimum the graph verdict must reach it, or the Run fails
		// instead of advertising a confirmation it cannot stand behind.
		if err := core.ValidateSuccessVerdictWithPolicy(&verdict, r.policy().MinLevelForSuccess()); err != nil {
			// Keep the level and the reason, drop the success claim: a stored
			// verdict that says "success" on a failed Run would be read as
			// confirmation by every report.
			verdict.Success = false
			verdict.Message = err.Error()
			return core.OutcomeFailed, &verdict, err.Error(), nil
		}
		// The digest identifies the verdict that is actually stored, so it is
		// sealed only after every judgement that can change it.
		if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordVerifierCompleted, core.VerifierCompletedRecord{
			VerdictSHA256: verdictDigest(verdict), DurationMs: 0,
		}}); err != nil {
			return core.OutcomeFailed, nil, err.Error(), err
		}
		return core.OutcomeSucceeded, &verdict, "", nil
	}
	if r.spec.Verifier == nil {
		return core.OutcomeFailed, nil, "goals are not proven and no verifier is configured", errors.New("goals are not proven and no verifier is configured")
	}
	if r.cachedVerdict == nil {
		if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordVerifierStarted, core.VerifierStartedRecord{}}); err != nil {
			return core.OutcomeFailed, nil, err.Error(), err
		}
	}
	artifacts, err := r.runner.store.ListArtifacts(r.ctx, r.id)
	if err != nil {
		return core.OutcomeFailed, nil, err.Error(), err
	}
	evidenceDir, cleanup, err := r.runner.workspace.MaterializeEvidence(r.ctx, r.root, artifacts, r.runner.store.OpenArtifact)
	if err != nil {
		return core.OutcomeFailed, nil, err.Error(), err
	}
	if cleanup != nil {
		defer func() { _ = cleanup() }()
	}
	started := r.now()
	var (
		verdict   core.Verdict
		verifyErr error
	)
	if r.cachedVerdict != nil {
		// The objective check already asked the arena. Asking again would spend
		// a second submission for the same evidence.
		verdict = *r.cachedVerdict
	} else {
		verdict, verifyErr = verifySafe(r.ctx, r.spec.Verifier, core.VerifyRequest{
			RunID: r.id, Task: r.manifest.Task, Target: r.target, EvidenceDir: evidenceDir,
			Claims: board.Claims,
		})
	}
	duration := r.now().Sub(started)
	if verifyErr == nil {
		verdict.Authority = core.VerdictAuthorityVerifier
	}
	var verdictSHA string
	if verifyErr == nil {
		digest, err := core.CanonicalJSON(verdict)
		if err != nil {
			return core.OutcomeFailed, nil, err.Error(), err
		}
		sum := sha256.Sum256(digest)
		verdictSHA = hex.EncodeToString(sum[:])
	}
	if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordVerifierCompleted, core.VerifierCompletedRecord{
		VerdictSHA256: verdictSHA, DurationMs: duration.Milliseconds(),
	}}); err != nil {
		return core.OutcomeFailed, nil, err.Error(), err
	}
	if err := r.ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// A Run that ran out of time may still hold the answer. Judging it
			// now is the difference between "timed out" and "solved, late".
			if outcome, verdict, message, judged := r.judgeOnTimeout(); judged {
				return outcome, verdict, message, nil
			}
			return core.OutcomeTimedOut, nil, "run wall time exceeded", err
		}
		return core.OutcomeCancelled, nil, "run canceled", err
	}
	if verifyErr != nil {
		return core.OutcomeFailed, nil, verifyErr.Error(), verifyErr
	}
	if verdict.Success {
		// The verifier names the strength of its own check. A minimum level is
		// only enforced when the operator asked for one, and a per-claim level
		// can never be stronger than the verdict that carries it.
		if err := core.ValidateSuccessVerdictWithPolicy(&verdict, r.policy().MinLevelForSuccess()); err != nil {
			// Keep the level and the reason, drop the success claim: a stored
			// verdict that says "success" on a failed Run would be read as
			// confirmation by every report.
			verdict.Success = false
			verdict.Message = err.Error()
			return core.OutcomeFailed, &verdict, err.Error(), nil
		}
		return core.OutcomeSucceeded, &verdict, "", nil
	}
	message := strings.TrimSpace(verdict.Message)
	if message == "" {
		message = "verifier did not confirm the goal"
	}
	return core.OutcomeFailed, &verdict, message, nil
}

// verdictDigest returns the canonical digest of a verdict for the journal.
func verdictDigest(verdict core.Verdict) string {
	digest, err := core.CanonicalJSON(verdict)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(digest)
	return hex.EncodeToString(sum[:])
}

// verifyProofArtifacts reopens and re-hashes every artifact cited by the
// graph's valid proving edges. A missing, truncated or tampered blob fails the
// Run: the graph is a success authority only while its evidence still matches.
func (r *activeRun) verifyProofArtifacts(board core.Board) error {
	for _, artifact := range board.ProvenArtifacts() {
		if err := r.verifyArtifact(artifact); err != nil {
			return err
		}
	}
	return nil
}

func (r *activeRun) verifyArtifact(artifact core.Artifact) error {
	if artifact.SHA256 == "" {
		return fmt.Errorf("proof artifact %s has no sha256", artifact.ID)
	}
	opened, err := r.runner.store.OpenArtifact(r.ctx, artifact.SHA256)
	if err != nil {
		return fmt.Errorf("open proof artifact %s: %w", artifact.ID, err)
	}
	hasher := sha256.New()
	size, readErr := io.Copy(hasher, opened)
	closeErr := opened.Close()
	if readErr != nil || closeErr != nil {
		return fmt.Errorf("read proof artifact %s: %w", artifact.ID, errors.Join(readErr, closeErr))
	}
	if err := engine.VerifyArtifactBytes(artifact, hasher, size); err != nil {
		return fmt.Errorf("verify proof artifact %s: %w", artifact.ID, err)
	}
	return nil
}

// graphVerification derives the evidence level of an in-graph success. A claim
// backed by archived artifacts is "observed"; a claim with observations but no
// artifacts is only "executed". The verdict takes the weakest proving claim, so
// one thin proof cannot be averaged away by stronger ones.
func graphVerification(board core.Board) (core.VerificationLevel, []core.ClaimVerdict) {
	level := core.VerifyLevelNone
	first := true
	seen := make(map[string]struct{})
	nodes := make(map[string]core.Node, len(board.Nodes))
	for _, node := range board.Nodes {
		nodes[node.ID] = node
	}
	claimByID := make(map[string]core.Claim, len(board.Claims))
	for _, claim := range board.Claims {
		claimByID[claim.ID] = claim
	}
	claims := make([]core.ClaimVerdict, 0, len(board.Edges))
	for _, edge := range board.Edges {
		if edge.Rel != core.EdgeProves {
			continue
		}
		node, ok := nodes[edge.From]
		if !ok {
			continue
		}
		claimID, ok := core.NodeClaimID(node)
		if !ok {
			continue
		}
		if _, exists := seen[claimID]; exists {
			continue
		}
		seen[claimID] = struct{}{}
		claimLevel := core.VerifyLevelNone
		if claim, found := claimByID[claimID]; found {
			switch {
			case len(claim.ArtifactIDs) > 0 && len(claim.ObservationIDs) > 0:
				claimLevel = core.VerifyLevelObserved
			case len(claim.ObservationIDs) > 0:
				claimLevel = core.VerifyLevelExecuted
			}
		}
		claims = append(claims, core.ClaimVerdict{ClaimID: claimID, Level: claimLevel, Note: "graph proof"})
		if first || claimLevel < level {
			level = claimLevel
			first = false
		}
	}
	return level, claims
}

// runOptionalVerifier runs a configured verifier as a required negative check
// once the graph has proven every goal. Any error, timeout or refusal fails the
// Run; only a clean confirmation lets the graph verdict stand.
func (r *activeRun) runOptionalVerifier() (bool, *core.Verdict, string, error) {
	return r.runOptionalVerifierCtx(r.ctx)
}

// runOptionalVerifierCtx runs the configured verifier under an explicit
// context. A Run that ran out of wall time has a cancelled context but still
// holds evidence worth judging, so the timeout path passes a fresh one.
func (r *activeRun) runOptionalVerifierCtx(ctx context.Context) (bool, *core.Verdict, string, error) {
	if r.cachedVerdict != nil {
		cached := *r.cachedVerdict
		return cached.Success, &cached, "", nil
	}
	artifacts, err := r.runner.store.ListArtifacts(ctx, r.id)
	if err != nil {
		return false, nil, "list verifier evidence: " + err.Error(), err
	}
	evidenceDir, cleanup, err := r.runner.workspace.MaterializeEvidence(ctx, r.root, artifacts, r.runner.store.OpenArtifact)
	if err != nil {
		return false, nil, "materialize verifier evidence: " + err.Error(), err
	}
	if cleanup != nil {
		defer func() { _ = cleanup() }()
	}
	if _, err := r.writer.append(ctx, r.now(), entry{core.RecordVerifierStarted, core.VerifierStartedRecord{}}); err != nil {
		return false, nil, err.Error(), err
	}
	started := r.now()
	verdict, verifyErr := verifySafe(r.ctx, r.spec.Verifier, core.VerifyRequest{
		RunID: r.id, Task: r.manifest.Task, Target: r.target, EvidenceDir: evidenceDir,
		Claims: r.writer.boardSnapshot().Claims,
	})
	duration := r.now().Sub(started)
	var digest string
	if verifyErr == nil {
		verdict.Authority = core.VerdictAuthorityVerifier
		digest = verdictDigest(verdict)
	}
	if _, err := r.writer.append(ctx, r.now(), entry{core.RecordVerifierCompleted, core.VerifierCompletedRecord{
		VerdictSHA256: digest, DurationMs: duration.Milliseconds(),
	}}); err != nil {
		return false, nil, err.Error(), err
	}
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return false, nil, ctxErr.Error(), ctxErr
	}
	if verifyErr != nil {
		return false, nil, verifyErr.Error(), verifyErr
	}
	if !verdict.Success {
		message := strings.TrimSpace(verdict.Message)
		if message == "" {
			message = "optional verifier did not confirm the graph verdict"
		}
		return false, &verdict, message, nil
	}
	return true, &verdict, "", nil
}

func verifySafe(ctx context.Context, verifier engine.Verifier, request core.VerifyRequest) (verdict core.Verdict, err error) {
	defer capturePanic(&err)
	if verifier == nil {
		return core.Verdict{}, errors.New("verifier is required")
	}
	return verifier.Verify(ctx, request)
}

func (r *activeRun) persistTerminal(outcome core.Outcome, verdict *core.Verdict, errorText string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), r.runner.finalizeWait)
	defer cancel()
	var extra []entry
	if err := r.cleanupError(); err != nil {
		extra = append(extra, entry{core.RecordCleanupFailed, core.CleanupFailedRecord{
			Error: r.writer.redactor.Redact(err.Error()), At: r.now(),
		}})
	}
	_, err := r.writer.finalize(ctx, r.now(), outcome, errorText, verdict, extra...)
	return err
}

// freeSlots is the number of Executor slots with no in-flight attempt.
func (r *activeRun) freeSlots() int {
	free := r.slotCount() - len(r.active)
	if free < 0 {
		return 0
	}
	return free
}

// frontierOpen reports whether frontier mode is holding unclaimed work.
// Reason refills only after those Intents are claimed. Open-to-claimed is
// not new information, and calling Reason on top of it would plan a second
// frontier before the first had run. The mode is off unless max_proposals
// is set, so a Run that does not opt in still wakes while every slot is busy.
func (r *activeRun) frontierOpen() bool {
	if r.policy().Exploration.MaxProposals <= 0 {
		return false
	}
	for _, intent := range r.writer.boardSnapshot().Intents {
		if intent.State == core.IntentOpen {
			return true
		}
	}
	return false
}

// reasonRequest gives the planner the whole open/claimed frontier, every goal
// node, and the real free-slot count so it can propose parallel work.
func (r *activeRun) reasonRequest(board core.Board, freeSlots int) core.ReasonRequest {
	intents := make([]core.Intent, 0, len(board.Intents))
	for _, intent := range board.Intents {
		if intent.State == core.IntentOpen || intent.State == core.IntentClaimed {
			intents = append(intents, intent)
		}
	}
	goals := make([]core.Node, 0, len(board.Nodes))
	for _, node := range board.Nodes {
		if node.Kind == core.NodeGoal {
			goals = append(goals, node)
		}
	}
	claims, candidates, dropped := boundedClaims(board.Claims, r.policy())
	r.recordTruncation("reason", candidates, len(claims), dropped)
	facts := boundedFacts(board.Observations)
	graphCandidates, graphKept, graphDropped := engine.GraphContextCounts(board.Nodes)
	r.recordTruncation("graph:reason", graphCandidates, graphKept, graphDropped)
	// Frontier mode queues work ahead of the free slots. The planner is then
	// allowed to propose even while every slot is busy; the stall predicate
	// still ignores that quiet round, because a saturated board is working.
	canCreate := freeSlots > 0
	proposalLimit := r.policy().Exploration.MaxProposals
	if proposalLimit > 0 {
		canCreate = true
	}
	return core.ReasonRequest{
		Task: r.manifest.Task, Target: r.target,
		Claims: claims, Intents: intents, Facts: facts,
		Goals: goals, FreeSlots: freeSlots, ProposalLimit: proposalLimit, Scope: r.manifest.Scope,
		Objective:       r.objectiveStatus(),
		RecentFailures:  append([]string(nil), r.recentFailures...),
		CanCreateIntent: canCreate, BoardRevision: board.Revision, Policy: r.policy(),
		Nodes: board.Nodes, Edges: board.Edges,
	}
}

func (r *activeRun) exploreRequest(intent core.Intent, sessionID string) core.ExploreRequest {
	board := r.writer.boardSnapshot()
	claims, candidates, dropped := boundedClaims(board.Claims, r.policy())
	r.recordTruncation("explore:"+intent.ID, candidates, len(claims), dropped)
	graphCandidates, graphKept, graphDropped := engine.GraphContextCounts(board.Nodes)
	r.recordTruncation("graph:explore:"+intent.ID, graphCandidates, graphKept, graphDropped)
	return core.ExploreRequest{
		Task: r.manifest.Task, Target: r.target, Intent: intent,
		Claims: claims,
		Budget: core.AttemptBudget{
			MaxToolCalls: r.policy().Exploration.MaxToolCallsPerAttempt,
			MaxWallTime:  r.policy().Exploration.MaxWallTimePerAttempt,
		},
		WorkspaceDir:   r.dirs.SessionDir(sessionID),
		MaxReportBytes: r.policy().Evidence.MaxReportBytes,
		BoardRevision:  board.Revision,
		Nodes:          board.Nodes, Edges: board.Edges,
	}
}

// recordTruncation journals dropped context. Silent truncation made a worker's
// missing evidence indistinguishable from evidence that never existed, so every
// drop is now auditable. It is best-effort: an audit append failure must not
// fail the turn it was describing.
func (r *activeRun) recordTruncation(where string, candidates, kept, dropped int) {
	if dropped <= 0 {
		return
	}
	_, _ = r.writer.append(r.ctx, r.now(), entry{core.RecordContextTruncated, core.ContextTruncatedRecord{
		Context: where, Candidates: candidates, Kept: kept, Dropped: dropped,
	}})
}

func (r *activeRun) reasonStrategy() core.ReasonStrategy {
	if r.spec.ReasonStrategy != nil {
		return r.spec.ReasonStrategy
	}
	return engine.DefaultReasonStrategy()
}

func (r *activeRun) exploreStrategy() core.ExploreStrategy {
	if r.spec.ExploreStrategy != nil {
		return r.spec.ExploreStrategy
	}
	return engine.DefaultExploreStrategy()
}

func (r *activeRun) eventSink(ctx context.Context) engine.EventSink {
	return func(event engine.Event) error {
		if event.Type != core.EventAgent {
			return nil
		}
		var payload core.AgentEventPayload
		if err := json.Unmarshal(event.Data, &payload); err != nil {
			return fmt.Errorf("decode agent event: %w", err)
		}
		// Streaming deltas are presentation detail, not audit facts. Persisting
		// every token/tool delta made a single attempt produce thousands of
		// journal rows and turned the operator timeline into noise. Keep the
		// meaningful lifecycle, tool and retry events only.
		switch payload.NativeType {
		case "message_update", "message_start", "tool_execution_update", "entry_appended":
			return nil
		}
		_, err := r.writer.append(ctx, r.now(), entry{core.RecordAgentEvent, core.AgentEventRecord{
			NativeType: payload.NativeType, Data: payload.Data,
		}})
		if errors.Is(err, ErrRunClosed) || errors.Is(err, core.ErrTerminal) {
			return nil
		}
		if err != nil {
			r.setControlError(err)
		}
		return err
	}
}

func (r *activeRun) setControlError(err error) {
	if err == nil || errors.Is(err, ErrRunClosed) || errors.Is(err, core.ErrTerminal) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	r.errMu.Lock()
	r.controlErr = errors.Join(r.controlErr, err)
	r.errMu.Unlock()
	r.cancel()
}

func (r *activeRun) controlError() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.controlErr
}

func (r *activeRun) cleanupError() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.cleanupErr
}

// setCleanupError records teardown noise without cancelling the Run or changing
// its outcome: the verdict has already been decided by the time teardown runs.
func (r *activeRun) setCleanupError(err error) {
	if err == nil {
		return
	}
	r.errMu.Lock()
	r.cleanupErr = errors.Join(r.cleanupErr, err)
	r.errMu.Unlock()
}

func (r *activeRun) setBudgetError(err error) {
	if err == nil {
		return
	}
	r.errMu.Lock()
	if r.budgetErr == nil {
		r.budgetErr = err
	}
	r.errMu.Unlock()
}

func (r *activeRun) budgetError() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.budgetErr
}

// redactedError keeps the original error in the chain so callers can still use
// errors.Is/errors.As, while Error() never prints a registered secret.
type redactedError struct {
	message string
	err     error
}

func (e *redactedError) Error() string { return e.message }
func (e *redactedError) Unwrap() error { return e.err }

func (r *activeRun) redactError(err error) error {
	if err == nil {
		return nil
	}
	return &redactedError{message: r.writer.redactor.Redact(err.Error()), err: err}
}

func (r *activeRun) setResult(result core.RunResult, err error) {
	r.resultMu.Lock()
	r.result = result
	r.resultErr = err
	r.resultMu.Unlock()
}

func (r *activeRun) resultSnapshot() (core.RunResult, error) {
	r.resultMu.RLock()
	defer r.resultMu.RUnlock()
	return r.result, r.resultErr
}

func budgetBreach(budget core.Budget, used core.Usage) error {
	totalTokens := used.TotalTokens
	if totalTokens == 0 {
		totalTokens = used.InputTokens + used.OutputTokens
	}
	switch {
	case budget.MaxTokens > 0 && totalTokens > budget.MaxTokens:
		return fmt.Errorf("token budget exceeded: %d > %d", totalTokens, budget.MaxTokens)
	case budget.MaxModelCalls > 0 && used.ModelCalls > budget.MaxModelCalls:
		return fmt.Errorf("model call budget exceeded: %d > %d", used.ModelCalls, budget.MaxModelCalls)
	case budget.MaxToolCalls > 0 && used.ToolCalls > budget.MaxToolCalls:
		return fmt.Errorf("tool call budget exceeded: %d > %d", used.ToolCalls, budget.MaxToolCalls)
	case budget.MaxCostUSD > 0 && used.CostUSD > budget.MaxCostUSD:
		return fmt.Errorf("cost budget exceeded: %.4f > %.4f", used.CostUSD, budget.MaxCostUSD)
	}
	return nil
}

func childContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(parent)
	}
	base, timeoutCancel := context.WithTimeout(parent, timeout)
	child, cancel := context.WithCancel(base)
	return child, func() { cancel(); timeoutCancel() }
}

func boundedClaims(claims []core.Claim, policy core.RunPolicy) ([]core.Claim, int, int) {
	// The operator's max_board_items is honoured, not clamped to a constant: a
	// silent ceiling made the configured value meaningless and dropped evidence
	// the operator had explicitly asked to keep. Validation already rejects a
	// non-positive value, so zero only appears in a zero-value policy.
	limit := policy.Context.MaxBoardItems
	if limit <= 0 {
		limit = core.DefaultRunPolicy().Context.MaxBoardItems
	}
	out := make([]core.Claim, 0, limit)
	for _, claim := range claims {
		if claim.Kind == core.ClaimOrigin || claim.Kind == core.ClaimGoal {
			out = append(out, claim)
		}
	}
	for _, claim := range claims {
		if len(out) >= limit {
			break
		}
		if claim.Kind == core.ClaimOrigin || claim.Kind == core.ClaimGoal {
			continue
		}
		out = append(out, claim)
	}
	var used int64
	bounded := out[:0]
	for _, claim := range out {
		claim.Description = truncate(claim.Description, policy.Context.MaxClaimBytes)
		cost := int64(len(claim.Description) + len(claim.ID) + 32)
		if len(bounded) >= 2 && policy.Context.MaxBoardBytes > 0 && used+cost > policy.Context.MaxBoardBytes {
			continue
		}
		used += cost
		bounded = append(bounded, claim)
	}
	// Callers need to know that context was dropped: silent truncation used to
	// hide the fact that a worker never saw some of the trail.
	return bounded, len(out), len(out) - len(bounded)
}

// maxReasonFacts bounds how many observation facts reach the planner. Facts are
// small and evidence-backed, so a fixed ceiling is enough; the point is to keep
// the prompt bounded without letting one chatty observation crowd out the rest.
const maxReasonFacts = 32

// boundedFacts projects observation facts into the planner's context. It keeps
// board order so the same journal always produces the same prompt.
func boundedFacts(observations []core.Observation) []core.Fact {
	out := make([]core.Fact, 0, maxReasonFacts)
	for _, observation := range observations {
		for _, fact := range observation.Facts {
			if len(out) >= maxReasonFacts {
				return out
			}
			fact.Value = truncate(fact.Value, core.MaxFactValueBytes)
			out = append(out, fact)
		}
	}
	return out
}

func truncate(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func buildEnvironment(runID, sessionID string, spec Spec, agent engine.AgentSpec, target core.TargetBinding, workspaceDir, taskDir, skillsDir string, secrets engine.SecretSource) map[string]string {
	env := map[string]string{
		"HARNESS_RUN_ID": runID, "HARNESS_SESSION_ID": sessionID, "HARNESS_TARGET_ID": target.TargetID,
		"HARNESS_WORKSPACE": workspaceDir, "HARNESS_TASK_DIR": taskDir, "HARNESS_SKILLS_DIR": skillsDir,
		"HOME": "/workspace",
	}
	for key, value := range agent.Env {
		env[key] = value
	}
	lookup := func(string) (string, bool) { return "", false }
	if secrets != nil {
		lookup = secrets.LookupEnv
	}
	for _, key := range agent.EnvFrom {
		if value, ok := lookup(key); ok {
			env[key] = value
		}
	}
	for _, key := range spec.SecretEnv {
		if value, ok := lookup(key); ok {
			env[key] = value
		}
	}
	return env
}
