package core_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
)

// legacyV5Manifest is the canonical encoding a Run manifest had before the
// scope and verification policy existed. It is pinned because the manifest
// digest is the genesis prev_hash of the journal: if a later field is added
// without omitempty, every stored Run stops replaying with ErrCorruptJournal.
const legacyV5Manifest = `{"schema_version":5,"run_id":"run-legacy","task":{"id":"task-1","objective":"find the flag"},"target":{"id":"target-1","addresses":["10.0.0.1:80"],"isolation":"caller_managed"},"policy":{"budget":{},"exploration":{"max_total_intents":20,"max_attempts_per_intent":3,"max_tool_calls_per_attempt":20,"max_wall_time_per_attempt":600000000000,"max_concurrent_attempts":1,"conclude_timeout":90000000000,"stagnation_rounds":3,"max_reasoner_tool_calls":4,"max_reasoner_wall_time":120000000000,"max_reasoner_failures":3,"planner_heartbeat":90000000000,"settle_grace":20000000000,"max_authority_observe_failures":3,"engine_poll_interval":20000000,"drain_timeout":3000000000,"abort_timeout":5000000000},"context":{"max_board_items":64,"max_board_bytes":65536,"max_claim_bytes":2048,"max_intent_bytes":2048,"max_assistant_bytes":1048576},"evidence":{"max_report_bytes":1048576,"max_evidence_files_per_attempt":16,"max_artifact_bytes":10485760,"max_attempt_artifact_bytes":52428800}},"reasoner":{"id":"reasoner","image":"planner:1","resources":{}},"executor":{"id":"executor","image":"worker:1","resources":{}},"verifier":{"id":"verifier","config_digest":"abc"},"created_at":"2026-12-01T10:00:00Z"}`

const legacyV5ManifestDigest = "b3fa137077661a6df7b4bad5006ecbed04d233fee7411a100e2c857717bb3ee2"

// TestLegacyManifestDigestIsStable is MCL-09's first half: a manifest written by
// the pre-scope code must re-encode byte for byte and keep its digest. Any new
// persisted field that is not a pointer or omitempty breaks this test.
func TestLegacyManifestDigestIsStable(t *testing.T) {
	var manifest core.Manifest
	if err := json.Unmarshal([]byte(legacyV5Manifest), &manifest); err != nil {
		t.Fatalf("decode pinned manifest: %v", err)
	}
	if manifest.Scope != nil {
		t.Fatal("pinned manifest decoded a scope it never had")
	}
	if manifest.Policy.Scope != nil || manifest.Policy.Verification != nil {
		t.Fatal("pinned manifest decoded a policy block it never had")
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("pinned manifest no longer validates: %v", err)
	}
	encoded, err := manifest.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacyV5Manifest {
		t.Fatalf("manifest encoding drifted; stored Runs would stop replaying\n got: %s\nwant: %s", encoded, legacyV5Manifest)
	}
	digest, err := manifest.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digest != legacyV5ManifestDigest {
		t.Fatalf("manifest digest drifted: got %s, want %s", digest, legacyV5ManifestDigest)
	}
}

// TestScopedManifestExtendsTheEnvelope is the positive control: declaring a
// scope must be a visible, digest-changing addition, not a silent one.
func TestScopedManifestExtendsTheEnvelope(t *testing.T) {
	var manifest core.Manifest
	if err := json.Unmarshal([]byte(legacyV5Manifest), &manifest); err != nil {
		t.Fatal(err)
	}
	notAfter := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	manifest.Scope = &core.ScopeManifest{
		ID: "scope-1", AuthorizationRef: "LAB-1",
		CIDRs: []string{"10.0.0.0/24"}, Ports: []int{80},
		AllowedClasses: []core.IntentClass{core.IntentClassInfo},
		NotAfter:       &notAfter,
	}
	manifest.Policy.Scope = &core.ScopePolicy{Required: true}
	manifest.Policy.Verification = &core.VerificationPolicy{MinLevelForSuccess: core.VerifyLevelObserved}

	if err := manifest.Validate(); err != nil {
		t.Fatalf("scoped manifest does not validate: %v", err)
	}
	digest, err := manifest.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digest == legacyV5ManifestDigest {
		t.Fatal("declaring a scope did not change the manifest digest")
	}
	decoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped core.Manifest
	if err := json.Unmarshal(decoded, &roundTripped); err != nil {
		t.Fatal(err)
	}
	if roundTripped.Scope == nil || roundTripped.Scope.ID != "scope-1" {
		t.Fatal("scope did not survive a manifest round trip")
	}
	if roundTripped.Policy.MinLevelForSuccess() != core.VerifyLevelObserved {
		t.Fatal("verification policy did not survive a manifest round trip")
	}
}
