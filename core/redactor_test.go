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

func TestRedactorHandlesEveryRegisteredSecretLength(t *testing.T) {
	r := NewRedactor("abc")
	if got := r.Redact("prefix abc suffix"); strings.Contains(got, "abc") {
		t.Fatalf("short registered secret was not redacted: %q", got)
	}
	if !r.Contains("prefix abc suffix") {
		t.Fatal("short registered secret was not detected")
	}
}
