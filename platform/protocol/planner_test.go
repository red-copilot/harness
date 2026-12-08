package protocol

import (
	"strings"
	"testing"

	domain "github.com/red-copilot/harness/core/v6"
)

// TestPlannerRoleIsProposeOnly pins role isolation: a planner is an untrusted
// proposer and nothing else. Every other mutating command must be refused, so an
// injected proposal cannot reach execution authority.
func TestPlannerRoleIsProposeOnly(t *testing.T) {
	if !RolePlanner.Valid() {
		t.Fatal("planner role is not valid")
	}
	if !Allows(RolePlanner, CommandIntentPropose) {
		t.Fatal("planner cannot propose")
	}
	for _, command := range CommandTypes() {
		if command == CommandIntentPropose {
			continue
		}
		if Allows(RolePlanner, command) {
			t.Fatalf("planner unexpectedly allowed %s", command)
		}
	}
	if Allows(RoleWorker, CommandIntentPropose) {
		t.Fatal("worker can propose")
	}
	if Allows(RoleConsumer, CommandIntentPropose) {
		t.Fatal("consumer can propose")
	}
	// Admin stays a superset role: it already authors directions through
	// intents.create, so the narrower propose route is allowed but adds nothing.
	if !Allows(RoleAdmin, CommandIntentPropose) {
		t.Fatal("admin cannot propose")
	}
}

func TestIntentProposeRequestValidation(t *testing.T) {
	meta := func() CommandMetadata { return CommandMetadata{CommandID: "c-propose"} }
	valid := func() IntentProposeRequest {
		return IntentProposeRequest{
			CommandMetadata: meta(),
			From:            []string{"f-1"},
			Kind:            domain.IntentExplore,
			Action:          "scan",
		}
	}
	if err := valid().Validate(); err != nil {
		t.Fatalf("valid proposal rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*IntentProposeRequest)
		want   string
	}{
		{"no source", func(r *IntentProposeRequest) { r.From = nil }, "intent.from is required"},
		{"complete kind", func(r *IntentProposeRequest) { r.Kind = domain.IntentComplete }, "explore or reason"},
		{"bootstrap kind", func(r *IntentProposeRequest) { r.Kind = domain.IntentBootstrap }, "explore or reason"},
		{"negative priority", func(r *IntentProposeRequest) { v := -1; r.Priority = &v }, "non-negative"},
		{"priority over cap", func(r *IntentProposeRequest) { v := domain.MaxPlannerPriority + 1; r.Priority = &v }, "exceeds planner cap"},
		{"duplicate source", func(r *IntentProposeRequest) { r.From = []string{"f-1", "f-1"} }, "duplicated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := valid()
			tc.mutate(&request)
			err := request.Validate()
			if err == nil {
				t.Fatal("proposal accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}

	atCap := valid()
	capValue := domain.MaxPlannerPriority
	atCap.Priority = &capValue
	if err := atCap.Validate(); err != nil {
		t.Fatalf("proposal at cap rejected: %v", err)
	}
}

// TestAbandonIsAPolicyCommand pins that abandoning an open Intent is an admin
// decision, not an execution action: workers own leases, administrators own
// direction.
func TestAbandonIsAPolicyCommand(t *testing.T) {
	if !Allows(RoleAdmin, CommandIntentAbandon) {
		t.Fatal("admin cannot abandon an open intent")
	}
	for _, role := range []Role{RoleWorker, RoleConsumer, RoleRead, RolePlanner} {
		if Allows(role, CommandIntentAbandon) {
			t.Fatalf("%s can abandon an intent", role)
		}
	}
	request := IntentAbandonRequest{
		CommandMetadata: CommandMetadata{CommandID: "c-abandon"},
		IntentID:        "i-1",
		Reason:          "premise refuted",
	}
	if err := request.Validate(); err != nil {
		t.Fatalf("valid abandon rejected: %v", err)
	}
	request.Reason = ""
	if err := request.Validate(); err == nil {
		t.Fatal("abandon without reason accepted")
	}
}
