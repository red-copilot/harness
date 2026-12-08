package arena_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/red-copilot/harness/internal/arena"
)

// recorded is one observed request. The adapter is only trustworthy if the
// wire traffic matches the platform's documented protocol, so tests assert the
// sequence rather than the parsed result.
type recorded struct {
	Method   string
	Path     string
	RawQuery string
	Body     map[string]string
	Header   http.Header
}

type fakePlatform struct {
	mu       sync.Mutex
	requests []recorded
	// accepted controls the judge: the fake rejects everything but flag{ok}.
	active int
}

func (f *fakePlatform) snapshot() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

func (f *fakePlatform) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	body := map[string]string{}
	if request.Body != nil {
		_ = json.NewDecoder(request.Body).Decode(&body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded{
		Method: request.Method, Path: request.URL.Path,
		RawQuery: request.URL.RawQuery, Body: body, Header: request.Header.Clone(),
	})
	f.mu.Unlock()

	writer.Header().Set("Content-Type", "application/json")
	switch {
	case request.URL.Path == "/openapi/v1/challenges":
		json.NewEncoder(writer).Encode([]map[string]any{{
			"unique_code":        "c-06",
			"description":        "a small service",
			"total_score":        500,
			"is_completed":       false,
			"container_addr":     []string{},
			"correct_flag_count": 0,
		}})
	case request.URL.Path == "/openapi/v1/challenges/start":
		f.mu.Lock()
		f.active++
		f.mu.Unlock()
		json.NewEncoder(writer).Encode(map[string]any{
			"unique_code":    request.URL.Query().Get("unique_code"),
			"container_addr": []string{"10.0.167.240:8080"},
		})
	case request.URL.Path == "/openapi/v1/challenges/submit":
		// The real submit response has no "code" field: it reports points and
		// which flag matched. The fake mirrors it so a config cannot silently
		// extract an empty value.
		accepted := body["flag"] == "flag{ok}"
		awarded := 0
		var matched any
		if accepted {
			awarded = 250
			matched = 0
		}
		json.NewEncoder(writer).Encode(map[string]any{
			"correct": accepted, "awarded": awarded, "cumulative_score": awarded,
			"correct_flag_count": 1, "total_flag_count": 1, "matched_flag_index": matched,
		})
	case request.URL.Path == "/openapi/v1/challenges/close":
		json.NewEncoder(writer).Encode(map[string]any{"closed": true})
	default:
		writer.WriteHeader(http.StatusNotFound)
		json.NewEncoder(writer).Encode(map[string]any{"detail": "Not Found"})
	}
}

func loadTSecBench(t *testing.T, server *httptest.Server) arena.Arena {
	t.Helper()
	t.Setenv("BENCHMARK_TOKEN", "test-token")
	config, err := arena.Load("../../examples/arena/tsecbench.yaml")
	if err != nil {
		t.Fatalf("load shipped config: %v", err)
	}
	config.Base.URL = server.URL
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return adapter
}

// TestShippedConfigReproducesThePlatformProtocol is the P0 acceptance test: the
// YAML alone must produce the documented request sequence.
func TestShippedConfigReproducesThePlatformProtocol(t *testing.T) {
	platform := &fakePlatform{}
	server := httptest.NewServer(platform)
	defer server.Close()

	adapter := loadTSecBench(t, server)
	ctx := context.Background()

	tasks, err := adapter.Tasks(ctx)
	if err != nil {
		t.Fatalf("tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != "c-06" || tasks[0].Prompt != "a small service" || tasks[0].Weight != 500 {
		t.Fatalf("tasks = %+v", tasks)
	}

	binding, err := adapter.Start(ctx, "c-06")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(binding.Targets) != 1 || binding.Targets[0] != "10.0.167.240:8080" {
		t.Fatalf("binding = %+v", binding)
	}

	credit, err := adapter.Submit(ctx, "c-06", arena.Submission{Value: "flag{ok}", Kind: "flag"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if !credit.Accepted || credit.Progress != "1/1" || credit.Value != 250 {
		t.Fatalf("credit = %+v", credit)
	}

	// A wrong flag is a normal answer, not an error.
	credit, err = adapter.Submit(ctx, "c-06", arena.Submission{Value: "flag{nope}", Kind: "flag"})
	if err != nil {
		t.Fatalf("rejected submit returned an error: %v", err)
	}
	if credit.Accepted || credit.Value != 0 {
		t.Fatalf("rejected credit = %+v", credit)
	}

	if err := adapter.Close(ctx, "c-06"); err != nil {
		t.Fatalf("close: %v", err)
	}

	budget, err := adapter.Budget(ctx)
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	if budget.TaskSeconds != 1800 || budget.Concurrency != 3 || budget.ExtendOnAcceptSeconds != 1800 {
		t.Fatalf("budget = %+v", budget)
	}

	requests := platform.snapshot()
	if len(requests) != 5 {
		t.Fatalf("requests = %d, want 5: %+v", len(requests), requests)
	}
	want := []struct{ method, path, query string }{
		{"GET", "/openapi/v1/challenges", ""},
		{"POST", "/openapi/v1/challenges/start", "unique_code=c-06"},
		{"POST", "/openapi/v1/challenges/submit", ""},
		{"POST", "/openapi/v1/challenges/submit", ""},
		{"POST", "/openapi/v1/challenges/close", "unique_code=c-06"},
	}
	for index, expected := range want {
		got := requests[index]
		if got.Method != expected.method || got.Path != expected.path || got.RawQuery != expected.query {
			t.Errorf("request %d = %s %s?%s, want %s %s?%s",
				index, got.Method, got.Path, got.RawQuery, expected.method, expected.path, expected.query)
		}
		if got.Header.Get("BENCHMARK_TOKEN") != "test-token" {
			t.Errorf("request %d is missing the credential header", index)
		}
	}
	if body := requests[2].Body; body["unique_code"] != "c-06" || body["flag"] != "flag{ok}" {
		t.Errorf("submit body = %v", body)
	}
	if contentType := requests[2].Header.Get("Content-Type"); contentType != "application/json" {
		t.Errorf("submit content-type = %q", contentType)
	}
}

// TestSubmitAcceptedWithoutConfirmationFails closes the most dangerous hole: a
// platform that echoes "correct" but never updated its counter must not be
// read as a score.
func TestSubmitAcceptedWithoutConfirmationFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		json.NewEncoder(writer).Encode(map[string]any{"correct": true, "code": "accepted"})
	}))
	defer server.Close()

	t.Setenv("BENCHMARK_TOKEN", "test-token")
	config, err := arena.Load("../../examples/arena/tsecbench.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config.Base.URL = server.URL
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Submit(context.Background(), "c-06", arena.Submission{Value: "flag{ok}"}); err == nil {
		t.Fatal("an unconfirmed acceptance was reported as a score")
	} else if arena.IsInfra(err) != true {
		t.Fatalf("unconfirmed acceptance should be an infrastructure fault, got %v", err)
	}
}

func TestUnauthorizedIsAnInfrastructureFault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(writer).Encode(map[string]any{"code": "task_not_found", "message": "bad token"})
	}))
	defer server.Close()

	t.Setenv("BENCHMARK_TOKEN", "super-secret-token")
	config, err := arena.Load("../../examples/arena/tsecbench.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config.Base.URL = server.URL
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = adapter.Tasks(context.Background())
	if err == nil {
		t.Fatal("401 was accepted")
	}
	if !arena.IsInfra(err) {
		t.Fatalf("401 should be an infrastructure fault: %v", err)
	}
	var failure *arena.Error
	if !errors.As(err, &failure) || failure.Kind != arena.KindUnauthorized || failure.Code != "task_not_found" {
		t.Fatalf("error = %#v", err)
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatal("the credential leaked into an error message")
	}
}

func TestMissingCredentialFailsAtOpen(t *testing.T) {
	t.Setenv("BENCHMARK_TOKEN", "")
	config, err := arena.Load("../../examples/arena/tsecbench.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := arena.Open(config); err == nil {
		t.Fatal("opened an authenticated arena with an empty credential")
	}
}

func TestUnsupportedOperationsAreTyped(t *testing.T) {
	config := arena.Config{
		APIVersion: arena.APIVersion, Kind: arena.KindStatic,
		Static: &arena.Static{Targets: []string{"10.0.0.5:443"}},
	}
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Submit(context.Background(), "target", arena.Submission{Value: "x"}); !errors.Is(err, arena.ErrUnsupported) {
		t.Fatalf("submit error = %v, want ErrUnsupported", err)
	}
	if arena.IsInfra(arena.ErrUnsupported) {
		t.Fatal("ErrUnsupported must not be classified as infrastructure")
	}
	if err := adapter.Close(context.Background(), "target"); err != nil {
		t.Fatalf("close on a static arena = %v, want nil", err)
	}
}

// TestAdvertisedCapabilitiesComeFromTheConfig keeps the probe honest: an HTTP
// adapter has a Buy method either way, so capability must be hidden when the
// platform config declares no paid information.
func TestAdvertisedCapabilitiesComeFromTheConfig(t *testing.T) {
	t.Setenv("BENCHMARK_TOKEN", "test-token")
	config, err := arena.Load("../../examples/arena/tsecbench.yaml")
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := adapter.(arena.Informer); ok {
		t.Fatal("an arena with no hint block advertised paid information")
	}
	config.Hint = &arena.Endpoint{Path: "/hint", Fields: map[string]string{"text": "hint"}}
	withHint, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := withHint.(arena.Informer); !ok {
		t.Fatal("a declared hint endpoint was not advertised")
	}
}
