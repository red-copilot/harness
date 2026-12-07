package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseFlagsRequiresTLSPair(t *testing.T) {
	var stderr bytes.Buffer
	if _, err := parseFlags([]string{"--token-file", "tokens.json", "--tls-cert", "cert.pem"}, &stderr); err == nil || !strings.Contains(err.Error(), "--tls-key") {
		t.Fatalf("cert-only error = %v", err)
	}
	if _, err := parseFlags([]string{"--token-file", "tokens.json", "--tls-key", "key.pem"}, &stderr); err == nil || !strings.Contains(err.Error(), "--tls-cert") {
		t.Fatalf("key-only error = %v", err)
	}
	cfg, err := parseFlags([]string{"--token-file", "tokens.json", "--tls-cert", "cert.pem", "--tls-key", "key.pem"}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.tlsCert != "cert.pem" || cfg.tlsKey != "key.pem" {
		t.Fatalf("TLS config = %+v", cfg)
	}
}

func TestConfigureServerTLSLoadsCertificateAndRequiresTLS12(t *testing.T) {
	certPath, keyPath := writeSelfSignedCertificate(t)
	server := &http.Server{}
	if err := configureServerTLS(server, certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	if server.TLSConfig == nil || server.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("TLS config = %+v", server.TLSConfig)
	}
	if len(server.TLSConfig.Certificates) != 1 {
		t.Fatalf("certificates = %d", len(server.TLSConfig.Certificates))
	}
	if err := configureServerTLS(server, certPath, filepath.Join(t.TempDir(), "missing-key.pem")); err == nil || !strings.Contains(err.Error(), "load TLS certificate") {
		t.Fatalf("missing key error = %v", err)
	}
}

func writeSelfSignedCertificate(t *testing.T) (string, string) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "harnessd-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	certificateDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificateDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privateDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}
