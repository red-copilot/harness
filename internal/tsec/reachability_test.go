package tsec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCheckTargetTreatsHTTPResponsesAsReachable(t *testing.T) {
	client := &http.Client{Transport: recorderTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})}}
	err := CheckTarget(context.Background(), "https://target.test/path", ReachabilityOptions{HTTPClient: client, NoProxy: true})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCheckTargetDoesNotFollowRedirects(t *testing.T) {
	client := &http.Client{Transport: recorderTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "target.test" {
			t.Fatalf("redirect followed to unauthorized host %q", r.URL.Host)
		}
		w.Header().Set("Location", "http://other.test/")
		w.WriteHeader(http.StatusFound)
	})}}
	if err := CheckTarget(context.Background(), "http://target.test", ReachabilityOptions{HTTPClient: client}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckTargetReportsTransportFailure(t *testing.T) {
	client := &http.Client{Transport: failingTransport{err: errors.New("dial failed")}}
	err := CheckTarget(context.Background(), "http://target.test", ReachabilityOptions{HTTPClient: client})
	if err == nil || ClassifyFailure(err) != FailureTargetUnreachable {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckTargetsRequiresOneReachableAddress(t *testing.T) {
	client := &http.Client{Transport: recorderTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})}}
	if err := CheckTargets(context.Background(), nil, ReachabilityOptions{}); err == nil {
		t.Fatal("empty addresses accepted")
	}
	if err := CheckTargets(context.Background(), []string{"http://bad.test", "http://good.test"}, ReachabilityOptions{HTTPClient: client}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerEnvironmentStripsBenchmarkCredentials(t *testing.T) {
	t.Setenv("BENCHMARK_TOKEN", "never-to-worker")
	t.Setenv("BENCHMARK_BASE_URL", "https://benchmark.example")
	t.Setenv("KEEP_ME", "yes")
	env := environmentWithoutBenchmarkToken("BENCHMARK_TOKEN=also-stripped", "FROM_EXTRA=yes")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "BENCHMARK_TOKEN=") || strings.Contains(joined, "BENCHMARK_BASE_URL=") {
		t.Fatalf("credential env leaked: %s", joined)
	}
	if !strings.Contains(joined, "KEEP_ME=yes") || !strings.Contains(joined, "FROM_EXTRA=yes") {
		t.Fatalf("unrelated env missing: %s", joined)
	}
}

type failingTransport struct{ err error }

func (t failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, t.err }
