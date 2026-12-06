package v6client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestNewRejectsInvalidServerURLs(t *testing.T) {
	tests := []string{"", "localhost:8080", "ftp://localhost", "http:///missing-host", "http://localhost?x=1"}
	for _, server := range tests {
		t.Run(server, func(t *testing.T) {
			if _, err := New(server, "token"); err == nil {
				t.Fatalf("New(%q) succeeded", server)
			}
		})
	}
}

func TestExecuteStrictlyParsesProtocolErrors(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization = %q", got)
			return
		}
		if r.URL.Path != "/v1/commands" {
			t.Errorf("path = %q", r.URL.Path)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"stale_revision","message":"revision moved","retryable":false,"current_revision":7}}`))
	})
	client := testClient(t, handler)
	envelope := protocol.CommandEnvelope{
		Type: protocol.CommandProjectStop, CommandID: "c-1", ProjectID: "p-1",
		Body: []byte(`{"command_id":"c-1","reason":"stop"}`),
	}
	_, err := client.Execute(context.Background(), envelope)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %T %v, want APIError", err, err)
	}
	if apiErr.Status != http.StatusConflict || apiErr.Code != protocol.ErrorStaleRevision || apiErr.CurrentRevision != 7 {
		t.Fatalf("api error = %+v", apiErr)
	}
	protocolErr, ok := protocol.AsError(err)
	if !ok || protocolErr.Code != protocol.ErrorStaleRevision || protocolErr.CurrentRevision != 7 {
		t.Fatalf("protocol error = %+v ok=%t", protocolErr, ok)
	}
}

func TestExecuteRejectsMalformedProtocolError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`upstream failed`))
	})
	client := testClient(t, handler)
	envelope := protocol.CommandEnvelope{
		Type: protocol.CommandProjectStop, CommandID: "c-1", ProjectID: "p-1",
		Body: []byte(`{"command_id":"c-1","reason":"stop"}`),
	}
	_, err := client.Execute(context.Background(), envelope)
	if err == nil || !strings.Contains(err.Error(), "malformed protocol error") {
		t.Fatalf("err = %v", err)
	}
}

func TestExecuteRejectsUnknownErrorFields(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"busy","retryable":false,"unexpected":true}}`))
	})
	client := testClient(t, handler)
	envelope := protocol.CommandEnvelope{
		Type: protocol.CommandProjectStop, CommandID: "c-1", ProjectID: "p-1",
		Body: []byte(`{"command_id":"c-1","reason":"stop"}`),
	}
	_, err := client.Execute(context.Background(), envelope)
	if err == nil || !strings.Contains(err.Error(), "malformed protocol error") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateFactHintAndListReads(t *testing.T) {
	var commandTypes []protocol.CommandType
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/commands":
			var envelope protocol.CommandEnvelope
			if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
				t.Fatalf("decode envelope: %v", err)
			}
			if _, err := envelope.DecodeBody(); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			commandTypes = append(commandTypes, envelope.Type)
			revision := len(commandTypes) + 1
			_, _ = w.Write([]byte(`{"project_id":"p-1","event_seq":` + strconv.Itoa(revision) + `,"revision":` + strconv.Itoa(revision) + `,"replayed":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/p-1/facts":
			_, _ = w.Write([]byte(`[{"id":"f-1","project_id":"p-1","kind":"finding","description":"finding","asserted_by":"consumer-1","created_at":"2026-01-01T00:00:00Z"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/p-1/intents":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/p-1/hints":
			_, _ = w.Write([]byte(`[{"id":"h-1","project_id":"p-1","author":"consumer-1","body":"hint","state":"active","created_at":"2026-01-01T00:00:00Z"}]`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	client := testClient(t, handler)

	factResult, err := client.CreateFact(context.Background(), "p-1", protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-1"},
		FactProposal: protocol.FactProposal{
			Kind: corev6.FactFinding, Description: "finding", EvidenceRefs: []string{"artifact://finding"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if factResult.ProjectID != "p-1" || factResult.Revision != 2 {
		t.Fatalf("fact result = %+v", factResult)
	}
	hintResult, err := client.CreateHint(context.Background(), "p-1", protocol.HintCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "hint-1"}, Body: "hint",
	})
	if err != nil {
		t.Fatal(err)
	}
	if hintResult.ProjectID != "p-1" || hintResult.Revision != 3 {
		t.Fatalf("hint result = %+v", hintResult)
	}

	facts, err := client.ListFacts(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 || facts[0].ID != "f-1" {
		t.Fatalf("facts = %+v", facts)
	}
	intents, err := client.ListIntents(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(intents) != 0 {
		t.Fatalf("intents = %+v", intents)
	}
	hints, err := client.ListHints(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(hints) != 1 || hints[0].ID != "h-1" {
		t.Fatalf("hints = %+v", hints)
	}
	if len(commandTypes) != 2 || commandTypes[0] != protocol.CommandFactCreate || commandTypes[1] != protocol.CommandHintCreate {
		t.Fatalf("command types = %v", commandTypes)
	}
}

func TestCreateFactValidatesBeforeHTTP(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ })
	client := testClient(t, handler)
	_, err := client.CreateFact(context.Background(), "p-1", protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "fact-1"},
		FactProposal: protocol.FactProposal{
			Kind: corev6.FactFinding, Description: "finding", Payload: json.RawMessage(`{`),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatalf("HTTP calls = %d", calls)
	}
}

func testClient(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	client, err := New("http://harness.test", "secret", WithHTTPClient(&http.Client{Transport: roundTrip{handler: handler}}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

type roundTrip struct{ handler http.Handler }

func (transport roundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	response.Request = request
	return response, nil
}
