package arena_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/arena"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "arena.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const validTasks = `
apiVersion: arena/v1
kind: http
base:
  url: https://example.invalid
  auth: {header: X-Token, env: ARENA_TOKEN}
tasks:
  path: /tasks
  fields: {id: id, prompt: prompt}
`

// TestConfigRejectsWhatItCannotHonour keeps "supported" from meaning "partly
// supported": every case here would otherwise fail mid-competition.
func TestConfigRejectsWhatItCannotHonour(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unknown api version": {
			strings.Replace(validTasks, "arena/v1", "arena/v2", 1), "apiVersion",
		},
		"missing kind": {
			"apiVersion: arena/v1\ntasks: {path: /t, fields: {id: id, prompt: p}}\n", "kind",
		},
		"unknown kind": {
			strings.Replace(validTasks, "kind: http", "kind: grpc", 1), "unknown kind",
		},
		"missing base url": {
			strings.Replace(validTasks, "  url: https://example.invalid\n", "", 1), "base.url",
		},
		"non http base url": {
			strings.Replace(validTasks, "https://example.invalid", "ftp://example.invalid", 1), "base.url must be http",
		},
		"auth env without header": {
			strings.Replace(validTasks, "  auth: {header: X-Token, env: ARENA_TOKEN}\n", "  auth: {env: ARENA_TOKEN}\n", 1), "auth.header",
		},
		"missing id field": {
			strings.Replace(validTasks, "fields: {id: id, prompt: prompt}", "fields: {prompt: prompt}", 1), "tasks.fields.id",
		},
		"typo in top level key": {
			strings.Replace(validTasks, "tasks:", "task:", 1), "field task not found",
		},
		"submit without acceptance": {
			validTasks + `submit:
  path: /submit
  params_in: body
  body: {id: "{{id}}", flag: "{{submission}}"}
`, "submit.accepted",
		},
		"submit without the answer": {
			validTasks + `submit:
  path: /submit
  params_in: body
  body: {id: "{{id}}"}
  accepted: correct
`, "{{submission}}",
		},
		"unknown placeholder": {
			validTasks + `submit:
  path: /submit
  params_in: body
  body: {id: "{{ID}}", flag: "{{submission}}"}
  accepted: correct
`, "unknown placeholder",
		},
		"path parameter without template": {
			validTasks + `start:
  path: /start
  params_in: path
  id_param: code
  addresses: addr
`, "no {{id}}",
		},
		"progress needs two paths": {
			validTasks + `submit:
  path: /submit
  params_in: body
  body: {flag: "{{submission}}"}
  accepted: correct
  progress: [done]
`, "progress",
		},
		"static without targets": {
			"apiVersion: arena/v1\nkind: static\nstatic: {prompt: one host}\n", "static.targets",
		},
		"static target without port": {
			"apiVersion: arena/v1\nkind: static\nstatic: {targets: [10.0.0.5]}\n", "host:port",
		},
		"file without results": {
			"apiVersion: arena/v1\nkind: file\nfile: {tasks: tasks.yaml}\n", "file.results",
		},
		"negative budget": {
			validTasks + "budget: {task_seconds: -1}\n", "negative",
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := arena.Load(writeConfig(t, testCase.body))
			if err == nil {
				t.Fatal("invalid config was accepted")
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want it to mention %q", err, testCase.want)
			}
		})
	}
}

func TestValidConfigsLoad(t *testing.T) {
	cases := map[string]string{
		"http": validTasks + `submit:
  path: /submit
  params_in: body
  body: {flag: "{{submission}}"}
  accepted: "code==accepted"
budget: {task_seconds: 900}
`,
		"static": "apiVersion: arena/v1\nkind: static\nstatic: {targets: [10.0.0.5:443]}\n",
		"file":   "apiVersion: arena/v1\nkind: file\nfile: {tasks: tasks.yaml, results: results.jsonl}\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := arena.Load(writeConfig(t, body)); err != nil {
				t.Fatalf("valid config rejected: %v", err)
			}
		})
	}
}

func TestLoadRejectsJSONUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "arena.json")
	body := `{"apiVersion":"arena/v1","kind":"static","static":{"targets":["10.0.0.5:443"]},"extra":true}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := arena.Load(path); err == nil {
		t.Fatal("unknown JSON field was accepted")
	}
}
