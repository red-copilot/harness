package process

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	workercontract "github.com/red-copilot/harness/worker/contract"
)

const helperEnv = "HARNESS_PROCESS_WORKER_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "1":
		var task workercontract.Task
		if err := json.NewDecoder(os.Stdin).Decode(&task); err != nil {
			_, _ = os.Stderr.WriteString("decode helper task: " + err.Error())
			os.Exit(2)
		}
		result := resultForTask(task)
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			_, _ = os.Stderr.WriteString("encode helper result: " + err.Error())
			os.Exit(3)
		}
		os.Exit(0)
	case "fail":
		_, _ = os.Stderr.WriteString("do-not-leak")
		os.Exit(7)
	}
	os.Exit(m.Run())
}

type fakeRunner struct {
	request  AgentRequest
	response AgentResponse
	err      error
	called   bool
}

func (r *fakeRunner) Run(_ context.Context, request AgentRequest) (AgentResponse, error) {
	r.called = true
	r.request = AgentRequest{
		Command:        append([]string(nil), request.Command...),
		Dir:            request.Dir,
		Env:            append([]string(nil), request.Env...),
		Stdin:          append([]byte(nil), request.Stdin...),
		MaxOutputBytes: request.MaxOutputBytes,
	}
	return AgentResponse{
		Stdout: append([]byte(nil), r.response.Stdout...),
		Stderr: append([]byte(nil), r.response.Stderr...),
	}, r.err
}

func TestWorkerSendsOneJSONLTaskAndValidatesResult(t *testing.T) {
	task := validProcessTask()
	result := resultForTask(task)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{response: AgentResponse{Stdout: append(encoded, '\n')}}
	worker, err := New([]string{"fake-worker", "--jsonl"}, WithRunner(runner), WithEnv([]string{"MODE=test"}), WithMaxOutputBytes(64<<10))
	if err != nil {
		t.Fatal(err)
	}
	got, err := worker.Execute(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskID != task.TaskID || len(got.ConclusionFacts) != 1 {
		t.Fatalf("result = %+v", got)
	}
	if !runner.called {
		t.Fatal("injected runner was not called")
	}
	if len(runner.request.Command) != 2 || runner.request.Command[1] != "--jsonl" {
		t.Fatalf("runner command = %v", runner.request.Command)
	}
	if len(runner.request.Env) != 1 || runner.request.Env[0] != "MODE=test" {
		t.Fatalf("runner env = %v", runner.request.Env)
	}
	if !bytes.HasSuffix(runner.request.Stdin, []byte("\n")) || bytes.Count(runner.request.Stdin, []byte("\n")) != 1 {
		t.Fatalf("stdin is not one JSONL frame: %q", runner.request.Stdin)
	}
	var decoded workercontract.Task
	if err := json.Unmarshal(bytes.TrimSpace(runner.request.Stdin), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.TaskID != task.TaskID || decoded.IntentID != task.IntentID {
		t.Fatalf("decoded task = %+v", decoded)
	}
}

func TestWorkerStrictlyRejectsMalformedResults(t *testing.T) {
	task := validProcessTask()
	valid, err := json.Marshal(resultForTask(task))
	if err != nil {
		t.Fatal(err)
	}
	var unknown map[string]any
	if err := json.Unmarshal(valid, &unknown); err != nil {
		t.Fatal(err)
	}
	unknown["unexpected"] = true
	unknownJSON, err := json.Marshal(unknown)
	if err != nil {
		t.Fatal(err)
	}
	wrongTask := resultForTask(task)
	wrongTask.TaskID = "different-task"
	wrongJSON, err := json.Marshal(wrongTask)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		output []byte
		limit  int
	}{
		{name: "empty", output: nil},
		{name: "multiple frames", output: append(append(append([]byte(nil), valid...), '\n'), append(valid, '\n')...)},
		{name: "CRLF", output: append(append([]byte(nil), valid...), '\r', '\n')},
		{name: "unknown field", output: unknownJSON},
		{name: "wrong task", output: wrongJSON},
		{name: "oversize", output: valid, limit: 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{response: AgentResponse{Stdout: tc.output}}
			options := []Option{WithRunner(runner)}
			if tc.limit > 0 {
				options = append(options, WithMaxOutputBytes(tc.limit))
			}
			worker, err := New([]string{"fake"}, options...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := worker.Execute(context.Background(), task); err == nil {
				t.Fatal("malformed result was accepted")
			}
		})
	}
}

func TestWorkerRejectsMalformedTaskBeforeCallingRunner(t *testing.T) {
	runner := &fakeRunner{}
	worker, err := New([]string{"fake"}, WithRunner(runner))
	if err != nil {
		t.Fatal(err)
	}
	task := validProcessTask()
	task.SchemaVersion = 99
	if _, err := worker.Execute(context.Background(), task); err == nil {
		t.Fatal("malformed task was accepted")
	}
	if runner.called {
		t.Fatal("runner was called for a malformed task")
	}
}

func TestExecRunnerRunsExternalJSONLProcess(t *testing.T) {
	t.Setenv(helperEnv, "1")
	task := validProcessTask()
	worker, err := New([]string{os.Args[0], "-test.run=TestMain"}, WithRunner(ExecRunner{}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := worker.Execute(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if result.TaskID != task.TaskID || len(result.ConclusionFacts) != 1 {
		t.Fatalf("external result = %+v", result)
	}
}

func TestProcessWorkerConstructionFailsClosed(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("empty command accepted")
	}
	if _, err := New([]string{"worker", "bad\x00arg"}); err == nil {
		t.Fatal("NUL argument accepted")
	}
	if _, err := New([]string{"worker"}, WithRunner(nil)); err == nil {
		t.Fatal("nil runner accepted")
	}
	if _, err := New([]string{"worker"}, WithMaxOutputBytes(0)); err == nil {
		t.Fatal("zero output limit accepted")
	}
}

func TestExecRunnerReportsProcessFailureWithoutLeakingStderr(t *testing.T) {
	worker, err := New([]string{os.Args[0], "-test.run=TestMain"}, WithRunner(ExecRunner{}), WithEnv([]string{helperEnv + "=1"}))
	if err != nil {
		t.Fatal(err)
	}
	task := validProcessTask()
	task.TaskID = ""
	if _, err := worker.Execute(context.Background(), task); err == nil || !strings.Contains(err.Error(), "validate task") {
		t.Fatalf("malformed task error = %v", err)
	}
	runner := ExecRunner{}
	_, err = runner.Run(context.Background(), AgentRequest{
		Command: []string{os.Args[0], "-test.run=TestMain"},
		Env:     []string{helperEnv + "=fail"},
	})
	if err == nil {
		t.Fatal("failing process was accepted")
	}
	if strings.Contains(err.Error(), "do-not-leak") {
		t.Fatalf("runner leaked stderr: %v", err)
	}
}

func validProcessTask() workercontract.Task {
	return workercontract.Task{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        "task-1",
		ProjectID:     "project-1",
		IntentID:      "intent-1",
		PackID:        "pentest",
		PackVersion:   "1",
		Action:        "explore",
		Prompt:        "inspect the authorized target",
		Payload:       json.RawMessage(`{"target":"lab"}`),
		Limits:        workercontract.DefaultLimits(),
	}
}

func resultForTask(task workercontract.Task) workercontract.Result {
	return workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:         "finding",
			Description:  "external worker finding",
			EvidenceRefs: []string{"artifact://external-worker"},
		}},
		Reason: "external worker completed the task",
	}
}

var _ AgentRunner = (*fakeRunner)(nil)
