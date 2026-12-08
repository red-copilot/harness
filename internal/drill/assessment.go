package drill

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

type assessment struct{ scenario scenario }

func (a assessment) Verify(ctx context.Context, req core.VerifyRequest) (core.Verdict, error) {
	if err := ctx.Err(); err != nil {
		return core.Verdict{}, err
	}
	if req.Task.ID != a.scenario.id || req.Target.TargetID != targetID {
		return core.Verdict{}, fmt.Errorf("drill verifier binding mismatch")
	}
	root, err := os.OpenRoot(req.EvidenceDir)
	if err != nil {
		return core.Verdict{}, fmt.Errorf("open drill evidence: %w", err)
	}
	defer root.Close()
	var manifest struct {
		Artifacts []core.Artifact `json:"artifacts"`
	}
	manifestBytes, err := readBounded(root, "manifest.json", 16*1024)
	if err != nil {
		return core.Verdict{}, fmt.Errorf("read drill evidence manifest: %w", err)
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return core.Verdict{}, fmt.Errorf("decode drill evidence manifest: %w", err)
	}
	if len(manifest.Artifacts) != 1 {
		return core.Verdict{}, fmt.Errorf("drill requires exactly one archived telemetry artifact")
	}
	artifact := manifest.Artifacts[0]
	want := engine.ArtifactContentID([]byte(a.scenario.fixture))
	if attempt := artifact.AttemptID; !filepath.IsLocal(attempt) || filepath.Base(attempt) != attempt || attempt == "." {
		return core.Verdict{}, fmt.Errorf("drill artifact has an invalid attempt id %q", artifact.AttemptID)
	}
	if artifact.Name != artifactName || artifact.RunID != req.RunID || artifact.SHA256 != want || artifact.ID != want || artifact.Size != int64(len(a.scenario.fixture)) {
		return core.Verdict{}, fmt.Errorf("drill artifact does not match the registered fixture")
	}
	data, err := readBounded(root, filepath.Join(want[:2], want, artifact.AttemptID, artifactName), artifact.Size)
	if err != nil {
		return core.Verdict{}, fmt.Errorf("read archived drill telemetry: %w", err)
	}
	if engine.ArtifactContentID(data) != want {
		return core.Verdict{}, fmt.Errorf("archived drill telemetry digest mismatch")
	}
	var telemetry struct {
		AlertSeconds []int `json:"alert_seconds"`
	}
	if err := json.Unmarshal(data, &telemetry); err != nil {
		return core.Verdict{}, fmt.Errorf("decode drill telemetry: %w", err)
	}
	observed := slices.ContainsFunc(telemetry.AlertSeconds, func(second int) bool {
		return second >= 0 && second <= alertWindow
	})
	decision := "pass"
	switch {
	case a.scenario.expected && !observed:
		decision = "missed_alert"
	case !a.scenario.expected && observed:
		decision = "unexpected_alert"
	}
	evidence, err := json.Marshal(decisionEvidence{
		Scenario: a.scenario.id, Rule: ruleVersion, SHA256: want, Decision: decision,
		WindowSeconds: alertWindow, Expected: a.scenario.expected, Observed: observed,
	})
	if err != nil {
		return core.Verdict{}, fmt.Errorf("encode drill decision: %w", err)
	}
	// Success means the assessment completed, not that the control passed.
	return core.Verdict{Success: true, Message: "Synthetic control assessment: " + decision, Evidence: evidence}, nil
}

// decisionEvidence is the JSON payload embedded in the drill verdict.
type decisionEvidence struct {
	Scenario      string `json:"scenario"`
	Rule          string `json:"rule"`
	SHA256        string `json:"sha256"`
	Decision      string `json:"decision"`
	WindowSeconds int    `json:"window_seconds"`
	Expected      bool   `json:"expected_alert"`
	Observed      bool   `json:"observed_in_window"`
}

func readBounded(root *os.Root, name string, max int64) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, fmt.Errorf("invalid drill evidence file type or size")
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("drill evidence file exceeds size limit")
	}
	return data, nil
}
