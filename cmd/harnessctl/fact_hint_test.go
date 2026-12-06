package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
)

func TestFactHintCreateRequiredFlagAndShapeValidation(t *testing.T) {
	options := globalOptions{server: "http://harness.test", token: "token", json: true}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "fact project required",
			args: []string{"project", "fact", "create", "--kind", "finding", "--description", "evidence"},
			want: "--project is required",
		},
		{
			name: "fact kind required",
			args: []string{"project", "fact", "create", "--project", "p-1", "--description", "evidence"},
			want: "--kind is required",
		},
		{
			name: "fact description required",
			args: []string{"project", "fact", "create", "--project", "p-1", "--kind", "finding"},
			want: "--description is required",
		},
		{
			name: "fact payload must be JSON",
			args: []string{"project", "fact", "create", "--project", "p-1", "--kind", "finding", "--description", "evidence", "--payload-json", "{"},
			want: "--payload-json must be valid JSON",
		},
		{
			name: "fact duplicate evidence rejected",
			args: []string{"project", "fact", "create", "--project", "p-1", "--kind", "finding", "--description", "evidence", "--evidence-ref", "artifact://same", "--evidence-ref", "artifact://same"},
			want: "duplicated",
		},
		{
			name: "fact blank evidence rejected",
			args: []string{"project", "fact", "create", "--project", "p-1", "--kind", "finding", "--description", "evidence", "--evidence-ref", " "},
			want: "fact evidence ref is required",
		},
		{
			name: "fact expected revision must be positive",
			args: []string{"project", "fact", "create", "--project", "p-1", "--kind", "finding", "--description", "evidence", "--expected-revision", "0"},
			want: "--expected-revision must be a positive integer",
		},
		{
			name: "hint project required",
			args: []string{"project", "hint", "create", "--body", "try again"},
			want: "--project is required",
		},
		{
			name: "hint body required",
			args: []string{"project", "hint", "create", "--project", "p-1"},
			want: "--body is required",
		},
		{
			name: "hint expected revision must be positive",
			args: []string{"project", "hint", "create", "--project", "p-1", "--body", "try again", "--expected-revision", "-1"},
			want: "--expected-revision must be a positive integer",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := runCLIWithOptions(context.Background(), options, test.args, &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestFactHintCompleteReopenVerifyExportEndToEnd(t *testing.T) {
	pack := pentest.New()
	tokens := []v6config.Token{
		{Token: consumerToken, Actor: "consumer-1", Role: protocol.RoleConsumer},
		{Token: adminToken, Actor: "admin-1", Role: protocol.RoleAdmin},
	}
	store, api := startV6TestServerWithRule(t, tokens, pack.GoalRule())
	tokenFile := writeTokenFile(t, tokens)
	options := testGlobalOptions(tokenFile, api)

	created := runJSONCommand(t, options,
		"project", "create",
		"--origin", "authorized origin",
		"--goal", "find evidence",
		"--target-id", "target-1",
		"--target-description", "authorized lab",
	)
	projectID := created.ProjectID

	fact := runJSONCommand(t, options,
		"project", "fact", "create",
		"--project", projectID,
		"--kind", string(corev6.FactFinding),
		"--description", "consumer-authored finding",
		"--evidence-ref", "artifact://consumer/finding",
		"--payload-json", `{"confidence":"high"}`,
		"--command-id", "fact-1",
		"--expected-revision", strconv.FormatUint(created.Revision, 10),
	)
	if fact.Revision <= created.Revision {
		t.Fatalf("fact result = %+v", fact)
	}

	factsOut, factsErr := runJSONRead(t, options, "project", "facts", "--project", projectID)
	var facts []protocol.FactView
	if err := json.Unmarshal(factsOut, &facts); err != nil {
		t.Fatalf("decode facts: %v output=%s stderr=%s", err, factsOut, factsErr)
	}
	var finding protocol.FactView
	for _, candidate := range facts {
		if candidate.Kind == corev6.FactFinding && candidate.Description == "consumer-authored finding" {
			finding = candidate
			break
		}
	}
	if finding.ID == "" {
		t.Fatalf("finding not returned by project facts; facts=%+v", facts)
	}
	if finding.AssertedBy != "consumer-1" {
		t.Fatalf("finding asserted_by = %q", finding.AssertedBy)
	}
	if len(finding.EvidenceRefs) != 1 || finding.EvidenceRefs[0] != "artifact://consumer/finding" {
		t.Fatalf("finding evidence = %+v", finding.EvidenceRefs)
	}
	var payload map[string]string
	if err := json.Unmarshal(finding.Payload, &payload); err != nil {
		t.Fatalf("decode finding payload: %v", err)
	}
	if len(payload) != 1 || payload["confidence"] != "high" {
		t.Fatalf("finding payload = %s", finding.Payload)
	}

	hint := runJSONCommand(t, options,
		"project", "hint", "create",
		"--project", projectID,
		"--body", "operator guidance",
		"--command-id", "hint-1",
		"--expected-revision", strconv.FormatUint(fact.Revision, 10),
	)
	if hint.Revision <= fact.Revision {
		t.Fatalf("hint result = %+v", hint)
	}
	hintsOut, hintsErr := runJSONRead(t, options, "project", "hints", "--project", projectID)
	var hints []protocol.HintView
	if err := json.Unmarshal(hintsOut, &hints); err != nil {
		t.Fatalf("decode hints: %v output=%s stderr=%s", err, hintsOut, hintsErr)
	}
	if len(hints) != 1 || hints[0].Body != "operator guidance" || hints[0].Author != "consumer-1" {
		t.Fatalf("hints = %+v", hints)
	}

	completed := runJSONCommand(t, options,
		"project", "complete",
		"--project", projectID,
		"--cited-fact", finding.ID,
		"--reason", "consumer accepted finding",
		"--command-id", "complete-1",
		"--expected-revision", strconv.FormatUint(hint.Revision, 10),
	)
	if completed.Revision <= hint.Revision {
		t.Fatalf("complete result = %+v", completed)
	}
	reopened := runJSONCommand(t, options,
		"project", "reopen",
		"--project", projectID,
		"--feedback", "external correction",
		"--reason", "consumer reopened the graph",
		"--evidence-ref", "artifact://consumer/feedback",
		"--command-id", "reopen-1",
		"--expected-revision", strconv.FormatUint(completed.Revision, 10),
	)
	if reopened.Revision <= completed.Revision {
		t.Fatalf("reopen result = %+v", reopened)
	}

	intentsOut, intentsErr := runJSONRead(t, options, "project", "intents", "--project", projectID)
	var intents []protocol.IntentView
	if err := json.Unmarshal(intentsOut, &intents); err != nil {
		t.Fatalf("decode intents: %v output=%s stderr=%s", err, intentsOut, intentsErr)
	}
	if len(intents) < 2 {
		t.Fatalf("intents after complete/reopen = %+v", intents)
	}

	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Project.Status != corev6.ProjectActive || projection.Project.ReopenCount != 1 {
		t.Fatalf("project after reopen = %+v", projection.Project)
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}

	verifyOut, verifyErr := runJSONRead(t, options, "project", "verify", "--project", projectID)
	var verification struct {
		ProjectID string `json:"project_id"`
		Valid     bool   `json:"valid"`
	}
	if err := json.Unmarshal(verifyOut, &verification); err != nil {
		t.Fatalf("decode verify: %v output=%s stderr=%s", err, verifyOut, verifyErr)
	}
	if verification.ProjectID != projectID || !verification.Valid {
		t.Fatalf("verification = %+v", verification)
	}

	exportOut, exportErr := runJSONRead(t, options, "project", "export", "--project", projectID, "--format", "json")
	if !bytes.Contains(exportOut, []byte(projectID)) || !bytes.Contains(exportOut, []byte(`"reopen_count": 1`)) {
		t.Fatalf("export output=%s stderr=%s", exportOut, exportErr)
	}
}

func runJSONRead(t *testing.T, options globalOptions, args ...string) ([]byte, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := runCLIWithOptions(context.Background(), options, args, &stdout, &stderr); err != nil {
		t.Fatalf("command %v err=%v stdout=%s stderr=%s", args, err, stdout.String(), stderr.String())
	}
	return stdout.Bytes(), stderr.String()
}
