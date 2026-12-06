package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTokens(t *testing.T, mode os.FileMode, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tokens.yaml")
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func TestTokenFileAuthenticatesFixedRoles(t *testing.T) {
	path := writeTokens(t, 0o600, "operators:\n  - name: alice\n    role: operator\n    token_sha256: "+tokenHash("operator-token-123")+"\n")
	auth, err := LoadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := auth.Authenticate("operator-token-123")
	if !ok || principal.Name != "alice" || principal.Role != RoleOperator {
		t.Fatalf("principal = %+v ok=%v", principal, ok)
	}
	if !principal.Has(ScopeRunsWrite) || !principal.Has(ScopeHintsWrite) {
		t.Fatalf("operator scopes = %v", principal.Scope)
	}
	if principal.Has(ScopeAuditRead) {
		t.Fatal("operator unexpectedly has audit scope")
	}
	if _, ok := auth.Authenticate("wrong-token"); ok {
		t.Fatal("wrong token accepted")
	}
}

func TestTokenFileFailsClosedOnPermissionsAndPlaintext(t *testing.T) {
	path := writeTokens(t, 0o644, "operators:\n  - name: alice\n    role: operator\n    token_sha256: "+tokenHash("x")+"\n")
	if _, err := LoadTokenFile(path); err == nil || !strings.Contains(err.Error(), "accessible") {
		t.Fatalf("world-readable token file err = %v", err)
	}
	path = writeTokens(t, 0o600, "operators:\n  - name: alice\n    role: operator\n    token: plaintext\n")
	if _, err := LoadTokenFile(path); err == nil {
		t.Fatal("plaintext token field was accepted")
	}
}

func TestSessionSignatureExpiryAndTamper(t *testing.T) {
	auth, err := NewFromTokens("admin-token-123456", "")
	if err != nil {
		t.Fatal(err)
	}
	principal, _ := auth.Authenticate("admin-token-123456")
	now := time.Unix(1000, 0).UTC()
	manager, err := NewSessionManager(time.Hour, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	manager.WithClock(func() time.Time { return now })
	session, csrf, issued, err := manager.Issue(principal)
	if err != nil {
		t.Fatal(err)
	}
	got, _, refreshed, err := manager.Validate(session)
	if err != nil || got.Name != "api" || refreshed == "" || csrf == "" || issued.ExpiresAt.IsZero() {
		t.Fatalf("validate = %+v err=%v", got, err)
	}
	if _, _, _, err := manager.Validate(session + "x"); err == nil {
		t.Fatal("tampered session accepted")
	}
	manager.WithClock(func() time.Time { return now.Add(2 * time.Minute) })
	if _, _, _, err := manager.Validate(session); err == nil {
		t.Fatal("idle-expired session accepted")
	}
}
