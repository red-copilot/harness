package kernel_test

import (
	"context"
	"sync"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
	"github.com/red-copilot/harness/engine/kernel"
)

// scopeReason proposes one fixed set of Intents on its first turn and then asks
// for verification, so a scope test exercises exactly one planning round.
type scopeReason struct {
	mu      sync.Mutex
	propose []core.IntentProposal
	calls   int
}

func (s *scopeReason) Prompt(core.ReasonRequest) (string, error) { return "reason", nil }

func (s *scopeReason) Parse(req core.ReasonRequest, _ core.TurnResult) (core.ReasonReport, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	if call > 1 {
		return core.ReasonReport{BoardRevision: req.BoardRevision, GoalCandidate: &core.GoalCandidate{
			From: []string{"origin"}, Description: "no further direction",
		}}, nil
	}
	return core.ReasonReport{BoardRevision: req.BoardRevision, Intents: s.propose}, nil
}

func mclScope(t *testing.T, classes ...core.IntentClass) *core.ScopeManifest {
	t.Helper()
	if len(classes) == 0 {
		classes = []core.IntentClass{core.IntentClassInfo}
	}
	scope := &core.ScopeManifest{
		ID: "scope-mcl", AuthorizationRef: "LAB-MCL",
		CIDRs: []string{"127.0.0.1/32"}, Ports: []int{8080},
		AllowedClasses: classes,
	}
	if err := scope.Validate(); err != nil {
		t.Fatalf("scope fixture: %v", err)
	}
	return scope
}

// mclSpec is a gated Run whose bound target is inside its scope.
func mclSpec(reason core.ReasonStrategy, verifier engine.Verifier, scope *core.ScopeManifest) kernel.Spec {
	spec := testSpec(reason, verifier)
	spec.Target = core.TargetSpec{ID: "target-1", Addresses: []string{"127.0.0.1:8080"}, Isolation: core.IsolationCallerManaged}
	spec.Scope = scope
	spec.Policy.Exploration.StagnationRounds = 1
	return spec
}

func eventsOf(t *testing.T, store engine.V5Store, runID string, typ core.RecordType) []core.Record {
	t.Helper()
	records, err := store.Events(context.Background(), runID, 0)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var out []core.Record
	for _, record := range records {
		if record.Type == typ {
			out = append(out, record)
		}
	}
	return out
}

// TestScopeGateRefusesOutOfScopeIntent is MCL-01: a direction outside the
// envelope is recorded as a denial and never reaches an Executor.
func TestScopeGateRefusesOutOfScopeIntent(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	reason := &scopeReason{propose: []core.IntentProposal{{
		From: []string{"origin"}, Description: "ssh into 10.0.0.5",
		Class: core.IntentClassInfo, Target: "10.0.0.5:22",
	}}}
	result, err := runner.Run(context.Background(), mclSpec(reason, &testVerifier{}, mclScope(t)))
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != core.OutcomeStagnated {
		t.Fatalf("outcome = %s, want stagnated", result.Outcome)
	}
	if started := eventsOf(t, store, result.RunID, core.RecordAttemptStarted); len(started) != 0 {
		t.Fatalf("attempt.started = %d, want 0", len(started))
	}
	if proposed := eventsOf(t, store, result.RunID, core.RecordIntentProposed); len(proposed) != 0 {
		t.Fatalf("intent.proposed = %d, want 0", len(proposed))
	}
	denials := eventsOf(t, store, result.RunID, core.RecordIntentDenied)
	if len(denials) != 1 {
		t.Fatalf("intent.denied = %d, want 1", len(denials))
	}
	payload, err := core.DecodeRecord(denials[0])
	if err != nil {
		t.Fatal(err)
	}
	denied, ok := payload.(core.IntentDeniedRecord)
	if !ok {
		t.Fatalf("denial payload = %T", payload)
	}
	if denied.Reason != core.ScopeReasonOutOfScope {
		t.Fatalf("denial reason = %q, want %q", denied.Reason, core.ScopeReasonOutOfScope)
	}
	if denied.ScopeDigest == "" {
		t.Fatal("denial does not cite the scope digest")
	}
	if denied.Target != "10.0.0.5:22" || denied.Class != core.IntentClassInfo {
		t.Fatalf("denial lost the refused proposal: %+v", denied)
	}
	if len(result.Intents) != 0 {
		t.Fatalf("board carries %d intents, want 0", len(result.Intents))
	}
}

// TestScopeGateRefusesDisallowedClass is MCL-02.
func TestScopeGateRefusesDisallowedClass(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	reason := &scopeReason{propose: []core.IntentProposal{{
		From: []string{"origin"}, Description: "exploit the login form",
		Class: core.IntentClassExploit, Target: "http://127.0.0.1:8080/login",
	}}}
	result, err := runner.Run(context.Background(), mclSpec(reason, &testVerifier{}, mclScope(t, core.IntentClassInfo)))
	if err != nil {
		t.Fatal(err)
	}
	denials := eventsOf(t, store, result.RunID, core.RecordIntentDenied)
	if len(denials) != 1 {
		t.Fatalf("intent.denied = %d, want 1", len(denials))
	}
	payload, err := core.DecodeRecord(denials[0])
	if err != nil {
		t.Fatal(err)
	}
	if denied := payload.(core.IntentDeniedRecord); denied.Reason != core.ScopeReasonClassNotAllowed {
		t.Fatalf("denial reason = %q, want %q", denied.Reason, core.ScopeReasonClassNotAllowed)
	}
	if started := eventsOf(t, store, result.RunID, core.RecordAttemptStarted); len(started) != 0 {
		t.Fatalf("attempt.started = %d, want 0", len(started))
	}
}

// TestScopeGateAdmitsInScopeIntent is the positive control: an allowed
// direction still runs, and the class survives onto the board.
func TestScopeGateAdmitsInScopeIntent(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	reason := &scopeReason{propose: []core.IntentProposal{{
		From: []string{"origin"}, Description: "probe the login form",
		Class: core.IntentClassInfo, Target: "http://127.0.0.1:8080/login",
	}}}
	result, err := runner.Run(context.Background(), mclSpec(reason, &testVerifier{}, mclScope(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsOf(t, store, result.RunID, core.RecordIntentDenied)) != 0 {
		t.Fatal("an in-scope intent was denied")
	}
	if len(result.Intents) != 1 {
		t.Fatalf("board intents = %d, want 1", len(result.Intents))
	}
	if result.Intents[0].Class != core.IntentClassInfo {
		t.Fatalf("intent class = %q, want info", result.Intents[0].Class)
	}
	if result.Intents[0].Target != "http://127.0.0.1:8080/login" {
		t.Fatalf("intent target = %q", result.Intents[0].Target)
	}
	if started := eventsOf(t, store, result.RunID, core.RecordAttemptStarted); len(started) != 1 {
		t.Fatalf("attempt.started = %d, want 1", len(started))
	}
}

// TestScopeGateDeniesRunWhoseTargetIsOutOfScope proves the creation-time check:
// a Run may not be created against a target the envelope does not cover.
func TestScopeGateDeniesRunWhoseTargetIsOutOfScope(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	spec.Scope = mclScope(t)
	spec.Target = core.TargetSpec{ID: "target-1", Addresses: []string{"10.0.0.5:22"}, Isolation: core.IsolationCallerManaged}
	if _, err := runner.Run(context.Background(), spec); err == nil {
		t.Fatal("run created against an out-of-scope target")
	}
}

// TestScopeGateRequiresManifestWhenPolicySaysSo keeps "required" honest: a
// policy that demands an envelope must not run without one.
func TestScopeGateRequiresManifestWhenPolicySaysSo(t *testing.T) {
	store := storeFactories()[0].open(t)
	runner := newRunner(t, store)
	spec := testSpec(&scriptedReason{}, &testVerifier{})
	spec.Policy.Scope = &core.ScopePolicy{Required: true}
	if _, err := runner.Run(context.Background(), spec); err == nil {
		t.Fatal("run created without the required scope manifest")
	}
}
