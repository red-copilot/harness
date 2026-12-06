package conformance

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestRequiredSuiteCoversProtocolConsistencyChecks(t *testing.T) {
	requirements := Requirements()
	if len(requirements) != 8 {
		t.Fatalf("requirements = %d, want 8", len(requirements))
	}
	seen := make(map[CheckID]struct{}, len(requirements))
	for _, requirement := range requirements {
		if requirement.ID == "" || requirement.Description == "" {
			t.Fatalf("incomplete requirement: %+v", requirement)
		}
		if _, ok := seen[requirement.ID]; ok {
			t.Fatalf("duplicate requirement %q", requirement.ID)
		}
		seen[requirement.ID] = struct{}{}
	}
	if missing := MissingCaseIDs(nil); len(missing) != len(requirements) {
		t.Fatalf("missing cases = %v", missing)
	}
}

func TestValidateSuiteRejectsIncompleteCases(t *testing.T) {
	if err := ValidateSuite(nil); err == nil {
		t.Fatal("empty suite accepted")
	}
	cases := make([]Case, 0, len(Requirements()))
	for _, requirement := range Requirements() {
		cases = append(cases, Case{
			ID: requirement.ID, Description: requirement.Description,
			Run: func(context.Context, Backend) error { return nil },
		})
	}
	if err := ValidateSuite(cases); err != nil {
		t.Fatalf("complete suite rejected: %v", err)
	}
	cases[0].Run = nil
	if err := ValidateSuite(cases); err == nil {
		t.Fatal("unimplemented case accepted")
	}
}

func TestCheckReplayProjection(t *testing.T) {
	chain := testProjection(t)
	backend := &fakeBackend{events: testEvents(t), projection: chain}
	if err := CheckReplayProjection(context.Background(), backend, chain.Project.ID); err != nil {
		t.Fatal(err)
	}
	backend.projection.Hints["foreign"] = domain.Hint{}
	if err := CheckReplayProjection(context.Background(), backend, chain.Project.ID); err == nil {
		t.Fatal("projection mismatch accepted")
	}
}

func TestCheckReplayProjectionRejectsBadBackend(t *testing.T) {
	if err := CheckReplayProjection(context.Background(), nil, "p-1"); err == nil {
		t.Fatal("nil backend accepted")
	}
	backend := &fakeBackend{verifyErr: errors.New("bad chain")}
	if err := CheckReplayProjection(context.Background(), backend, "p-1"); err == nil {
		t.Fatal("verify failure accepted")
	}
}

type fakeBackend struct {
	events     []domain.Event
	projection domain.Projection
	verifyErr  error
}

func (f *fakeBackend) Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error) {
	return protocol.WriteResult{}, errors.New("not implemented")
}

func (f *fakeBackend) Projection(context.Context, string) (domain.Projection, error) {
	return f.projection, nil
}

func (f *fakeBackend) Events(context.Context, string, uint64) ([]domain.Event, error) {
	return f.events, nil
}

func (f *fakeBackend) Verify(context.Context, string) error { return f.verifyErr }

func testEvents(t *testing.T) []domain.Event {
	t.Helper()
	redactor := domain.NewRedactor()
	pack, err := domain.NewPackRef("pentest", "1")
	if err != nil {
		t.Fatal(err)
	}
	at := int64(1_800_000_000)
	origin := domain.Fact{ID: "f-origin", ProjectID: "p-1", Kind: domain.FactOrigin, Description: domain.SealText(redactor, "origin"), AssertedBy: "consumer"}
	goal := domain.Fact{ID: "f-goal", ProjectID: "p-1", Kind: domain.FactGoal, Description: domain.SealText(redactor, "goal"), AssertedBy: "consumer"}
	origin.CreatedAt = timeUnix(at)
	goal.CreatedAt = origin.CreatedAt
	project := domain.Project{
		ID: "p-1", OriginFactID: origin.ID, GoalFactID: goal.ID, Pack: pack,
		Target: domain.Target{ID: "target", Description: domain.SealText(redactor, "authorized")},
		Status: domain.ProjectActive, Revision: 1, CreatedAt: origin.CreatedAt, UpdatedAt: origin.CreatedAt,
	}
	event, err := domain.NewEvent("p-1", 1, domain.EventProjectCreated, origin.CreatedAt, "c-1", "consumer", domain.ProjectCreatedPayload{
		Project: project, OriginFact: origin, GoalFact: goal,
	}, pack.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return []domain.Event{event}
}

func testProjection(t *testing.T) domain.Projection {
	t.Helper()
	projection, err := domain.Replay(testEvents(t))
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

func timeUnix(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }
