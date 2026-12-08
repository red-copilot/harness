package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/red-copilot/harness/core/v6"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

func TestVersionExitsWithoutReadingStdin(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("version exit = %d stderr=%s", code, stderr.String())
	}
	for _, want := range []string{"harness-worker", "version=", "revision=", "go_version="} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("version output %q missing %q", stdout.String(), want)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q", stderr.String())
	}
}

func TestDemoModePlansFromPromptFacts(t *testing.T) {
	clearWorkerEnvironment(t)
	task := validWorkerTask()
	task.Action = "reason"
	task.Prompt = "Facts:\n- f-plan [plan] previous decision [not a premise]\n- f-origin [origin] authorized start\n- f-goal [goal] finish\n"
	input := encodeTask(t, task)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--mode", "demo"}, bytes.NewBufferString(input), &stdout, &stderr); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr.String())
	}
	var result workercontract.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
	if len(result.ConclusionFacts) != 1 || result.ConclusionFacts[0].Kind != core.FactPlan {
		t.Fatalf("planning facts = %+v", result.ConclusionFacts)
	}
	if len(result.IntentProposals) != 1 {
		t.Fatalf("planning proposals = %+v", result.IntentProposals)
	}
	proposal := result.IntentProposals[0]
	if proposal.Kind != core.IntentExplore || proposal.Action != "explore" {
		t.Fatalf("proposal = %+v", proposal)
	}
	if len(proposal.From) != 2 || proposal.From[0] != "f-origin" || proposal.From[1] != "f-goal" {
		t.Fatalf("proposal sources = %v", proposal.From)
	}
}

func TestDemoModeProducesDeterministicFinding(t *testing.T) {
	clearWorkerEnvironment(t)
	task := validWorkerTask()
	input := encodeTask(t, task)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--mode", "demo"}, bytes.NewBufferString(input), &stdout, &stderr); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr.String())
	}
	if strings.Count(stdout.String(), "\n") != 1 {
		t.Fatalf("stdout is not one JSONL frame: %q", stdout.String())
	}
	var result workercontract.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
	if result.GoalCandidate != nil {
		t.Fatal("demo mode emitted a goal candidate")
	}
	if len(result.ConclusionFacts) != 1 || result.ConclusionFacts[0].Kind != "finding" {
		t.Fatalf("demo facts = %+v", result.ConclusionFacts)
	}
	fact := result.ConclusionFacts[0]
	if !strings.Contains(fact.Description, task.Action) || !strings.Contains(fact.Description, task.TaskID) || !strings.Contains(fact.Description, task.Prompt) {
		t.Fatalf("description does not include task context: %q", fact.Description)
	}
	wantRef := "artifact:sha256:" + hashText(task.Prompt)
	if len(fact.EvidenceRefs) != 1 || fact.EvidenceRefs[0] != wantRef {
		t.Fatalf("evidence refs = %v, want %s", fact.EvidenceRefs, wantRef)
	}
	var payload struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(fact.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Action != task.Action || payload.TaskID != task.TaskID {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestDemoModeRespectsTinyPayloadLimit(t *testing.T) {
	clearWorkerEnvironment(t)
	task := validWorkerTask()
	task.Prompt = strings.Repeat("x", 4096)
	task.Payload = nil
	task.Limits.MaxPayloadBytes = 1
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--mode", "demo"}, bytes.NewBufferString(encodeTask(t, task)), &stdout, &stderr); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr.String())
	}
	var result workercontract.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
	if result.ConclusionFacts[0].Payload != nil {
		t.Fatalf("payload = %s, want omitted", result.ConclusionFacts[0].Payload)
	}
}

func TestOpenAIModeAcceptsStrictResultFromChatCompletion(t *testing.T) {
	clearWorkerEnvironment(t)
	task := validWorkerTask()
	modelResult := workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:         "finding",
			Description:  "finding returned by the model",
			EvidenceRefs: []string{"artifact:sha256:model-evidence"},
		}},
		Reason: "model completed the work",
	}
	modelContent, err := json.Marshal(modelResult)
	if err != nil {
		t.Fatal(err)
	}
	client := fakeHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		var request chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if request.Model != "test-model" {
			t.Errorf("model = %q", request.Model)
		}
		if len(request.Messages) != 2 || request.Messages[0].Role != "system" || request.Messages[1].Role != "user" {
			t.Errorf("messages = %+v", request.Messages)
		}
		if !strings.Contains(request.Messages[1].Content, task.Prompt) {
			t.Errorf("user prompt missing task prompt: %q", request.Messages[1].Content)
		}
		writeChatCompletion(t, w, string(modelContent))
	}))

	var stdout, stderr bytes.Buffer
	code := runWithHTTPClient([]string{
		"--mode", "openai",
		"--base-url", "https://fake.openai.test",
		"--model", "test-model",
		"--api-key", "test-key",
	}, bytes.NewBufferString(encodeTask(t, task)), &stdout, &stderr, client)
	if code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr.String())
	}
	var result workercontract.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
	if result.TaskID != task.TaskID || result.ConclusionFacts[0].Description != "finding returned by the model" {
		t.Fatalf("result = %+v", result)
	}
}

func TestOpenAIModeWrapsInvalidModelContentAsFinding(t *testing.T) {
	clearWorkerEnvironment(t)
	task := validWorkerTask()
	for _, content := range []string{
		"this is not JSON",
		`{"schema_version":1,"task_id":"wrong-task","conclusion_facts":[{"kind":"finding","description":"wrong task","evidence_refs":["artifact:1"]}]}`,
		`{"schema_version":1,"task_id":"task-1","unexpected":true,"conclusion_facts":[{"kind":"finding","description":"unknown field","evidence_refs":["artifact:1"]}]}`,
	} {
		t.Run(content, func(t *testing.T) {
			client := fakeHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeChatCompletion(t, w, content)
			}))

			var stdout, stderr bytes.Buffer
			code := runWithHTTPClient([]string{
				"--mode", "openai",
				"--base-url", "https://fake.openai.test",
				"--model", "test-model",
				"--api-key", "test-key",
			}, bytes.NewBufferString(encodeTask(t, task)), &stdout, &stderr, client)
			if code != 0 {
				t.Fatalf("run code = %d, stderr = %q", code, stderr.String())
			}
			var result workercontract.Result
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if err := result.ValidateFor(task); err != nil {
				t.Fatal(err)
			}
			if len(result.ConclusionFacts) != 1 || result.ConclusionFacts[0].Kind != "finding" {
				t.Fatalf("fallback facts = %+v", result.ConclusionFacts)
			}
			if len(result.ConclusionFacts[0].EvidenceRefs) != 1 || !strings.HasPrefix(result.ConclusionFacts[0].EvidenceRefs[0], "artifact:sha256:") {
				t.Fatalf("fallback evidence refs = %v", result.ConclusionFacts[0].EvidenceRefs)
			}
			if result.GoalCandidate != nil {
				t.Fatal("fallback emitted a goal candidate")
			}
		})
	}
}

func TestInvalidAndOversizedTasksFailBeforeWritingResult(t *testing.T) {
	task := validWorkerTask()
	tooLargePayload := task
	tooLargePayload.Limits.MaxPayloadBytes = 16
	tooLargePayload.Payload = json.RawMessage(`{"value":"this payload exceeds the task limit"}`)

	cases := []struct {
		name  string
		input string
	}{
		{name: "empty", input: "\n"},
		{name: "unknown field", input: `{"schema_version":1,"task_id":"task-1","unknown":true}` + "\n"},
		{name: "multiple lines", input: encodeTask(t, task) + encodeTask(t, task)},
		{name: "payload over task limit", input: encodeTask(t, tooLargePayload)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"--mode", "demo"}, strings.NewReader(tc.input), &stdout, &stderr)
			if code == 0 {
				t.Fatal("invalid task was accepted")
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q", stdout.String())
			}
			if stderr.Len() == 0 {
				t.Fatal("stderr is empty")
			}
		})
	}

	if _, err := readJSONLine(strings.NewReader(strings.Repeat("x", 17)), 16); err == nil {
		t.Fatal("oversized input frame was accepted")
	}
}

func TestOpenAIResponseLimitFailsClosed(t *testing.T) {
	if _, err := readBounded(strings.NewReader("12345"), 4); err == nil {
		t.Fatal("oversized response was accepted")
	}
}

func TestOpenAIModeNeverLogsAPIKey(t *testing.T) {
	clearWorkerEnvironment(t)
	t.Setenv("HARNESS_WORKER_API_KEY", "env-secret-key")
	task := validWorkerTask()
	client := fakeHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer env-secret-key" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("provider echoed env-secret-key and flag-secret-key"))
	}))

	var stdout, stderr bytes.Buffer
	code := runWithHTTPClient([]string{
		"--mode", "openai",
		"--base-url", "https://fake.openai.test",
		"--model", "test-model",
		"--api-key", "flag-secret-key",
	}, bytes.NewBufferString(encodeTask(t, task)), &stdout, &stderr, client)
	if code == 0 {
		t.Fatal("provider error was accepted")
	}
	logs := stdout.String() + stderr.String()
	for _, secret := range []string{"env-secret-key", "flag-secret-key"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("API key %q leaked in output: %q", secret, logs)
		}
	}
}

func runWithHTTPClient(args []string, stdin io.Reader, stdout, stderr io.Writer, client *http.Client) int {
	err := runWorkerWithClient(args, stdin, stdout, stderr, client)
	if err == nil {
		return 0
	}
	fmt.Fprintf(stderr, "harness-worker: %v\n", err)
	return 1
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func fakeHTTPClient(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Result(), nil
	})}
}

func writeChatCompletion(t *testing.T, w http.ResponseWriter, content string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{
			map[string]any{"message": map[string]any{"role": "assistant", "content": content}},
		},
	}); err != nil {
		t.Errorf("write fake chat completion: %v", err)
	}
}

func clearWorkerEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"HARNESS_WORKER_BASE_URL",
		"HARNESS_WORKER_MODEL",
		"HARNESS_WORKER_API_KEY",
		"HARNESS_WORKER_TIMEOUT",
		"HARNESS_WORKER_SYSTEM",
	} {
		t.Setenv(name, "")
	}
}

func validWorkerTask() workercontract.Task {
	return workercontract.Task{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        "task-1",
		ProjectID:     "project-1",
		IntentID:      "intent-1",
		PackID:        "pentest",
		PackVersion:   "1",
		Action:        "explore",
		Prompt:        "inspect the authorized demo target",
		Payload:       json.RawMessage(`{"target":"demo"}`),
		Limits:        workercontract.DefaultLimits(),
	}
}

func encodeTask(t *testing.T, task workercontract.Task) string {
	t.Helper()
	encoded, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded) + "\n"
}
