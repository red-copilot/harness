package protocol

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
)

func TestVocabularyIsCompleteAndUnique(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema version = %d, want 1", SchemaVersion)
	}
	if got := len(CommandTypes()); got != 20 {
		t.Fatalf("command count = %d, want 20", got)
	}
	if got := len(EventTypes()); got != 15 {
		t.Fatalf("event count = %d, want 15", got)
	}
	if got := len(ErrorCodes()); got != 9 {
		t.Fatalf("error count = %d, want 9", got)
	}
	assertUnique(t, CommandTypes())
	assertUnique(t, EventTypes())
	assertUnique(t, ErrorCodes())
	for _, command := range CommandTypes() {
		if !command.Valid() {
			t.Fatalf("command %q not valid", command)
		}
	}
	for _, event := range EventTypes() {
		if !event.Valid() {
			t.Fatalf("event %q not valid", event)
		}
	}
	for _, code := range ErrorCodes() {
		if !code.Valid() {
			t.Fatalf("error %q not valid", code)
		}
	}
}

func TestRoleMatrixSeparatesWorkerAndConsumer(t *testing.T) {
	if Allows(RoleWorker, CommandProjectComplete) {
		t.Fatal("worker may complete a project")
	}
	if Allows(RoleConsumer, CommandIntentClaim) {
		t.Fatal("consumer may claim an intent")
	}
	if Allows(RoleRead, CommandFactCreate) {
		t.Fatal("read role may write a fact")
	}
	if !Allows(RoleWorker, CommandIntentHeartbeat) {
		t.Fatal("worker cannot heartbeat")
	}
	if !Allows(RoleConsumer, CommandProjectReopen) {
		t.Fatal("consumer cannot reopen")
	}
	if !Allows(RoleAdmin, CommandProjectStop) {
		t.Fatal("admin cannot stop")
	}
	if Allows(RoleAdmin, CommandIntentClaim) {
		t.Fatal("admin is an implicit worker")
	}
}

func TestCommandEnvelopeDecodeAndValidation(t *testing.T) {
	body := []byte(`{"command_id":"c-1","from":["f-1"],"kind":"explore","action":"scan","payload":{"target":"host"}}`)
	envelope := CommandEnvelope{
		Type: CommandIntentCreate, CommandID: "c-1", ProjectID: "p-1", Body: body,
	}
	decoded, err := envelope.DecodeBody()
	if err != nil {
		t.Fatal(err)
	}
	request, ok := decoded.(*IntentCreateRequest)
	if !ok {
		t.Fatalf("decoded type = %T", decoded)
	}
	if !reflect.DeepEqual(request.From, []string{"f-1"}) || request.Action != "scan" {
		t.Fatalf("decoded request = %+v", request)
	}
	fingerprint, err := envelope.Fingerprint()
	if err != nil || !domain.ValidChainHash(fingerprint) {
		t.Fatalf("fingerprint = %q, err = %v", fingerprint, err)
	}

	missingProject := envelope
	missingProject.ProjectID = ""
	if err := missingProject.Validate(); err == nil {
		t.Fatal("project-scoped command without project id accepted")
	}
	badBody := envelope
	badBody.Body = []byte(`{`)
	if _, err := badBody.DecodeBody(); err == nil {
		t.Fatal("invalid body accepted")
	}
	mismatch := envelope
	mismatch.CommandID = "c-2"
	if _, err := mismatch.DecodeBody(); err == nil {
		t.Fatal("body/envelope command id mismatch accepted")
	}
}

func TestCreateAndCompleteDTOValidation(t *testing.T) {
	create := ProjectCreateRequest{
		CommandMetadata: CommandMetadata{CommandID: "c-create"},
		Origin:          Origin{Description: "start"},
		Goal:            Goal{Description: "finish"},
		Target:          Target{ID: "target", Description: "authorized", Metadata: json.RawMessage(`{"scope":"lab"}`)},
		Pack:            Pack{ID: "pentest", Version: "1"},
	}
	if err := create.Validate(); err != nil {
		t.Fatal(err)
	}
	complete := ProjectCompleteRequest{
		CommandMetadata: CommandMetadata{CommandID: "c-complete"},
		CitedFacts:      []string{"f-1", "f-1"},
		Reason:          "done",
	}
	if err := complete.Validate(); err == nil {
		t.Fatal("duplicate cited fact accepted")
	}
	claim := IntentClaimRequest{CommandMetadata: CommandMetadata{CommandID: "c-claim"}, IntentID: "i-1", WorkerID: "w-1", TTLSeconds: 0}
	if err := claim.Validate(); err == nil {
		t.Fatal("zero TTL accepted")
	}
}

func TestEventRoundTrip(t *testing.T) {
	pack, err := domain.NewPackRef("pentest", "1")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0).UTC()
	event, err := domain.NewEvent("p-1", 1, domain.EventWorkerRegistered, at, "c-1", "server", domain.WorkerRegisteredPayload{
		WorkerID: "w-1", Kind: "mock", Capabilities: []string{"scan"},
	}, pack.Digest)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := EventFromDomain(event)
	if err != nil {
		t.Fatal(err)
	}
	if wire.Type != EventWorkerRegistered || wire.SchemaVersion != SchemaVersion {
		t.Fatalf("wire event = %+v", wire)
	}
	restored, err := wire.ToDomain()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored, event) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", restored, event)
	}
}

func TestErrorEnvelope(t *testing.T) {
	protoErr := Error{Code: ErrorStaleFence, Message: "lease changed", CurrentRevision: 9}
	if err := protoErr.Validate(); err != nil {
		t.Fatal(err)
	}
	wrapped := errors.Join(errors.New("outer"), protoErr)
	got, ok := AsError(wrapped)
	if !ok || got.Code != ErrorStaleFence || got.CurrentRevision != 9 {
		t.Fatalf("AsError = %+v, %v", got, ok)
	}
	if protoErr.Error() == "" || !strings.Contains(protoErr.Error(), "revision") {
		t.Fatalf("error string = %q", protoErr.Error())
	}
}

func assertUnique[T comparable](t *testing.T, values []T) {
	t.Helper()
	seen := make(map[T]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			t.Fatalf("duplicate value %v", value)
		}
		seen[value] = struct{}{}
	}
}

func TestReadDTOsFromDomain(t *testing.T) {
	redactor := domain.NewRedactor("secret")
	pack, err := domain.NewPackRef("pentest", "1")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0).UTC()
	origin := domain.Fact{ID: "f-origin", ProjectID: "p-1", Kind: domain.FactOrigin, Description: domain.SealText(redactor, "origin"), AssertedBy: "consumer", CreatedAt: at}
	goal := domain.Fact{ID: "f-goal", ProjectID: "p-1", Kind: domain.FactGoal, Description: domain.SealText(redactor, "goal"), AssertedBy: "consumer", CreatedAt: at}
	payload, err := domain.SealJSON(redactor, []byte(`{"token":"secret","flag":"flag{keep}"}`))
	if err != nil {
		t.Fatal(err)
	}
	intent := domain.Intent{
		ID: "i-1", ProjectID: "p-1", From: []domain.Reference{{Kind: domain.ReferenceFact, ID: origin.ID}},
		Kind: domain.IntentExplore, Action: "scan", Priority: 9, Payload: &payload, State: domain.IntentOpen, Creator: "consumer",
	}
	hint := domain.Hint{
		ID: "h-1", ProjectID: "p-1", Author: "operator", Body: domain.SealText(redactor, "hint secret"),
		State: domain.HintActive, CreatedAt: at,
	}
	project := domain.Project{
		ID: "p-1", OriginFactID: origin.ID, GoalFactID: goal.ID, Pack: pack,
		Target: domain.Target{
			ID: "target", Description: domain.SealText(redactor, "authorized"),
			Addresses: []string{"10.0.0.10:443"},
		},
		Scope: &domain.ScopeManifest{
			ID: "scope-1", AuthorizationRef: "auth-1",
			CIDRs: []string{"10.0.0.0/24"}, Ports: []int{443},
		},
		Status: domain.ProjectActive, Revision: 1, CreatedAt: at, UpdatedAt: at,
	}
	projection := domain.Projection{
		Project: project, HasProject: true,
		Facts:   map[string]domain.Fact{origin.ID: origin, goal.ID: goal},
		Intents: map[string]domain.Intent{intent.ID: intent},
		Hints:   map[string]domain.Hint{hint.ID: hint},
		HeadSeq: 1, HeadHash: pack.Digest,
	}
	view, err := ProjectionViewFromDomain(projection)
	if err != nil {
		t.Fatal(err)
	}
	if view.Project.ID != "p-1" || len(view.Facts) != 2 || len(view.Intents) != 1 || len(view.Hints) != 1 {
		t.Fatalf("projection view = %+v", view)
	}
	if view.Project.Scope == nil || view.Project.Scope.AuthorizationRef != "auth-1" {
		t.Fatalf("project view scope = %+v", view.Project.Scope)
	}
	if len(view.Project.Target.Addresses) != 1 || view.Project.Target.Addresses[0] != "10.0.0.10:443" {
		t.Fatalf("project view addresses = %v", view.Project.Target.Addresses)
	}
	if strings.Contains(string(view.Intents[0].Payload), "secret") {
		t.Fatalf("intent payload leaked secret: %s", view.Intents[0].Payload)
	}
	if !strings.Contains(string(view.Intents[0].Payload), "flag{keep}") {
		t.Fatalf("intent payload lost flag: %s", view.Intents[0].Payload)
	}
	if view.Intents[0].Priority != 9 {
		t.Fatalf("intent priority = %d, want 9", view.Intents[0].Priority)
	}
}

func TestIntentCreatePriorityValidation(t *testing.T) {
	valid := IntentCreateRequest{
		CommandMetadata: CommandMetadata{CommandID: "c-intent"},
		From:            []string{"f-1"},
		Kind:            domain.IntentExplore,
		Action:          "explore",
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	priority := 0
	valid.Priority = &priority
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	priority = -1
	if err := valid.Validate(); err == nil {
		t.Fatal("negative priority was accepted")
	}
}

func TestProjectCreateScopeAndTargetAddressRoundTrip(t *testing.T) {
	notAfter := time.Unix(1_800_003_600, 0).UTC()
	request := ProjectCreateRequest{
		CommandMetadata: CommandMetadata{CommandID: "c-scope"},
		Origin:          Origin{Description: "start"},
		Goal:            Goal{Description: "finish"},
		Target: Target{
			ID: "target", Description: "authorized", Addresses: []string{"10.0.0.10:443", "api.example.com"},
		},
		Scope: &domain.ScopeManifest{
			ID: "scope-1", AuthorizationRef: "auth-1",
			CIDRs: []string{"10.0.0.0/24"}, Domains: []string{"api.example.com"},
			Ports: []int{443}, NotAfter: &notAfter,
		},
		Pack: Pack{ID: "pentest", Version: "1"},
	}
	envelope := CommandEnvelope{
		Type: CommandProjectCreate, CommandID: "c-scope",
		Body: mustJSON(t, request),
	}
	decoded, err := envelope.DecodeBody()
	if err != nil {
		t.Fatal(err)
	}
	create, ok := decoded.(*ProjectCreateRequest)
	if !ok {
		t.Fatalf("decoded type = %T", decoded)
	}
	if create.Scope == nil || create.Scope.AuthorizationRef != "auth-1" {
		t.Fatalf("decoded scope = %+v", create.Scope)
	}
	if len(create.Target.Addresses) != 2 {
		t.Fatalf("decoded target addresses = %v", create.Target.Addresses)
	}

	create.Target.Addresses = []string{"https://10.0.0.10"}
	if err := create.Target.Validate(); err == nil {
		t.Fatal("target URL was accepted as an address")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
