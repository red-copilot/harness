package kernel_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
	"github.com/red-copilot/harness/runtime"
)

// artifactStore injects artifact read failures into a real store.
type artifactStore struct {
	engine.V5Store
	mu      sync.Mutex
	opens   int
	openErr error
	tamper  bool
	listErr error
}

func (s *artifactStore) OpenArtifact(ctx context.Context, sha string) (io.ReadCloser, error) {
	s.mu.Lock()
	s.opens++
	tamper, openErr := s.tamper, s.openErr
	s.mu.Unlock()
	if openErr != nil {
		return nil, openErr
	}
	opened, err := s.V5Store.OpenArtifact(ctx, sha)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(opened)
	closeErr := opened.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if tamper {
		data = append(data, []byte("tampered")...)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *artifactStore) ListArtifacts(ctx context.Context, runID string) ([]core.Artifact, error) {
	s.mu.Lock()
	listErr := s.listErr
	s.mu.Unlock()
	if listErr != nil {
		return nil, listErr
	}
	return s.V5Store.ListArtifacts(ctx, runID)
}

func (s *artifactStore) openCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opens
}

type rejectingFinalizer struct {
	engine.V5Store
	err     error
	outcome core.Outcome
	verdict *core.Verdict
}

func (s *rejectingFinalizer) Finalize(_ context.Context, sealed core.SealedFinalization) (core.AppendResult, error) {
	finalization := sealed.Finalization()
	s.outcome, s.verdict = finalization.Outcome, finalization.Verdict
	return core.AppendResult{}, s.err
}

// The test owns the underlying store so it can inspect it after Run.Wait.
func (s *rejectingFinalizer) Close() error { return nil }

func TestKernelGraphFinalizationFailureDoesNotReturnVerdict(t *testing.T) {
	for _, factory := range storeFactories() {
		t.Run(factory.name, func(t *testing.T) {
			ctx := context.Background()
			injected := errors.New("finalization was not committed")
			store := &rejectingFinalizer{V5Store: factory.open(t), err: injected}
			result, err := runGraphSpec(t, store, nil)
			if !errors.Is(err, injected) {
				t.Fatalf("wait error = %v, want %v", err, injected)
			}
			if store.outcome != core.OutcomeSucceeded || store.verdict == nil || !store.verdict.Success {
				t.Fatalf("finalization never attempted to commit a successful verdict: %s %+v", store.outcome, store.verdict)
			}
			restored, err := store.Replay(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if restored.State.Phase != core.PhaseVerifying || restored.State.Outcome != "" || restored.State.FinishedAt != nil {
				t.Fatalf("replayed state = %+v, want unfinalized run", restored.State)
			}
			if verdict, err := store.Verdict(ctx, result.RunID); err != nil || verdict != nil {
				t.Fatalf("stored verdict = %+v, err = %v, want no verdict", verdict, err)
			}
			if result.Phase != restored.State.Phase || result.Outcome != restored.State.Outcome || result.FinishedAt != nil || result.Verdict != nil {
				t.Fatalf("result = %s/%s, finished = %v, verdict = %+v, want unfinalized snapshot", result.Phase, result.Outcome, result.FinishedAt, result.Verdict)
			}
		})
	}
}

// runGraphSpec drives a proven-graph Run through the real lifecycle so the
// success path, verifier and artifact re-hash are all exercised.
func runGraphSpec(t *testing.T, store engine.V5Store, verifier engine.Verifier) (core.RunResult, error) {
	t.Helper()
	runner, err := kernel.New(kernel.Config{
		Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(),
		CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
	}}
	spec := kernelSpec(t, &proveGoalReason{}, testExplore{}, executorRuntime, 1)
	spec.Verifier = verifier
	if verifier == nil {
		spec.VerifierDigest = ""
	} else {
		spec.VerifierDigest = "test-verifier-digest"
	}
	run, err := runner.Start(context.Background(), spec)
	if err != nil {
		_ = runner.Close(context.Background())
		t.Fatal(err)
	}
	result, waitErr := run.Wait(context.Background())
	if closeErr := runner.Close(context.Background()); closeErr != nil && waitErr == nil {
		t.Fatal(closeErr)
	}
	return result, waitErr
}

func TestKernelGraphSuccessRehashesProofArtifacts(t *testing.T) {
	store := &artifactStore{V5Store: storeFactories()[0].open(t)}
	result, err := runGraphSpec(t, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s error=%s", result.Outcome, result.Error)
	}
	if result.Verdict == nil || result.Verdict.Authority != core.VerdictAuthorityGraph || !result.Verdict.Success {
		t.Fatalf("verdict = %+v", result.Verdict)
	}
	if store.openCount() == 0 {
		t.Fatal("graph success did not reopen any proof artifact")
	}
}

func TestKernelGraphSuccessFailsClosedOnTamperedArtifact(t *testing.T) {
	store := &artifactStore{V5Store: storeFactories()[0].open(t), tamper: true}
	result, err := runGraphSpec(t, store, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "hash") {
		t.Fatalf("err = %v, want a proof-artifact hash failure", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
	if result.Verdict != nil && result.Verdict.Success {
		t.Fatalf("failed run carried a successful verdict: %+v", result.Verdict)
	}
}

func TestKernelGraphSuccessFailsClosedOnArtifactOpenError(t *testing.T) {
	injected := errors.New("artifact blob disappeared")
	store := &artifactStore{V5Store: storeFactories()[0].open(t), openErr: injected}
	result, err := runGraphSpec(t, store, nil)
	if err == nil || !errors.Is(err, injected) {
		t.Fatalf("err = %v, want injected artifact error", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
}

func TestKernelGraphOptionalVerifierErrorFailsClosed(t *testing.T) {
	injected := errors.New("verifier crashed")
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{}, injected
	}}
	result, err := runGraphSpec(t, storeFactories()[0].open(t), verifier)
	if err == nil || !errors.Is(err, injected) {
		t.Fatalf("err = %v, want the verifier error", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
}

func TestKernelGraphOptionalVerifierPanicFailsClosed(t *testing.T) {
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		panic("verifier exploded")
	}}
	result, err := runGraphSpec(t, storeFactories()[0].open(t), verifier)
	if err == nil || !strings.Contains(err.Error(), "panic: verifier exploded") {
		t.Fatalf("err = %v, want a verifier panic", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
}

func TestKernelGraphOptionalVerifierDeadlineIsTimedOut(t *testing.T) {
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{}, context.DeadlineExceeded
	}}
	result, err := runGraphSpec(t, storeFactories()[0].open(t), verifier)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if result.Outcome != core.OutcomeTimedOut {
		t.Fatalf("outcome = %s, want timed_out", result.Outcome)
	}
}

func TestKernelGraphOptionalVerifierRejectionFailsClosed(t *testing.T) {
	verifier := &testVerifier{fn: func(context.Context, core.VerifyRequest) (core.Verdict, error) {
		return core.Verdict{Success: false, Message: "graph proof does not reproduce"}, nil
	}}
	result, err := runGraphSpec(t, storeFactories()[0].open(t), verifier)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
	if result.Verdict == nil || result.Verdict.Success || result.Verdict.Authority != core.VerdictAuthorityVerifier {
		t.Fatalf("verdict = %+v, want a failed verifier verdict", result.Verdict)
	}
}

func TestKernelGraphOptionalVerifierIsJournaled(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner, err := kernel.New(kernel.Config{
		Store: store, Clock: &testClock{}, IDs: &testIDs{}, Secrets: testSecrets{},
		Workspace: runtime.OSWorkspace{}, WorkspaceRoot: t.TempDir(),
		CloseTimeout: 2 * time.Second, FinalizeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	executorRuntime := &fakeRuntime{new: func(req engine.RuntimeRequest) engine.AgentSession {
		return writeSession(req.WorkspaceDir, `{}`, map[string]string{"evidence.txt": "no signal"})
	}}
	spec := kernelSpec(t, &proveGoalReason{}, testExplore{}, executorRuntime, 1)
	spec.Verifier = &testVerifier{}
	run, err := runner.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	result, err := run.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeSucceeded {
		t.Fatalf("outcome = %s error=%s", result.Outcome, result.Error)
	}
	events, err := store.Events(context.Background(), result.RunID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if closeErr := runner.Close(context.Background()); closeErr != nil {
		t.Fatal(closeErr)
	}
	started, completed := 0, 0
	for _, event := range events {
		switch event.Type {
		case core.RecordVerifierStarted:
			started++
		case core.RecordVerifierCompleted:
			completed++
		}
	}
	if started != 1 {
		t.Fatalf("verifier.started records = %d, want 1", started)
	}
	if completed != 2 {
		t.Fatalf("verifier.completed records = %d, want graph + verifier", completed)
	}
}

func TestKernelGraphOptionalVerifierListArtifactsFailureFailsClosed(t *testing.T) {
	injected := errors.New("artifact listing failed")
	store := &artifactStore{V5Store: storeFactories()[0].open(t), listErr: injected}
	result, err := runGraphSpec(t, store, &testVerifier{})
	if err == nil || !errors.Is(err, injected) {
		t.Fatalf("err = %v, want injected listing error", err)
	}
	if result.Outcome != core.OutcomeFailed {
		t.Fatalf("outcome = %s, want failed", result.Outcome)
	}
}
