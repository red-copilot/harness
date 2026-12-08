package v6config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/platform/protocol"
)

func TestGenerateTokenFileCreatesThreeRolesAt0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	config, err := GenerateTokenFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions = %04o, want 0600", got)
	}
	loaded, warnings, err := LoadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(loaded.Tokens) != 4 || len(config.Tokens) != 4 {
		t.Fatalf("tokens = %+v", loaded.Tokens)
	}
	roles := map[protocol.Role]bool{}
	seen := map[string]bool{}
	for _, token := range loaded.Tokens {
		roles[token.Role] = true
		if len(token.Token) < 40 || strings.ContainsAny(token.Token, " \t\r\n") {
			t.Fatalf("token is not sufficiently strong: %q", token.Token)
		}
		if seen[token.Token] {
			t.Fatal("generated duplicate tokens")
		}
		seen[token.Token] = true
	}
	for _, role := range []protocol.Role{protocol.RoleAdmin, protocol.RoleConsumer, protocol.RoleWorker} {
		if !roles[role] {
			t.Fatalf("missing role %s", role)
		}
	}
}

func TestGenerateTokenFileRefusesOverwriteUnlessForced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	first, err := GenerateTokenFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateTokenFile(path, false); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("overwrite error = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("existing token file changed without force")
	}

	second, err := GenerateTokenFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if first.Tokens[0].Token == second.Tokens[0].Token {
		t.Fatal("forced generation reused an old token")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("forced permissions = %04o, want 0600", got)
	}
}
