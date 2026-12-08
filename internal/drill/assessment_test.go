package drill

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

func TestAssessmentRejectsUnverifiableEvidence(t *testing.T) {
	s, err := selectScenario("alert-observed")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, content, errorText string
		mutate                   func(*core.Artifact)
	}{
		{name: "missing", errorText: "read archived drill telemetry"},
		{name: "changed bytes", content: `{"alert_seconds":[13]}`, errorText: "digest mismatch"},
		{name: "changed manifest", content: s.fixture, errorText: "does not match", mutate: func(a *core.Artifact) { a.SHA256 = strings.Repeat("0", 64) }},
		{name: "invalid attempt", content: s.fixture, errorText: "invalid attempt id", mutate: func(a *core.Artifact) { a.AttemptID = "../outside" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sha := engine.ArtifactContentID([]byte(s.fixture))
			artifact := core.Artifact{ID: sha, SHA256: sha, Name: artifactName, Size: int64(len(s.fixture)), RunID: "run-1", AttemptID: "attempt-1"}
			if tc.content != "" {
				parent := filepath.Join(dir, sha[:2], sha, artifact.AttemptID)
				if err := os.MkdirAll(parent, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(parent, artifactName), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mutate != nil {
				tc.mutate(&artifact)
			}
			manifest, err := json.Marshal(map[string][]core.Artifact{"artifacts": {artifact}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600); err != nil {
				t.Fatal(err)
			}
			verdict, err := (assessment{scenario: s}).Verify(context.Background(), core.VerifyRequest{
				RunID: artifact.RunID, Task: core.Task{ID: s.id}, Target: core.TargetBinding{TargetID: targetID}, EvidenceDir: dir,
			})
			if err == nil || !strings.Contains(err.Error(), tc.errorText) || verdict.Success {
				t.Fatalf("verdict = %+v, err = %v, want %q", verdict, err, tc.errorText)
			}
		})
	}
}
