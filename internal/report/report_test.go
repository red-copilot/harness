package report

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
)

func findingBoard() core.Board {
	return core.Board{
		RunID: "run-1",
		Claims: []core.Claim{
			{ID: "cl-origin", Kind: core.ClaimOrigin, Description: "objective"},
			{
				ID: "cl-finding", Kind: core.ClaimFinding, Description: "/login has no rate limiting",
				ObservationIDs: []string{"att-1:obs:obs-1"}, ArtifactIDs: []string{"sha-a"},
			},
		},
	}
}

func reportInput(verdict *core.VerdictRecord, level core.VerificationLevel) Input {
	return Input{
		Run:      core.RunRecord{ID: "run-1", Phase: core.RunPhaseTerminal, Outcome: core.RunOutcomeSucceeded},
		Board:    findingBoard(),
		Verdict:  verdict,
		Chain:    ChainStatus{OK: true, HeadSeq: 12},
		MinLevel: core.VerifyLevelObserved,
		Level:    level,
		Claims:   []core.ClaimVerdict{{ClaimID: "cl-finding", Level: level, Note: "5/5 replays"}},
	}
}

func TestFindingsConfirmOnlyAtTheRequiredLevel(t *testing.T) {
	confirmed := Findings(reportInput(&core.VerdictRecord{Success: true}, core.VerifyLevelObserved))
	if len(confirmed) != 1 {
		t.Fatalf("findings = %d, want 1 (origin claims are not findings)", len(confirmed))
	}
	if confirmed[0].Status != FindingConfirmed {
		t.Fatalf("status = %q, want confirmed", confirmed[0].Status)
	}
	if confirmed[0].Level != core.VerifyLevelObserved || confirmed[0].LevelName != "observed" {
		t.Fatalf("level = %v/%q", confirmed[0].Level, confirmed[0].LevelName)
	}

	below := Findings(reportInput(&core.VerdictRecord{Success: true}, core.VerifyLevelExecuted))
	if below[0].Status != FindingNeedsReview {
		t.Fatalf("status = %q, want needs_review below the minimum", below[0].Status)
	}

	noVerdict := reportInput(nil, core.VerifyLevelObserved)
	noVerdict.Claims = nil
	if status := Findings(noVerdict)[0].Status; status != FindingNeedsReview {
		t.Fatalf("status = %q without a verdict, want needs_review", status)
	}
}

func TestFindingsWithoutPerClaimEntryNeedReview(t *testing.T) {
	input := reportInput(&core.VerdictRecord{Success: true}, core.VerifyLevelObserved)
	input.Claims = []core.ClaimVerdict{{ClaimID: "cl-other", Level: core.VerifyLevelObserved}}
	findings := Findings(input)
	if len(findings) != 1 {
		t.Fatalf("findings = %d", len(findings))
	}
	if findings[0].Status != FindingNeedsReview {
		t.Fatalf("status = %q, want needs_review when the verdict has no entry for the claim", findings[0].Status)
	}
}

func TestFindingsRequireTraceableEvidence(t *testing.T) {
	input := reportInput(&core.VerdictRecord{Success: true}, core.VerifyLevelObserved)
	input.Board.Claims[1].ArtifactIDs = nil
	if status := Findings(input)[0].Status; status != FindingNeedsReview {
		t.Fatalf("an untraceable finding was %q", status)
	}
}

func TestLevelsFromJournal(t *testing.T) {
	at := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	record, err := core.NewRecord("run-1", 3, core.RecordRunFinalized, at, core.RunFinalizedRecord{
		Outcome: core.OutcomeSucceeded, Usage: core.Usage{}, At: at,
		VerificationLevel: core.VerifyLevelReplayed,
		VerdictClaims:     []core.ClaimVerdict{{ClaimID: "cl-finding", Level: core.VerifyLevelReplayed}},
	}, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	level, claims := LevelsFromJournal([]core.Record{record})
	if level != core.VerifyLevelReplayed {
		t.Fatalf("level = %s", level)
	}
	if len(claims) != 1 || claims[0].ClaimID != "cl-finding" {
		t.Fatalf("claims = %+v", claims)
	}
	if level, claims := LevelsFromJournal(nil); level != core.VerifyLevelNone || claims != nil {
		t.Fatalf("empty journal = %v/%v", level, claims)
	}
	// A pre-level journal decodes to the zero value, not an error.
	old, err := core.NewRecord("run-1", 4, core.RecordRunFinalized, at, core.RunFinalizedRecord{
		Outcome: core.OutcomeFailed, Error: "no goal", At: at,
	}, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if level, claims := LevelsFromJournal([]core.Record{old}); level != core.VerifyLevelNone || claims != nil {
		t.Fatalf("legacy record = %v/%v", level, claims)
	}
}

func TestMarkdownShowsFindingsAndChain(t *testing.T) {
	input := reportInput(&core.VerdictRecord{Success: true, Authority: core.VerdictAuthorityVerifier}, core.VerifyLevelObserved)
	body := string(Markdown(input))
	for _, want := range []string{"## Findings", "cl-finding", "confirmed", "observed", "att-1:obs:obs-1", "sha-a"} {
		if !strings.Contains(body, want) {
			t.Fatalf("markdown missing %q:\n%s", want, body)
		}
	}
	document, err := JSON(input)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Findings []Finding `json:"findings"`
		Level    string    `json:"verification_level"`
		MinLevel string    `json:"min_level_for_success"`
	}
	if err := json.Unmarshal(document, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Findings) != 1 || decoded.Findings[0].Status != FindingConfirmed {
		t.Fatalf("json findings = %+v", decoded.Findings)
	}
	if decoded.Level != "observed" || decoded.MinLevel != "observed" {
		t.Fatalf("json levels = %q/%q", decoded.Level, decoded.MinLevel)
	}
}
