package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/store/sqlite"
)

func TestDrillPersistsOfflineAssessment(t *testing.T) {
	for _, tc := range []struct{ scenario, decision string }{
		{"alert-observed", "pass"},
		{"alert-missing", "missed_alert"},
		{"unexpected-alert", "unexpected_alert"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "harness.db")
			var out, stderr bytes.Buffer
			if code := Main([]string{"drill", "--scenario", tc.scenario, "--db", path}, &out, &stderr); code != 0 {
				t.Fatalf("exit = %d, stderr = %s", code, &stderr)
			}
			var result core.RunResult
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Phase != core.PhaseTerminal || result.Outcome != core.OutcomeSucceeded || result.Verdict == nil || !result.Verdict.Success || result.Verdict.Authority != core.VerdictAuthorityVerifier {
				t.Fatalf("expected completed assessment, got %+v", result)
			}
			if len(result.Artifacts) != 1 || len(result.Observations) != 1 || len(result.Attempts) != 1 || result.Usage.ModelCalls != 0 || result.Usage.ToolCalls != 0 {
				t.Fatalf("expected one offline evidence chain, got %+v", result)
			}
			var evidence struct {
				Scenario string `json:"scenario"`
				Rule     string `json:"rule"`
				SHA256   string `json:"sha256"`
				Decision string `json:"decision"`
			}
			if err := json.Unmarshal(result.Verdict.Evidence, &evidence); err != nil {
				t.Fatal(err)
			}
			if evidence.Scenario != tc.scenario || evidence.Rule == "" || evidence.SHA256 != result.Artifacts[0].SHA256 || evidence.Decision != tc.decision {
				t.Fatalf("evidence = %+v, want decision %s bound to the archive", evidence, tc.decision)
			}
			base, err := sqlite.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = base.Close() })
			bridge := sqlite.NewV4Bridge(base)
			if err := bridge.VerifyChain(ctx, result.RunID); err != nil {
				t.Fatal(err)
			}
			restored, err := bridge.Replay(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if restored.State.Outcome != result.Outcome || restored.Manifest.Task.ID != tc.scenario || restored.Manifest.Verifier.ConfigDigest == "" || len(restored.Board.Artifacts) != 1 || restored.Board.Artifacts[0].SHA256 != evidence.SHA256 {
				t.Fatalf("unexpected replay: %+v", restored)
			}
			verdict, err := bridge.Verdict(ctx, result.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if verdict == nil || verdict.Authority != result.Verdict.Authority || verdict.Success != result.Verdict.Success || verdict.Message != result.Verdict.Message {
				t.Fatalf("reloaded verdict = %+v, want %+v", verdict, result.Verdict)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, result.Verdict.Evidence); err != nil || !bytes.Equal(compact.Bytes(), verdict.Evidence) {
				t.Fatalf("reloaded evidence = %s, want %s (compact error: %v)", verdict.Evidence, result.Verdict.Evidence, err)
			}
			out.Reset()
			if err := runsShow([]string{"--db", path, "--id", result.RunID, "--json", "--verdict"}, &out, &stderr); err != nil {
				t.Fatal(err)
			}
			var show struct {
				Verdict *core.Verdict `json:"verdict"`
			}
			if err := json.Unmarshal(out.Bytes(), &show); err != nil || show.Verdict == nil || show.Verdict.Message != verdict.Message {
				t.Fatalf("runs show output = %s, err = %v", &out, err)
			}
		})
	}
}

func TestDrillRejectsUnknownScenarioBeforeCreatingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.db")
	var out, stderr bytes.Buffer
	if code := Main([]string{"drill", "--scenario", "../unknown.json", "--db", path}, &out, &stderr); code == 0 {
		t.Fatal("unknown scenario was accepted")
	}
	for _, file := range []string{path, path + ".lock"} {
		if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stat %s: got %v, want not exist", filepath.Base(file), err)
		}
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected result: %s", &out)
	}
}
