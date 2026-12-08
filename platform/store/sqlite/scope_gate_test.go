package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func scopedCreateRequest(commandID string, addresses []string, scope *domain.ScopeManifest) protocol.ProjectCreateRequest {
	return protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		Origin:          protocol.Origin{Description: "start"},
		Goal:            protocol.Goal{Description: "finish"},
		Target:          protocol.Target{ID: "target-scoped", Description: "authorized lab", Addresses: addresses},
		Scope:           scope,
		Pack:            protocol.Pack{ID: "synthetic", Version: "1"},
	}
}

func scopeForTest(now time.Time) *domain.ScopeManifest {
	notBefore := now.Add(-time.Hour)
	notAfter := now.Add(time.Hour)
	return &domain.ScopeManifest{
		ID:               "scope-1",
		AuthorizationRef: "authorization-2026-001",
		Customer:         "customer-a",
		Engagement:       "engagement-a",
		CIDRs:            []string{"10.10.0.0/24"},
		Domains:          []string{"api.example.com", "*.apps.example.com"},
		Ports:            []int{443},
		Exclusions:       []string{"10.10.0.9/32", "*.internal.example.com"},
		NotBefore:        &notBefore,
		NotAfter:         &notAfter,
	}
}

func createScopedProject(t *testing.T, store *Store, clock *n2Clock, commandID string, addresses []string, scope *domain.ScopeManifest) (string, error) {
	t.Helper()
	request := scopedCreateRequest(commandID, addresses, scope)
	result, err := store.Execute(n2Context("admin", protocol.RoleAdmin), n2Envelope(t, protocol.CommandProjectCreate, "", commandID, request))
	return result.ProjectID, err
}

func assertProtocolReason(t *testing.T, err error, code protocol.ErrorCode, reason string) {
	t.Helper()
	protocolErr, ok := protocol.AsError(err)
	if !ok {
		t.Fatalf("error = %v, want protocol error", err)
	}
	if protocolErr.Code != code {
		t.Fatalf("error code = %s, want %s (%v)", protocolErr.Code, code, err)
	}
	if protocolErr.Message != reason {
		t.Fatalf("error message = %q, want %q", protocolErr.Message, reason)
	}
}

func TestCreateProjectBindsScopeAndProjection(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID, err := createScopedProject(t, store, clock, "c-scope-create", []string{"10.10.0.10:443", "worker.apps.example.com:443"}, scopeForTest(clock.Now()))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Project.Scope == nil {
		t.Fatal("projection lost scope")
	}
	if projection.Project.Scope.AuthorizationRef != "authorization-2026-001" {
		t.Fatalf("authorization ref = %q", projection.Project.Scope.AuthorizationRef)
	}
	if len(projection.Project.Target.Addresses) != 2 {
		t.Fatalf("target addresses = %v", projection.Project.Target.Addresses)
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatalf("scope projection did not verify against replay: %v", err)
	}

	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-scope-intent")
	n2Claim(t, store, projectID, intentID, "c-scope-claim", "worker-1", 30)
	intent := n2IntentByID(t, store, projectID, intentID)
	if intent.State != domain.IntentClaimed {
		t.Fatalf("in-scope claim state = %s, want claimed", intent.State)
	}
}

func TestCreateProjectScopeRequiresAuthorizationReference(t *testing.T) {
	for _, authorizationRef := range []string{"", "   "} {
		t.Run("ref="+strings.ReplaceAll(authorizationRef, " ", "space"), func(t *testing.T) {
			clock := newN2Clock()
			store, _, _ := openN2Store(t, clock)
			scope := scopeForTest(clock.Now())
			scope.AuthorizationRef = authorizationRef
			_, err := createScopedProject(t, store, clock, "c-scope-no-auth", []string{"10.10.0.10:443"}, scope)
			assertProtocolReason(t, err, protocol.ErrorInvalidArgument, domain.ScopeReasonAuthorizationRequired)
			projects, listErr := store.ListProjects(context.Background(), 100)
			if listErr != nil {
				t.Fatal(listErr)
			}
			if len(projects) != 0 {
				t.Fatalf("rejected create persisted projects: %+v", projects)
			}
		})
	}
}

func TestCreateProjectRejectsScopeTargetDenied(t *testing.T) {
	tests := []struct {
		name      string
		addresses []string
		mutate    func(*domain.ScopeManifest)
	}{
		{name: "out of scope address", addresses: []string{"192.0.2.10:443"}},
		{name: "excluded address", addresses: []string{"10.10.0.9:443"}},
		{name: "excluded domain", addresses: []string{"api.internal.example.com:443"}},
		{name: "unbound address", addresses: nil},
		{name: "disallowed port", addresses: []string{"10.10.0.10:8443"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clock := newN2Clock()
			store, _, _ := openN2Store(t, clock)
			scope := scopeForTest(clock.Now())
			if test.mutate != nil {
				test.mutate(scope)
			}
			_, err := createScopedProject(t, store, clock, "c-scope-denied", test.addresses, scope)
			assertProtocolReason(t, err, protocol.ErrorInvalidArgument, domain.ScopeReasonTargetDenied)
			projects, listErr := store.ListProjects(context.Background(), 100)
			if listErr != nil {
				t.Fatal(listErr)
			}
			if len(projects) != 0 {
				t.Fatalf("rejected create persisted projects: %+v", projects)
			}
		})
	}
}

func TestClaimRejectsExpiredAndNotStartedScopeWithoutMutation(t *testing.T) {
	tests := []struct {
		name   string
		adjust func(*domain.ScopeManifest, time.Time)
		reason string
	}{
		{
			name: "expired",
			adjust: func(scope *domain.ScopeManifest, now time.Time) {
				notAfter := now.Add(time.Minute)
				scope.NotAfter = &notAfter
			},
			reason: domain.ScopeReasonWindowExpired,
		},
		{
			name: "not started",
			adjust: func(scope *domain.ScopeManifest, now time.Time) {
				notBefore := now.Add(30 * time.Minute)
				scope.NotBefore = &notBefore
			},
			reason: domain.ScopeReasonWindowNotStarted,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clock := newN2Clock()
			store, _, _ := openN2Store(t, clock)
			scope := scopeForTest(clock.Now())
			test.adjust(scope, clock.Now())
			projectID, err := createScopedProject(t, store, clock, "c-scope-window-create", []string{"10.10.0.10:443"}, scope)
			if err != nil {
				t.Fatal(err)
			}
			projection, err := store.Projection(context.Background(), projectID)
			if err != nil {
				t.Fatal(err)
			}
			intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-scope-window-intent")
			before, err := store.Projection(context.Background(), projectID)
			if err != nil {
				t.Fatal(err)
			}
			clock.Advance(2 * time.Minute)

			request := protocol.IntentClaimRequest{
				CommandMetadata: protocol.CommandMetadata{CommandID: "c-scope-window-claim"},
				IntentID:        intentID, WorkerID: "worker-1", TTLSeconds: 30,
			}
			_, err = store.Execute(n2Context("worker-1", protocol.RoleWorker), n2Envelope(t, protocol.CommandIntentClaim, projectID, "c-scope-window-claim", request))
			assertProtocolReason(t, err, protocol.ErrorForbidden, test.reason)

			after, err := store.Projection(context.Background(), projectID)
			if err != nil {
				t.Fatal(err)
			}
			if after.HeadSeq != before.HeadSeq {
				t.Fatalf("rejected claim advanced head from %d to %d", before.HeadSeq, after.HeadSeq)
			}
			intent := after.Intents[intentID]
			if intent.State != domain.IntentOpen || intent.ClaimedBy != "" || intent.LeaseToken != "" || intent.Fence != 0 {
				t.Fatalf("rejected claim mutated intent: %+v", intent)
			}
			if err := store.Verify(context.Background(), projectID); err != nil {
				t.Fatalf("rejected claim damaged projection: %v", err)
			}
		})
	}
}

func TestProjectWithoutScopeKeepsLegacyClaimBehavior(t *testing.T) {
	clock := newN2Clock()
	store, _, _ := openN2Store(t, clock)
	projectID, err := createScopedProject(t, store, clock, "c-no-scope-create", []string{"192.0.2.10:8443"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Project.Scope != nil {
		t.Fatalf("legacy project gained scope: %+v", projection.Project.Scope)
	}
	intentID := n2CreateIntent(t, store, projectID, projection.Project.OriginFactID, "c-no-scope-intent")
	n2Claim(t, store, projectID, intentID, "c-no-scope-claim", "worker-1", 30)
	if intent := n2IntentByID(t, store, projectID, intentID); intent.State != domain.IntentClaimed {
		t.Fatalf("legacy claim state = %s, want claimed", intent.State)
	}
}
