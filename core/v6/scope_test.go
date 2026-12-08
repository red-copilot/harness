package v6

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func testScope(now time.Time) *ScopeManifest {
	notBefore := now.Add(-time.Hour)
	notAfter := now.Add(time.Hour)
	return &ScopeManifest{
		ID:               "scope-1",
		AuthorizationRef: "auth-2026-001",
		Customer:         "example-customer",
		Engagement:       "lab",
		CIDRs:            []string{"10.0.0.0/24"},
		Domains:          []string{"api.example.com", "*.apps.example.com"},
		Ports:            []int{443},
		Exclusions:       []string{"10.0.0.9/32", "*.internal.example.com"},
		NotBefore:        &notBefore,
		NotAfter:         &notAfter,
	}
}

func TestScopeManifestCheckTargetsAndWindow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	scope := testScope(now)
	if err := scope.Validate(); err != nil {
		t.Fatal(err)
	}
	validTargets := []Target{
		{Addresses: []string{"10.0.0.10:443"}},
		{Addresses: []string{"api.example.com:443"}},
		{Addresses: []string{"worker.apps.example.com:443"}},
	}
	for _, target := range validTargets {
		if err := scope.Check(target, now); err != nil {
			t.Fatalf("target %v denied: %v", target.Addresses, err)
		}
	}
	denied := []struct {
		name   string
		target Target
		at     time.Time
		reason string
	}{
		{name: "out of scope", target: Target{Addresses: []string{"192.0.2.1:443"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "excluded address", target: Target{Addresses: []string{"10.0.0.9:443"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "excluded domain", target: Target{Addresses: []string{"api.internal.example.com:443"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "wildcard apex", target: Target{Addresses: []string{"apps.example.com:443"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "wrong port", target: Target{Addresses: []string{"10.0.0.10:8443"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "invalid address", target: Target{Addresses: []string{"https://10.0.0.10"}}, at: now, reason: ScopeReasonTargetDenied},
		{name: "unbound target", target: Target{}, at: now, reason: ScopeReasonTargetDenied},
		{name: "not started", target: Target{Addresses: []string{"10.0.0.10:443"}}, at: now.Add(-2 * time.Hour), reason: ScopeReasonWindowNotStarted},
		{name: "expired", target: Target{Addresses: []string{"10.0.0.10:443"}}, at: now.Add(2 * time.Hour), reason: ScopeReasonWindowExpired},
	}
	for _, test := range denied {
		t.Run(test.name, func(t *testing.T) {
			err := scope.Check(test.target, test.at)
			var denial *ScopeDenial
			if !errors.As(err, &denial) {
				t.Fatalf("error = %v, want ScopeDenial", err)
			}
			if denial.Reason != test.reason {
				t.Fatalf("reason = %q, want %q", denial.Reason, test.reason)
			}
		})
	}
}

func TestScopeManifestPortZeroAllowsAnyPort(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	scope := testScope(now)
	scope.Ports = []int{0}
	if err := scope.Check(Target{Addresses: []string{"10.0.0.10:8443"}}, now); err != nil {
		t.Fatalf("port zero scope denied arbitrary port: %v", err)
	}
}

func TestProjectWithoutScopeCanonicalEncodingAndReplayUnchanged(t *testing.T) {
	chain := newTestChain(t)
	got, err := canonicalJSON(chain.project)
	if err != nil {
		t.Fatal(err)
	}
	oldShape := struct {
		ID           string  `json:"id"`
		OriginFactID string  `json:"origin_fact_id"`
		GoalFactID   string  `json:"goal_fact_id"`
		Pack         PackRef `json:"pack"`
		Target       struct {
			ID          string      `json:"id"`
			Description SealedText  `json:"description"`
			Metadata    *SealedJSON `json:"metadata,omitempty"`
		} `json:"target"`
		Status             ProjectStatus `json:"status"`
		CompletionIntentID string        `json:"completion_intent_id,omitempty"`
		Revision           uint64        `json:"revision"`
		ReopenCount        uint64        `json:"reopen_count"`
		CreatedAt          time.Time     `json:"created_at"`
		UpdatedAt          time.Time     `json:"updated_at"`
	}{}
	oldShape.ID = chain.project.ID
	oldShape.OriginFactID = chain.project.OriginFactID
	oldShape.GoalFactID = chain.project.GoalFactID
	oldShape.Pack = chain.project.Pack
	oldShape.Target.ID = chain.project.Target.ID
	oldShape.Target.Description = chain.project.Target.Description
	oldShape.Target.Metadata = chain.project.Target.Metadata
	oldShape.Status = chain.project.Status
	oldShape.CompletionIntentID = chain.project.CompletionIntentID
	oldShape.Revision = chain.project.Revision
	oldShape.ReopenCount = chain.project.ReopenCount
	oldShape.CreatedAt = chain.project.CreatedAt
	oldShape.UpdatedAt = chain.project.UpdatedAt
	want, err := canonicalJSON(oldShape)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("project canonical encoding changed without scope:\n got %s\nwant %s", got, want)
	}

	var decoded Project
	encoded, err := json.Marshal(chain.project)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`"scope"`)) || bytes.Contains(encoded, []byte(`"addresses"`)) {
		t.Fatalf("legacy project gained optional fields: %s", encoded)
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("legacy project did not validate after round trip: %v", err)
	}
	projection := mustReplay(t, chain.events)
	if projection.Project.Scope != nil {
		t.Fatalf("legacy replay gained scope: %+v", projection.Project.Scope)
	}
}

func TestReplayValidatesProjectScopeTargetBinding(t *testing.T) {
	chain := newTestChain(t)
	scope := testScope(chain.at)
	project := chain.project
	project.Scope = scope
	project.Target.Addresses = []string{"192.0.2.10:443"}
	event := mustEvent(t, project.ID, 1, EventProjectCreated, chain.at, "c-create", "consumer", ProjectCreatedPayload{
		Project: project, OriginFact: chain.facts[project.OriginFactID], GoalFact: chain.facts[project.GoalFactID],
	}, project.Pack.Digest)
	_, err := Replay([]Event{event})
	if err == nil || !strings.Contains(err.Error(), ScopeReasonTargetDenied) {
		t.Fatalf("replay error = %v, want %s", err, ScopeReasonTargetDenied)
	}
}
