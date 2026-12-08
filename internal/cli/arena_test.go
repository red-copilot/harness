package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func arenaFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tasks := filepath.Join(dir, "tasks.yaml")
	list := "- id: t-1\n  prompt: audit the archive\n  targets: [\"10.0.0.7:8080\"]\n- id: t-2\n  prompt: audit the service\n"
	if err := os.WriteFile(tasks, []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "arena.yaml")
	body := "apiVersion: arena/v1\nkind: file\nfile: {tasks: " + tasks + ", results: " + filepath.Join(dir, "out.jsonl") + "}\nbudget: {task_seconds: 900, concurrency: 2}\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return config
}

// TestArenaProbeReportsWhatTheConfigDeclares keeps the probe honest: it reads
// the same config the runner will read and prints only what it verified.
func TestArenaProbeReportsWhatTheConfigDeclares(t *testing.T) {
	config := arenaFixture(t)
	var out, errOut bytes.Buffer
	if err := arenaCommand([]string{"probe", "--config", config}, &out, &errOut); err != nil {
		t.Fatalf("probe: %v (%s)", err, errOut.String())
	}
	for _, want := range []string{"tasks: 2", "first task: t-1", "budget: task=900s concurrency=2"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("probe output missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := arenaCommand([]string{"probe", "--config", config, "--json"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"tasks": 2`) {
		t.Fatalf("json probe output = %s", out.String())
	}
}

// TestArenaConformanceDoesNotSubmitByDefault: a conformance run must not spend
// a submission (or a score) unless the operator asked for it.
func TestArenaConformanceDoesNotSubmitByDefault(t *testing.T) {
	config := arenaFixture(t)
	results := filepath.Join(filepath.Dir(config), "out.jsonl")
	var out, errOut bytes.Buffer
	if err := arenaCommand([]string{"conformance", "--config", config, "--tasks", "1"}, &out, &errOut); err != nil {
		t.Fatalf("conformance: %v (%s)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "submit: skipped") {
		t.Fatalf("conformance output = %s", out.String())
	}
	if _, err := os.Stat(results); err == nil {
		t.Fatal("conformance submitted without --allow-submit")
	}
}

func TestArenaConformanceRefusesAnUnsolicitedAcceptance(t *testing.T) {
	config := arenaFixture(t)
	var out, errOut bytes.Buffer
	if err := arenaCommand([]string{"conformance", "--config", config, "--allow-submit"}, &out, &errOut); err != nil {
		t.Fatalf("conformance: %v (%s)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "pending=true") {
		t.Fatalf("the file arena must report a recorded answer as pending:\n%s", out.String())
	}
}

func TestArenaCommandRequiresASubcommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := arenaCommand(nil, &out, &errOut); err == nil {
		t.Fatal("arena without a subcommand was accepted")
	}
}
