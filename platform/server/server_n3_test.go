package server

import (
	"context"
	"net/http"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
	packdomain "github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestHTTPProjectStagnateRequiresAdmin(t *testing.T) {
	fixture := newServerFixture(t)
	projectID := fixture.createProject(t)
	projection, err := fixture.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.ProjectStagnateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "stagnate-1"},
		From:            []string{projection.Project.OriginFactID, projection.Project.GoalFactID},
		Action:          packdomain.ActionReason,
		Reason:          "no progress",
	}
	recorder := fixture.command(t, workerToken, serverEnvelope(t, protocol.CommandProjectStagnate, projectID, "stagnate-worker", request))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("worker stagnate status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	request.CommandMetadata.CommandID = "stagnate-worker"
	recorder = fixture.command(t, adminToken, serverEnvelope(t, protocol.CommandProjectStagnate, projectID, "stagnate-worker", request))
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin stagnate status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	after, err := fixture.store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, intent := range after.Intents {
		if intent.Kind == domain.IntentReason && intent.State == domain.IntentOpen {
			found = true
		}
	}
	if !found {
		t.Fatal("stagnation reason intent not projected")
	}
}
