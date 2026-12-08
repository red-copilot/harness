package report_test

import (
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/internal/report"
)

type entry struct {
	kind    core.RecordType
	payload any
}

func records(t *testing.T, entries ...entry) []core.Record {
	t.Helper()
	out := make([]core.Record, 0, len(entries))
	for index, item := range entries {
		record, err := core.NewRecord("run-1", uint64(index+1), item.kind, time.Unix(1_700_000_000, 0).UTC(), item.payload, strings.Repeat("0", 64))
		if err != nil {
			t.Fatalf("record %d: %v", index, err)
		}
		out = append(out, record)
	}
	return out
}

// TestExplainNamesTheFailureNotTheTeardown is the promise of the command: a Run
// that ended in an attempt error must be explained by that error, even when the
// journal also carries teardown noise.
func TestExplainNamesTheFailureNotTheTeardown(t *testing.T) {
	journal := records(t,
		entry{core.RecordAttemptStarted, core.AttemptStartedRecord{Attempt: core.IntentAttempt{ID: "a-1", IntentID: "i-1"}}},
		entry{core.RecordAttemptFailed, core.AttemptFailedRecord{AttemptID: "a-1", Error: "context deadline exceeded"}},
		entry{core.RecordCleanupFailed, core.CleanupFailedRecord{Error: "abort session executor-1: pi exited"}},
		entry{core.RecordRunFinalized, core.RunFinalizedRecord{Outcome: core.OutcomeFailed, Error: "abort session executor-1: pi exited"}},
	)
	explanation := report.Explain("run-1", journal)
	if explanation.Class != report.ClassAttemptFailed {
		t.Fatalf("class = %s, want %s", explanation.Class, report.ClassAttemptFailed)
	}
	if !strings.Contains(explanation.Why, "deadline exceeded") {
		t.Fatalf("why = %q, want the attempt error", explanation.Why)
	}
	if strings.Contains(explanation.Why, "abort") {
		t.Fatal("teardown noise explained the run")
	}
	if len(explanation.Evidence) == 0 {
		t.Fatal("no evidence sequence recorded")
	}
}

// TestExplainSeparatesScopeFromCapability keeps the first triage question
// answerable: was the work refused, or did it fail?
func TestExplainSeparatesScopeFromCapability(t *testing.T) {
	journal := records(t,
		entry{core.RecordIntentDenied, core.IntentDeniedRecord{IntentID: "i-1", Reason: "out_of_scope"}},
		entry{core.RecordIntentAbandoned, core.IntentAbandonedRecord{IntentID: "i-1", Reason: "out_of_scope"}},
		entry{core.RecordRunFinalized, core.RunFinalizedRecord{Outcome: core.OutcomeStagnated}},
	)
	explanation := report.Explain("run-1", journal)
	if explanation.Class != report.ClassScopeDenied {
		t.Fatalf("class = %s, want %s", explanation.Class, report.ClassScopeDenied)
	}
	if !strings.Contains(explanation.Next, "ScopeManifest") {
		t.Fatalf("next = %q", explanation.Next)
	}
}

func TestExplainRecognisesSuccess(t *testing.T) {
	journal := records(t,
		entry{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: core.Claim{ID: "c-1", RunID: "run-1", Kind: core.ClaimFinding}}},
		entry{core.RecordRunFinalized, core.RunFinalizedRecord{Outcome: core.OutcomeSucceeded}},
	)
	if explanation := report.Explain("run-1", journal); explanation.Class != report.ClassSolved {
		t.Fatalf("class = %s", explanation.Class)
	}
}

func TestSummarizeIsOrderedByFrequency(t *testing.T) {
	rows := report.Summarize([]report.Explanation{
		{Class: report.ClassNoIntent}, {Class: report.ClassNoIntent},
		{Class: report.ClassBudget},
	})
	if len(rows) != 2 || rows[0][0] != report.ClassNoIntent {
		t.Fatalf("rows = %v", rows)
	}
}
