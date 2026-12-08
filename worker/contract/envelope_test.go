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

func TestIntentProposalValidation(t *testing.T) {
	task := validTask()
	task.Action = "reason"
	plan := FactProposal{Kind: "plan", Description: "choose the next scan"}
	proposal := IntentProposal{
		From:      []string{"f-1"},
		Kind:      "explore",
		Action:    "scan",
		Rationale: "the scan result opens one bounded direction",
	}
	result := Result{
		SchemaVersion:   SchemaVersion,
		TaskID:          task.TaskID,
		ConclusionFacts: []FactProposal{plan},
		IntentProposals: []IntentProposal{proposal},
	}
	if err := result.ValidateFor(task); err != nil {
		t.Fatal(err)
	}

	badKind := result
	badKind.IntentProposals = []IntentProposal{proposal}
	badKind.IntentProposals[0].Kind = "reason"
	if err := badKind.ValidateFor(task); err == nil {
		t.Fatal("non-explore proposal was accepted")
	}

	noSource := result
	noSource.IntentProposals = []IntentProposal{proposal}
	noSource.IntentProposals[0].From = nil
	if err := noSource.ValidateFor(task); err == nil {
		t.Fatal("proposal without a source was accepted")
	}

	overPriority := result
	overPriority.IntentProposals = []IntentProposal{proposal}
	priority := 99
	overPriority.IntentProposals[0].Priority = &priority
	if err := overPriority.ValidateFor(task); err == nil {
		t.Fatal("proposal above the planner priority cap was accepted")
	}

	tooMany := result
	tooMany.IntentProposals = make([]IntentProposal, MaxIntentProposals+1)
	for i := range tooMany.IntentProposals {
		tooMany.IntentProposals[i] = proposal
	}
	if err := tooMany.ValidateFor(task); err == nil {
		t.Fatal("proposal count limit was not enforced")
	}

	failed := result
	failed.Error = &Error{Code: "worker_failed", Message: "boom"}
	if err := failed.ValidateFor(task); err == nil {
		t.Fatal("failed result with intent proposals was accepted")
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
