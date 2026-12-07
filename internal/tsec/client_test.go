package tsec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientMethodsStrictJSONAndTokenHeader(t *testing.T) {
	const token = "benchmark-secret-token"
	var calls []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(benchmarkTokenHeader); got != token {
			t.Errorf("token header = %q", got)
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/openapi/v1/challenges":
			_, _ = io.WriteString(w, `[{"unique_code":"WEB-001","description":null,"difficulty":"easy","level":1,"total_score":100,"flag_count":2,"correct_flag_count":1,"is_completed":false,"container_status":"stopped","container_addr":[]}]`)
		case "/openapi/v1/challenges/start":
			if r.URL.Query().Get("unique_code") != "WEB-001" {
				t.Errorf("start code = %q", r.URL.Query().Get("unique_code"))
			}
			_, _ = io.WriteString(w, `{"unique_code":"WEB-001","container_addr":["127.0.0.1:8080"]}`)
		case "/openapi/v1/challenges/hint":
			_, _ = io.WriteString(w, `{"unique_code":"WEB-001","hint":"look at the login form"}`)
		case "/openapi/v1/challenges/submit":
			var body struct {
				UniqueCode string `json:"unique_code"`
				Flag       string `json:"flag"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode submit: %v", err)
			}
			if body.UniqueCode != "WEB-001" || body.Flag != "flag{test}" {
				t.Errorf("submit body = %+v", body)
			}
			_, _ = io.WriteString(w, `{"correct":true,"awarded":50,"cumulative_score":80,"correct_flag_count":2,"total_flag_count":2,"matched_flag_index":1}`)
		case "/openapi/v1/challenges/close":
			_, _ = io.WriteString(w, `{"unique_code":"WEB-001","closed":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	client := newRecorderClient(t, token, handler)
	challenges, err := client.ListChallenges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(challenges) != 1 || challenges[0].UniqueCode != "WEB-001" || challenges[0].Description != "" {
		t.Fatalf("challenges = %+v", challenges)
	}
	started, err := client.Start(context.Background(), "WEB-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(started.ContainerAddr) != 1 || started.ContainerAddr[0] != "127.0.0.1:8080" {
		t.Fatalf("start = %+v", started)
	}
	hint, err := client.Hint(context.Background(), "WEB-001")
	if err != nil {
		t.Fatal(err)
	}
	if hint.Hint == nil || *hint.Hint != "look at the login form" {
		t.Fatalf("hint = %+v", hint)
	}
	submitted, err := client.Submit(context.Background(), "WEB-001", "flag{test}")
	if err != nil {
		t.Fatal(err)
	}
	if !submitted.Correct || submitted.Awarded != 50 || submitted.CorrectFlagCount != 2 {
		t.Fatalf("submit = %+v", submitted)
	}
	closed, err := client.Close(context.Background(), "WEB-001")
	if err != nil {
		t.Fatal(err)
	}
	if !closed.Closed {
		t.Fatalf("close = %+v", closed)
	}
	if len(client.OpenInstances()) != 0 {
		t.Fatalf("open instances = %v", client.OpenInstances())
	}
	if len(calls) != 5 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestClientClassifiesDocumentedErrorsAndRedactsToken(t *testing.T) {
	const token = "never-print-this-token"
	cases := []struct {
		code   ErrorCode
		status int
		call   func(*Client) error
	}{
		{ErrorTaskNotFound, http.StatusNotFound, func(c *Client) error { _, err := c.ListChallenges(context.Background()); return err }},
		{ErrorInvalidState, http.StatusConflict, func(c *Client) error { _, err := c.Start(context.Background(), "WEB-001"); return err }},
		{ErrorDuplicate, http.StatusConflict, func(c *Client) error { _, err := c.Submit(context.Background(), "WEB-001", "flag{x}"); return err }},
		{ErrorResourceUnavailable, http.StatusServiceUnavailable, func(c *Client) error { _, err := c.Close(context.Background(), "WEB-001"); return err }},
		{ErrorInvalidState, http.StatusConflict, func(c *Client) error { _, err := c.Hint(context.Background(), "WEB-001"); return err }},
	}
	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"code":"`+string(tc.code)+`","message":"platform said `+token+`","detail":{}}`)
			})
			client := newRecorderClient(t, token, handler)
			err := tc.call(client)
			if got := ClassifyError(err); got != tc.code {
				t.Fatalf("classify = %q, err=%v", got, err)
			}
			if strings.Contains(err.Error(), token) {
				t.Fatalf("error leaked token: %v", err)
			}
		})
	}
}

func TestClientRejectsUnknownJSONFields(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"unique_code":"WEB-001","difficulty":"easy","level":1,"total_score":100,"flag_count":1,"correct_flag_count":0,"is_completed":false,"container_status":"stopped","container_addr":[],"unexpected":true}]`)
	})
	client := newRecorderClient(t, "secret", handler)
	_, err := client.ListChallenges(context.Background())
	if !IsErrorCode(err, ErrorMalformedResponse) {
		t.Fatalf("err = %v", err)
	}
}

func TestInstanceLimitAccountsStartAndClose(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi/v1/challenges/start" {
			_, _ = io.WriteString(w, `{"unique_code":"`+r.URL.Query().Get("unique_code")+`","container_addr":["127.0.0.1:1"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"unique_code":"`+r.URL.Query().Get("unique_code")+`","closed":true}`)
	})
	client := newRecorderClient(t, "secret", handler)
	for _, code := range []string{"A", "B", "C"} {
		if _, err := client.Start(context.Background(), code); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.Start(context.Background(), "D"); !IsErrorCode(err, ErrorInstanceLimit) {
		t.Fatalf("fourth start err = %v", err)
	}
	if _, err := client.Close(context.Background(), "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Start(context.Background(), "D"); err != nil {
		t.Fatalf("start after close err = %v", err)
	}
}

func TestTokenBucketAllowsThreeThenWaits(t *testing.T) {
	now := time.Unix(100, 0)
	var sleeps []time.Duration
	bucket := newTokenBucket(3, 3)
	bucket.now = func() time.Time { return now }
	bucket.sleep = func(ctx context.Context, delay time.Duration) error {
		sleeps = append(sleeps, delay)
		now = now.Add(delay + time.Millisecond)
		return ctx.Err()
	}
	for i := 0; i < 4; i++ {
		if err := bucket.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(sleeps) != 1 {
		t.Fatalf("sleeps = %v", sleeps)
	}
	if sleeps[0] < 300*time.Millisecond || sleeps[0] > 400*time.Millisecond {
		t.Fatalf("fourth request wait = %s", sleeps[0])
	}
}

func TestRetries429Once(t *testing.T) {
	var requests atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"code":"internal_error","message":"slow down","detail":{}}`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	})
	client, err := NewClient("http://tsec.test", "secret",
		WithHTTPClient(&http.Client{Transport: recorderTransport{handler: handler}}),
		WithLimiter(noWaitLimiter{}), WithRetryDelay(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListChallenges(context.Background()); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

type noWaitLimiter struct{}

func (noWaitLimiter) Wait(context.Context) error { return nil }

type recorderTransport struct{ handler http.Handler }

func (transport recorderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	response.Request = request
	return response, nil
}

func newRecorderClient(t *testing.T, token string, handler http.Handler) *Client {
	t.Helper()
	client, err := NewClient("http://tsec.test", token,
		WithHTTPClient(&http.Client{Transport: recorderTransport{handler: handler}}),
		WithLimiter(noWaitLimiter{}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestLoadConfigFromEnvDoesNotEchoToken(t *testing.T) {
	t.Setenv("BENCHMARK_BASE_URL", "")
	t.Setenv("BENCHMARK_TOKEN", "must-not-appear")
	_, err := LoadConfigFromEnv()
	if err == nil || strings.Contains(err.Error(), "must-not-appear") {
		t.Fatalf("err = %v", err)
	}
}
