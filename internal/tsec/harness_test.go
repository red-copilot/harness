package tsec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/v6client"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestHTTPHarnessCreateProjectIncludesAcceptedFlags(t *testing.T) {
	var request protocol.ProjectCreateRequest
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/v1/commands" || req.Method != http.MethodPost {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Header: make(http.Header)}, nil
		}
		var envelope protocol.CommandEnvelope
		if err := json.NewDecoder(req.Body).Decode(&envelope); err != nil {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(err.Error())), Header: make(http.Header)}, nil
		}
		if envelope.Type != protocol.CommandProjectCreate {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("unexpected command")), Header: make(http.Header)}, nil
		}
		if err := json.Unmarshal(envelope.Body, &request); err != nil {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(err.Error())), Header: make(http.Header)}, nil
		}
		header := make(http.Header)
		header.Set("Content-Type", "application/json")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader(`{"project_id":"p-1","event_seq":1,"revision":1,"replayed":false}`)),
		}, nil
	})}

	admin, err := v6client.New("http://harness.test", "admin-token", v6client.WithHTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	harness := &HTTPHarness{admin: admin, packID: "pentest", packVersion: "1"}
	project, err := harness.CreateProject(context.Background(), Challenge{
		UniqueCode: "WEB-MULTI", Description: "authorized", Difficulty: "easy", TotalScore: 400, FlagCount: 4,
	}, StartResult{UniqueCode: "WEB-MULTI", ContainerAddr: []string{"127.0.0.1:1"}}, []string{"flag{one}", "flag{two}"})
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != "p-1" {
		t.Fatalf("project = %+v", project)
	}
	for _, text := range []string{request.Origin.Description, request.Goal.Description} {
		for _, want := range []string{"flag{one}", "flag{two}", "Find different flags", "do not repeat"} {
			if !strings.Contains(text, want) {
				t.Fatalf("project text %q missing %q", text, want)
			}
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }
