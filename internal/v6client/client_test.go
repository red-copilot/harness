package v6client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
