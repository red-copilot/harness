package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeControlRequiresAuthentication(t *testing.T) {
	t.Setenv("HARNESS_API_TOKEN", "")
	t.Setenv("HARNESS_VIEWER_TOKEN", "")
	err := serve([]string{"--control", "--db", filepath.Join(t.TempDir(), "missing.db")}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "requires --auth-token-file") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeControlRequiresTLSBeyondLoopback(t *testing.T) {
	t.Setenv("HARNESS_API_TOKEN", "admin-token-123456")
	err := serve([]string{"--control", "--addr", "0.0.0.0:8080", "--db", filepath.Join(t.TempDir(), "missing.db")}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "requires TLS") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeRejectsPartialTLSConfig(t *testing.T) {
	err := serve([]string{"--tls-cert", "cert.pem"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "supplied together") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeReadOnlyDoesNotCreateDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	err := serve([]string{"--db", path}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("missing database served successfully")
	}
}

func TestDefaultWorkbenchDir(t *testing.T) {
	got := defaultWorkbenchDir(filepath.Join("repo", ".harness", "harness.db"))
	if !strings.HasSuffix(got, filepath.Join(".harness", "workbench")) {
		t.Fatalf("workbench dir = %q", got)
	}
}

func TestServeRejectsWildcardOrigin(t *testing.T) {
	err := serve([]string{"--allow-origin", "*", "--db", filepath.Join(t.TempDir(), "missing.db")}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("err = %v", err)
	}
}
