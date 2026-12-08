package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/red-copilot/harness/core"
)

// Explanation answers the only question a failed Run leaves you with: why.
//
// The classifier is deliberately a fixed list rather than free-form analysis.
// A taxonomy that grows a new class per incident stops being comparable, and
// the point of this command is to compare failures across a benchmark.
type Explanation struct {
	RunID    string   `json:"run_id"`
	Outcome  string   `json:"outcome"`
	Class    string   `json:"class"`
	Why      string   `json:"why"`
	Evidence []uint64 `json:"evidence,omitempty"`
	Next     string   `json:"next"`
}

// Classes are the only answers this command will give.
const (
	ClassSolved           = "solved"
	ClassScopeDenied      = "scope_denied"
	ClassNoIntent         = "no_intent"
	ClassAttemptFailed    = "attempt_failed"
	ClassNoClaim          = "no_claim"
	ClassVerifierRejected = "verifier_rejected"
	ClassBudget           = "budget"
	ClassStagnated        = "stagnated"
	ClassCleanup          = "cleanup"
	ClassUnknown          = "unknown"
)

// Explain classifies one Run from its journal alone.
func Explain(runID string, records []core.Record) Explanation {
	counts := map[core.RecordType]int{}
	first := map[core.RecordType]uint64{}
	var (
		attemptError   string
		finalError     string
		outcome        string
		verifierFailed bool
		finding        bool
		deniedReason   string
		cleanupError   string
		progress       string
	)
	for _, record := range records {
		counts[record.Type]++
		if _, ok := first[record.Type]; !ok {
			first[record.Type] = record.Seq
		}
		switch record.Type {
		case core.RecordIntentDenied, core.RecordAttemptFailed, core.RecordClaimCreated,
			core.RecordRunFinalized, core.RecordCleanupFailed, core.RecordObjectivePartial:
		default:
			// Observation and artifact payloads can be large, and nothing here
			// reads them.
			continue
		}
		payload, err := core.DecodeRecord(record)
		if err != nil {
			continue
		}
		switch typed := payload.(type) {
		case core.IntentDeniedRecord:
			if deniedReason == "" {
				deniedReason = typed.Reason
			}
		case core.AttemptFailedRecord:
			if attemptError == "" {
				attemptError = typed.Error
			}
		case core.ClaimCreatedRecord:
			if typed.Claim.Kind == core.ClaimFinding {
				finding = true
			}
		case core.ObjectivePartialRecord:
			progress = fmt.Sprintf("%d/%d", typed.Accepted, typed.Total)
		case core.RunFinalizedRecord:
			outcome = string(typed.Outcome)
			finalError = typed.Error
			if outcome != string(core.OutcomeSucceeded) && strings.Contains(finalError, "verifier") {
				verifierFailed = true
			}
		case core.CleanupFailedRecord:
			cleanupError = typed.Error
		}
	}

	explanation := Explanation{RunID: runID, Outcome: outcome}
	switch {
	case outcome == string(core.OutcomeSucceeded):
		explanation.Class = ClassSolved
		explanation.Why = "the Run proved its objective"
		explanation.Next = "nothing to fix"
	case counts[core.RecordIntentDenied] > 0 && counts[core.RecordAttemptStarted] == 0:
		explanation.Class = ClassScopeDenied
		explanation.Why = "every proposed Intent was refused before it ran: " + deniedReason
		explanation.Evidence = []uint64{first[core.RecordIntentDenied]}
		explanation.Next = "check the ScopeManifest against the target address and intent class"
	case counts[core.RecordAttemptFailed] > 0:
		explanation.Class = ClassAttemptFailed
		if index := strings.IndexByte(attemptError, ':'); index > 0 {
			explanation.Class = ClassAttemptFailed + ":" + strings.TrimSpace(attemptError[:index])
		}
		explanation.Why = attemptError
		explanation.Evidence = nonZero(first[core.RecordAttemptFailed], first[core.RecordObservationCreated])
		explanation.Next = nextForAttemptError(attemptError)
	case counts[core.RecordAttemptStarted] > 0 && counts[core.RecordObservationCreated] == 0:
		explanation.Class = ClassNoClaim
		explanation.Why = "attempts ran but produced no archived observation"
		explanation.Evidence = []uint64{first[core.RecordAttemptStarted]}
		explanation.Next = "the explore report is missing evidence files or a claim"
	case verifierFailed:
		explanation.Class = ClassVerifierRejected
		explanation.Why = "the verifier rejected the evidence"
		explanation.Evidence = []uint64{first[core.RecordVerifierCompleted]}
		explanation.Next = "show the verifier the artefact it expects, or raise the verification level"
	case counts[core.RecordReasonCompleted] > 0 && counts[core.RecordIntentProposed] == 0 && !finding:
		explanation.Class = ClassNoIntent
		explanation.Why = "the planner completed rounds without proposing any Intent"
		explanation.Evidence = []uint64{first[core.RecordReasonCompleted]}
		explanation.Next = "check free slots, the objective wording and the planner prompt"
	case outcome == string(core.OutcomeStagnated):
		explanation.Class = ClassStagnated
		explanation.Why = "the board stopped growing and the planner stopped proposing"
		explanation.Evidence = []uint64{first[core.RecordRunFinalized]}
		explanation.Next = "look for repeated actions; the Run needs a different direction, not more turns"
	case outcome == string(core.OutcomeTimedOut) || strings.Contains(finalError, "wall time"):
		explanation.Class = ClassBudget
		explanation.Why = "the Run hit its wall-clock budget"
		explanation.Next = "raise the budget or reduce per-attempt cost"
	case cleanupError != "" && familyOf(finalError) == "":
		explanation.Class = ClassCleanup
		explanation.Why = cleanupError
		explanation.Next = "infrastructure: teardown failed, the result itself is not a capability signal"
	default:
		explanation.Class = ClassUnknown
		explanation.Why = finalError
		explanation.Next = "add the missing journal event rather than guessing"
	}
	if progress != "" {
		explanation.Why += fmt.Sprintf(" (partial credit %s)", progress)
	}
	explanation.Why = oneLine(explanation.Why)
	explanation.Next = oneLine(explanation.Next)
	return explanation
}

// oneLine keeps a journal error readable in a table: multiline errors used to
// push the rest of the report off the screen.
func oneLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	return text
}

func nextForAttemptError(text string) string {
	switch {
	case strings.Contains(text, "fact_provenance"):
		return "archive the cited file in the same observation; facts without it are dropped"
	case strings.Contains(text, "duplicate artifact"):
		return "the same file was archived twice for one attempt; dedupe the evidence list"
	case strings.Contains(text, "no claim"):
		return "the executor concluded without a finding or negative claim"
	case strings.Contains(text, "tool"):
		return "raise the tool-call budget or split the Intent"
	default:
		return "read the attempt error and the events before it"
	}
}

// familyOf strips the volatile part of an error so failures group together.
func familyOf(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, ':'); index > 0 {
		return text[:index]
	}
	return text
}

// Summarize aggregates explanations by class, most common first.
func Summarize(explanations []Explanation) [][2]any {
	counts := map[string]int{}
	for _, explanation := range explanations {
		counts[explanation.Class]++
	}
	type row struct {
		class string
		count int
	}
	rows := make([]row, 0, len(counts))
	for class, count := range counts {
		rows = append(rows, row{class, count})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].count == rows[j].count {
			return rows[i].class < rows[j].class
		}
		return rows[i].count > rows[j].count
	})
	out := make([][2]any, 0, len(rows))
	for _, item := range rows {
		out = append(out, [2]any{item.class, item.count})
	}
	return out
}

// nonZero drops sequence numbers that were never observed.
func nonZero(values ...uint64) []uint64 {
	out := make([]uint64, 0, len(values))
	for _, value := range values {
		if value != 0 {
			out = append(out, value)
		}
	}
	return out
}
