package egress_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness/internal/egress"
)

// upstream is a local HTTP server that answers every path, standing in for a
// destination the agent might reach.
func upstream(t *testing.T) (*httptest.Server, string, int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "reached")
	}))
	t.Cleanup(server.Close)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	return server, parsed.Hostname(), port
}

func proxyClient(t *testing.T, proxyURL string) *http.Client {
	t.Helper()
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(parsed)},
	}
}

func newProxy(t *testing.T, allow []string) (*egress.Proxy, *httptest.Server, *[]egress.Event) {
	t.Helper()
	list, err := egress.ParseAllowlist(allow)
	if err != nil {
		t.Fatalf("parse allowlist: %v", err)
	}
	var mu sync.Mutex
	events := &[]egress.Event{}
	proxy, err := egress.New(egress.Options{Allow: list, Audit: func(event egress.Event) {
		mu.Lock()
		defer mu.Unlock()
		*events = append(*events, event)
	}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	return proxy, server, events
}

func TestProxyAllowsListedDestination(t *testing.T) {
	target, host, port := upstream(t)
	_, proxyServer, events := newProxy(t, []string{fmt.Sprintf("%s:%d", host, port)})
	response, err := proxyClient(t, proxyServer.URL).Get(target.URL)
	if err != nil {
		t.Fatalf("allowlisted request failed: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "reached" {
		t.Fatalf("body = %q", body)
	}
	if len(*events) != 1 || !(*events)[0].Allowed || (*events)[0].Kind != egress.EventAllowed {
		t.Fatalf("audit = %+v", *events)
	}
}

func TestProxyRefusesUnlistedDestination(t *testing.T) {
	_, host, port := upstream(t)
	// Allow the host on a different port: matching must be exact, not "any port".
	_, proxyServer, events := newProxy(t, []string{fmt.Sprintf("%s:%d", host, port+1)})
	response, err := proxyClient(t, proxyServer.URL).Get(fmt.Sprintf("http://%s:%d/", host, port))
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", response.StatusCode)
		}
	}
	if len(*events) != 1 || (*events)[0].Allowed || (*events)[0].Reason != "not_allowlisted" {
		t.Fatalf("audit = %+v", *events)
	}
}

func TestProxyRefusesConnectToUnlistedHost(t *testing.T) {
	_, host, port := upstream(t)
	_, proxyServer, events := newProxy(t, []string{fmt.Sprintf("%s:%d", host, port)})
	// A CONNECT to an address the allowlist does not name must be refused before
	// any TCP connection is attempted.
	conn, err := net.Dial("tcp", strings.TrimPrefix(proxyServer.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "CONNECT 203.0.113.10:22 HTTP/1.1\r\nHost: 203.0.113.10:22\r\n\r\n")
	buffer := make([]byte, 128)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	n, err := conn.Read(buffer)
	if err != nil {
		t.Fatalf("read proxy response: %v", err)
	}
	if !strings.Contains(string(buffer[:n]), "403") {
		t.Fatalf("proxy answered %q, want 403", buffer[:n])
	}
	if len(*events) != 1 || (*events)[0].Host != "203.0.113.10" || (*events)[0].Port != 22 {
		t.Fatalf("audit = %+v", *events)
	}
}

func TestAllowlistRules(t *testing.T) {
	allow, err := egress.ParseAllowlist([]string{
		"api.example.test:443",
		".internal.test:*",
		"10.10.0.0/24:8080",
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		host string
		port int
		want bool
	}{
		{"api.example.test", 443, true},
		{"api.example.test", 80, false},
		{"evil-api.example.test", 443, false},
		{"internal.test", 1234, true},
		{"db.internal.test", 5432, true},
		{"notinternal.test", 5432, false},
		{"10.10.0.7", 8080, true},
		{"10.10.0.7", 22, false},
		{"10.11.0.7", 8080, false},
		{"169.254.169.254", 80, false},
	}
	for _, tc := range cases {
		if got := allow.Allowed(tc.host, tc.port); got != tc.want {
			t.Fatalf("Allowed(%s:%d) = %t, want %t", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestParseAllowlistRejectsUnscopedEntries(t *testing.T) {
	for _, entry := range []string{"", "example.test", "10.0.0.0/8", ":443", "host:0", "host:70000", "host:abc"} {
		if _, err := egress.ParseAllowlist([]string{entry}); err == nil {
			t.Fatalf("entry %q was accepted without a usable port", entry)
		}
	}
	if _, err := egress.ParseAllowlist(nil); err == nil {
		t.Fatal("an empty allowlist was accepted")
	}
}

func TestWriteAuditEmitsJSONLines(t *testing.T) {
	var out strings.Builder
	sink := egress.WriteAudit(&out)
	sink(egress.Event{Kind: egress.EventDenied, Host: "10.0.0.5", Port: 22, Reason: "not_allowlisted"})
	sink(egress.Event{Kind: egress.EventAllowed, Host: "127.0.0.1", Port: 8080, Allowed: true})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("audit lines = %d", len(lines))
	}
	if !strings.Contains(lines[0], `"kind":"egress.denied"`) || !strings.Contains(lines[1], `"allowed":true`) {
		t.Fatalf("audit = %s", out.String())
	}
}
