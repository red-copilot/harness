package protocol

import "testing"

func TestProjectStagnateCommandIsAdminOnlyAndDecodes(t *testing.T) {
	if !Allows(RoleAdmin, CommandProjectStagnate) {
		t.Fatal("admin cannot stagnate a project")
	}
	if Allows(RoleWorker, CommandProjectStagnate) || Allows(RoleConsumer, CommandProjectStagnate) {
		t.Fatal("worker or consumer can stagnate a project")
	}
	envelope := CommandEnvelope{
		Type:      CommandProjectStagnate,
		CommandID: "c-stagnate",
		ProjectID: "p-1",
		Body:      []byte(`{"command_id":"c-stagnate","from":["f-1"],"action":"reason","reason":"no progress"}`),
	}
	decoded, err := envelope.DecodeBody()
	if err != nil {
		t.Fatal(err)
	}
	request, ok := decoded.(*ProjectStagnateRequest)
	if !ok {
		t.Fatalf("decoded type = %T", decoded)
	}
	if request.Action != "reason" || len(request.From) != 1 {
		t.Fatalf("decoded request = %+v", request)
	}
}
