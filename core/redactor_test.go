package core

import (
	"encoding/json"
	"strings"
	"testing"
)

// A CTF flag is the Run's deliverable, not a secret to scrub: erasing it made
// archived evidence useless to the Verifier and the graph could never cite it.
func TestRedactorKeepsFlagLikeEvidence(t *testing.T) {
	r := NewRedactor()
	const evidence = "GET /download.php?id=../../flag.txt -> flag{abc123}"
	if got := r.Redact(evidence); got != evidence {
		t.Fatalf("flag-shaped evidence was altered: %q", got)
	}
	if r.Contains(evidence) {
		t.Fatal("a bare flag must not be treated as a secret")
	}
}

func TestRedactorStillRedactsRegisteredSecrets(t *testing.T) {
	r := NewRedactor("oc_sk_abc123")
	if got := r.Redact("Authorization: Bearer oc_sk_abc123"); strings.Contains(got, "oc_sk_abc123") {
		t.Fatalf("registered secret survived: %q", got)
	}
}

func TestRedactJSONPreservesStructure(t *testing.T) {
	r := NewRedactor("supersecret")
	got := r.RedactJSON([]byte(`{"outer":{"token":"supersecret"},"flag":"flag{abc}"}`))
	// The flag is evidence, so it must survive redaction intact.
	if strings.Contains(string(got), "supersecret") || !strings.Contains(string(got), "flag{abc}") {
		t.Fatalf("secret remained: %s", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, got)
	}
}

func TestRedactJSONRedactsObjectKeysAndHandlesCollisions(t *testing.T) {
	r := NewRedactor("supersecret")
	got := r.RedactJSON([]byte(`{"supersecret":"value","[REDACTED]":"existing"}`))
	if strings.Contains(string(got), "supersecret") {
		t.Fatalf("secret remained in JSON key: %s", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, got)
	}
	if len(payload) != 2 {
		t.Fatalf("collision lost a key: %s", got)
	}
	if payload[RedactedValue] != "existing" || payload[RedactedValue+"#2"] != "value" {
		t.Fatalf("unexpected collision result: %s", got)
	}
}

func TestContainsDetectsKnownSecret(t *testing.T) {
	r := NewRedactor("supersecret")
	if !r.Contains("prefix supersecret suffix") {
		t.Fatal("known secret not detected")
	}
	if !r.Contains("token=abc") {
		t.Fatal("secret-like pattern not detected")
	}
}

func TestRedactRunResultRedactsTextButPreservesIDsAndInput(t *testing.T) {
	const secret = "oc_sk_runresult"
	r := NewRedactor(secret)
	verdict := &Verdict{
		Authority: VerdictAuthorityVerifier, Success: true,
		Message:  "leaked " + secret,
		Evidence: json.RawMessage(`{"token":"` + secret + `","flag":"flag{keep}"}`),
	}
	result := RunResult{
		RunID:   "run-1",
		Verdict: verdict,
		Claims: []Claim{{
			ID: "claim-1", RunID: "run-1", TaskID: "task-1", Kind: ClaimFinding,
			Description: "found " + secret, ObservationIDs: []string{"obs-1"}, ArtifactIDs: []string{"art-1"},
		}},
		Intents: []Intent{{ID: "intent-1", RunID: "run-1", Description: "probe " + secret, Error: "err " + secret,
			FromClaimIDs: []string{"claim-1"}, AttemptIDs: []string{"attempt-1"}}},
		Attempts: []IntentAttempt{{ID: "attempt-1", RunID: "run-1", IntentID: "intent-1",
			Conclusion: "concluded " + secret, Error: "err " + secret}},
		Observations: []Observation{{
			ID: "obs-1", RunID: "run-1", IntentID: "intent-1", AttemptID: "attempt-1",
			Summary: "summary " + secret, Target: "target " + secret,
			Evidence: []Artifact{{ID: "art-1", RunID: "run-1", AttemptID: "attempt-1", Name: "name " + secret, MediaType: "type " + secret, SHA256: strings.Repeat("a", 64)}},
		}},
		Artifacts: []Artifact{{ID: "art-1", RunID: "run-1", AttemptID: "attempt-1", Name: "name " + secret, MediaType: "type " + secret, SHA256: strings.Repeat("a", 64)}},
		Error:     "terminal " + secret,
	}

	out := RedactRunResult(r, result)
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal redacted result: %v", err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatalf("secret survived redaction: %s", encoded)
	}
	if !strings.Contains(string(out.Verdict.Evidence), "flag{keep}") {
		t.Fatalf("flag-shaped evidence was altered: %s", out.Verdict.Evidence)
	}
	if out.RunID != "run-1" || out.Verdict.Authority != VerdictAuthorityVerifier ||
		out.Claims[0].ID != "claim-1" || out.Intents[0].ID != "intent-1" ||
		out.Attempts[0].ID != "attempt-1" || out.Observations[0].ID != "obs-1" ||
		out.Artifacts[0].SHA256 != strings.Repeat("a", 64) {
		t.Fatalf("code-assigned identifiers were altered: %+v", out)
	}
	// The input and the board slices it aliases must be untouched.
	if !strings.Contains(result.Verdict.Message, secret) || !strings.Contains(result.Claims[0].Description, secret) ||
		!strings.Contains(result.Observations[0].Summary, secret) || result.Claims[0].ObservationIDs[0] != "obs-1" {
		t.Fatalf("input RunResult was mutated: %+v", result)
	}
}

func TestRedactorHandlesEveryRegisteredSecretLength(t *testing.T) {
	r := NewRedactor("abc")
	if got := r.Redact("prefix abc suffix"); strings.Contains(got, "abc") {
		t.Fatalf("short registered secret was not redacted: %q", got)
	}
	if !r.Contains("prefix abc suffix") {
		t.Fatal("short registered secret was not detected")
	}
}
