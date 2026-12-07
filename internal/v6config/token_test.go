package v6config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTokenFileStrictValidation(t *testing.T) {
	tests := []struct {
		name     string
		document string
		want     string
	}{
		{
			name:     "valid",
			document: `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin"},{"token":"worker-token","actor":"worker-1","role":"worker"}]}`,
		},
		{
			name:     "unknown top level field",
			document: `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin"}],"extra":true}`,
			want:     "unknown field",
		},
		{
			name:     "unknown token field",
			document: `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin","extra":true}]}`,
			want:     "unknown field",
		},
		{
			name:     "duplicate token",
			document: `{"tokens":[{"token":"same","actor":"admin-1","role":"admin"},{"token":"same","actor":"worker-1","role":"worker"}]}`,
			want:     "duplicated",
		},
		{
			name:     "invalid role",
			document: `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"root"}]}`,
			want:     "invalid",
		},
		{
			name:     "empty token",
			document: `{"tokens":[{"token":"","actor":"admin-1","role":"admin"}]}`,
			want:     "token is required",
		},
		{
			name:     "empty actor",
			document: `{"tokens":[{"token":"admin-token","actor":"","role":"admin"}]}`,
			want:     "actor is required",
		},
		{
			name:     "empty document",
			document: ``,
			want:     "EOF",
		},
		{
			name:     "empty tokens",
			document: `{"tokens":[]}`,
			want:     "at least one token",
		},
		{
			name:     "worker-only client file",
			document: `{"tokens":[{"token":"worker-token","actor":"worker-1","role":"worker"}]}`,
		},
		{
			name:     "multiple JSON values",
			document: `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin"}]} {}`,
			want:     "exactly one JSON object",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config, err := ParseTokenFile(strings.NewReader(test.document))
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if len(config.Tokens) == 0 {
					t.Fatal("valid token file has no tokens")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestValidateServerRequiresAdmin(t *testing.T) {
	workerOnly, err := ParseTokenFile(strings.NewReader(`{"tokens":[{"token":"worker-token","actor":"worker-1","role":"worker"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := workerOnly.ValidateServer(); err == nil || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("worker-only ValidateServer error = %v, want admin", err)
	}

	admin, err := ParseTokenFile(strings.NewReader(`{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.ValidateServer(); err != nil {
		t.Fatalf("admin ValidateServer error = %v", err)
	}
}

func TestLoadTokenFileWarnsOnBroadPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	document := `{"tokens":[{"token":"admin-token","actor":"admin-1","role":"admin"}]}`
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	config, warnings, err := LoadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Tokens) != 1 || len(warnings) != 1 || !strings.Contains(warnings[0], "0600") {
		t.Fatalf("config=%+v warnings=%v", config, warnings)
	}
}

func TestBuildDispatchConfigAndCommandLineParsing(t *testing.T) {
	config, err := BuildDispatchConfig(
		[]string{`"/usr/bin/worker" --flag "two words" 'literal value' escaped\ value`},
		[]string{"pentest", "reason", "pentest"},
		[]string{"p-1", "p-1"},
		500*time.Millisecond,
		30*time.Second,
		5*time.Second,
		45*time.Second,
	)
	if err == nil || !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("duplicate capability error = %v", err)
	}
	if len(config.WorkerCommands) != 0 {
		t.Fatal("invalid config returned commands")
	}

	config, err = BuildDispatchConfig(
		[]string{`"/usr/bin/worker" --flag "two words" 'literal value' escaped\ value`},
		[]string{"pentest", "reason"},
		[]string{"p-1", "p-2"},
		500*time.Millisecond,
		30*time.Second,
		5*time.Second,
		45*time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/usr/bin/worker", "--flag", "two words", "literal value", "escaped value"}
	if strings.Join(config.WorkerCommands[0], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("command = %#v, want %#v", config.WorkerCommands[0], want)
	}
	if len(config.WorkerCapabilities) != 2 || len(config.ProjectIDs) != 2 {
		t.Fatalf("config = %+v", config)
	}

	bad := []struct {
		name       string
		commands   []string
		poll       time.Duration
		lease      time.Duration
		heartbeat  time.Duration
		stagnation time.Duration
		want       string
	}{
		{name: "empty commands", poll: time.Second, lease: time.Minute, heartbeat: time.Second, stagnation: time.Minute, want: "worker-command"},
		{name: "bad quote", commands: []string{`worker "unterminated`}, poll: time.Second, lease: time.Minute, heartbeat: time.Second, stagnation: time.Minute, want: "unterminated"},
		{name: "short lease", commands: []string{"worker"}, poll: time.Second, lease: 999 * time.Millisecond, heartbeat: time.Millisecond, stagnation: time.Minute, want: "at least one second"},
		{name: "heartbeat too long", commands: []string{"worker"}, poll: time.Second, lease: time.Minute, heartbeat: time.Minute, stagnation: time.Minute, want: "shorter"},
	}
	for _, test := range bad {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildDispatchConfig(test.commands, nil, nil, test.poll, test.lease, test.heartbeat, test.stagnation)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}
