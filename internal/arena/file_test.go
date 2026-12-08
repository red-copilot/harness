package arena_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/arena"
)

// TestFileArenaProvesTheContractIsNotHTTPShaped runs the same five verbs with
// no network at all: tasks from a list, submissions appended for a judge.
func TestFileArenaProvesTheContractIsNotHTTPShaped(t *testing.T) {
	dir := t.TempDir()
	tasks := filepath.Join(dir, "tasks.yaml")
	results := filepath.Join(dir, "results.jsonl")
	list := `
- id: t-1
  prompt: find the flag in the archive
  artifacts: [challenge.zip]
  targets: ["10.0.0.7:8080"]
  weight: 300
- id: t-2
  prompt: audit the service
`
	if err := os.WriteFile(tasks, []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	config := arena.Config{
		APIVersion: arena.APIVersion, Kind: arena.KindFile,
		File:   &arena.File{Tasks: tasks, Results: results},
		Budget: arena.BudgetConfig{TaskSeconds: 900},
	}
	adapter, err := arena.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := adapter.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 || loaded[0].Weight != 300 || loaded[0].Artifacts[0] != "challenge.zip" {
		t.Fatalf("tasks = %+v", loaded)
	}

	credit, err := adapter.Submit(context.Background(), "t-1", arena.Submission{Value: "flag{a}", Kind: "flag"})
	if err != nil {
		t.Fatal(err)
	}
	if credit.Accepted || !credit.Pending {
		t.Fatalf("credit = %+v, want pending and not accepted", credit)
	}
	if _, err := adapter.Submit(context.Background(), "t-2", arena.Submission{Value: "flag{b}", Kind: "flag"}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("results = %q", raw)
	}
	var record struct {
		TaskID string `json:"task_id"`
		Value  string `json:"value"`
		At     string `json:"at"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatal(err)
	}
	if record.TaskID != "t-1" || record.Value != "flag{a}" || record.At == "" {
		t.Fatalf("record = %+v", record)
	}
	if err := adapter.Close(context.Background(), "t-1"); err != nil {
		t.Fatalf("close = %v, want nil", err)
	}
}

func TestFileArenaRejectsIncompleteTaskList(t *testing.T) {
	dir := t.TempDir()
	tasks := filepath.Join(dir, "tasks.yaml")
	if err := os.WriteFile(tasks, []byte("- id: t-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter, err := arena.Open(arena.Config{
		APIVersion: arena.APIVersion, Kind: arena.KindFile,
		File: &arena.File{Tasks: tasks, Results: filepath.Join(dir, "out.jsonl")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Tasks(context.Background()); err == nil {
		t.Fatal("a task without a prompt was accepted")
	}
}
