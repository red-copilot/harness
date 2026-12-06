package contract

import (
	"context"
	"encoding/json"
	"testing"
)

func validTask() Task {
	return Task{
		SchemaVersion: SchemaVersion,
		TaskID:        "task-1",
		ProjectID:     "p-1",
		IntentID:      "i-1",
		PackID:        "synthetic",
		PackVersion:   "1",
		Action:        "scan",
		Prompt:        "perform the scan",
		Payload:       json.RawMessage(`{"target":"lab"}`),
		Limits:        DefaultLimits(),
	}
}

func TestTaskAndResultValidation(t *testing.T) {
	task := validTask()
	if err := task.Validate(); err != nil {
		t.Fatal(err)
	}
	result := Result{
		SchemaVersion: SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []FactProposal{{
			Kind:         "finding",
			Description:  "found service",
			EvidenceRefs: []string{"artifact://1"},
		}},
		GoalCandidate: &GoalCandidate{Description: "goal may be met", EvidenceRefs: []string{"artifact://1"}},
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}

	tooMany := result
	tooMany.ConclusionFacts = []FactProposal{
		{Kind: "finding", Description: "1"},
		{Kind: "finding", Description: "2"},
	}
	task.Limits.MaxFacts = 2
	if err := tooMany.ValidateFor(task); err == nil {
		t.Fatal("fact limit was not enforced")
	}

	failed := result
	failed.Error = &Error{Code: "worker_failed", Message: "boom"}
	if err := failed.ValidateFor(task); err == nil {
		t.Fatal("failed result with proposals was accepted")
	}
	failed.ConclusionFacts = nil
	failed.GoalCandidate = nil
	if err := failed.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
}

func TestMockWorkerRecordsTasksAndReturnsScriptedResult(t *testing.T) {
	mock := NewMock(func(ctx context.Context, task Task) (Result, error) {
		return Result{
			SchemaVersion: SchemaVersion,
			TaskID:        task.TaskID,
			ConclusionFacts: []FactProposal{{
				Kind:        "finding",
				Description: "mock result",
			}},
		}, nil
	})
	task := validTask()
	result, err := mock.Execute(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}
	tasks := mock.Tasks()
	if len(tasks) != 1 || tasks[0].TaskID != task.TaskID {
		t.Fatalf("recorded tasks = %+v", tasks)
	}
}
