package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/generic"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/platform/protocol"
	platformserver "github.com/red-copilot/harness/platform/server"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
)

const testAdminToken = "admin-secret"

func TestParseFlagsRequiresTokenFileAndAllowsEmptyWeb(t *testing.T) {
	var stderr bytes.Buffer
	cfg, err := parseFlags([]string{"--token-file", "tokens.json", "--web", ""}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.tokenFile != "tokens.json" || cfg.web != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if _, err := parseFlags(nil, &stderr); err == nil || !strings.Contains(err.Error(), "--token-file") {
		t.Fatalf("missing token file err = %v", err)
	}
}

func TestVersionExistsBeforeConfiguration(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, &stdout, &stderr, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"harnessd", "version=", "revision=", "go_version="} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("version output %q missing %q", stdout.String(), want)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q", stderr.String())
	}
}

func TestDefaultPackRegistryIncludesPentestAndGeneric(t *testing.T) {
	registry, err := newPackRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, pack := range registry.Packs() {
		got = append(got, pack.ID()+"@"+pack.Version())
	}
	want := []string{generic.ID + "@" + generic.Version, pentest.ID + "@" + pentest.Version}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("registered packs = %v, want %v", got, want)
	}
}

func TestPackRegistryAdaptersResolveAndList(t *testing.T) {
	registry, err := newPackRegistry()
	if err != nil {
		t.Fatal(err)
	}
	resolver := registryPackResolver(registry)
	for _, pack := range registry.Packs() {
		ref, err := corev6.NewPackRef(pack.ID(), pack.Version())
		if err != nil {
			t.Fatal(err)
		}
		if err := resolver.ResolvePack(ref); err != nil {
			t.Fatalf("resolve registered pack %s@%s: %v", pack.ID(), pack.Version(), err)
		}
	}
	unknown, err := corev6.NewPackRef("unknown", "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.ResolvePack(unknown); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unknown pack error = %v", err)
	}

	entries, err := registryPackLister(registry).ListPacks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].ID != generic.ID || entries[1].ID != pentest.ID {
		t.Fatalf("pack catalog = %+v", entries)
	}
	for _, entry := range entries {
		if entry.Version != "1" || len(entry.Actions) == 0 {
			t.Fatalf("pack catalog entry = %+v", entry)
		}
	}
	if entries[0].Actions[2].Name != generic.ActionExplore || !slices.Equal(entries[0].Actions[2].RequiredCapabilities, []string{"search"}) {
		t.Fatalf("generic actions = %+v", entries[0].Actions)
	}
	if entries[1].Actions[2].Name != pentest.ActionExplore || !slices.Equal(entries[1].Actions[2].RequiredCapabilities, []string{"pentest"}) {
		t.Fatalf("pentest actions = %+v", entries[1].Actions)
	}
}

func TestPackGoalRuleRoutesByProjectPackAndFailsClosed(t *testing.T) {
	registry, err := newPackRegistry()
	if err != nil {
		t.Fatal(err)
	}
	redactor := corev6.NewRedactor()
	at := time.Unix(1_800_000_000, 0).UTC()
	origin := harnessdTestFact(redactor, "f-origin", "p-1", corev6.FactOrigin, "start", at)
	goal := harnessdTestFact(redactor, "f-goal", "p-1", corev6.FactGoal, "finish", at)
	finding := harnessdTestFact(redactor, "f-finding", "p-1", corev6.FactFinding, "finding", at)
	negative := harnessdTestFact(redactor, "f-negative", "p-1", corev6.FactNegative, "negative", at)
	facts := map[string]corev6.Fact{
		origin.ID: origin, goal.ID: goal, finding.ID: finding, negative.ID: negative,
	}
	rule := packGoalRule(registry)

	genericRef, err := corev6.NewPackRef(generic.ID, generic.Version)
	if err != nil {
		t.Fatal(err)
	}
	genericProjection := corev6.Projection{
		Project: corev6.Project{ID: "p-1", Pack: genericRef}, HasProject: true, Facts: facts,
	}
	if err := rule.Accept(genericProjection, []corev6.Fact{origin, negative}); err != nil {
		t.Fatalf("generic project pack was not routed to generic goal rule: %v", err)
	}

	pentestRef, err := corev6.NewPackRef(pentest.ID, pentest.Version)
	if err != nil {
		t.Fatal(err)
	}
	pentestProjection := genericProjection
	pentestProjection.Project.Pack = pentestRef
	if err := rule.Accept(pentestProjection, []corev6.Fact{negative}); err == nil {
		t.Fatal("pentest project pack accepted a negative-only citation")
	}
	if err := rule.Accept(pentestProjection, []corev6.Fact{finding}); err != nil {
		t.Fatalf("pentest project pack rejected a finding: %v", err)
	}

	unknownRef, err := corev6.NewPackRef("unknown", "1")
	if err != nil {
		t.Fatal(err)
	}
	unknownProjection := genericProjection
	unknownProjection.Project.Pack = unknownRef
	if err := rule.Accept(unknownProjection, []corev6.Fact{finding}); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("unknown project pack error = %v, want fail-closed not-registered error", err)
	}
}

func harnessdTestFact(redactor *corev6.Redactor, id, projectID string, kind corev6.FactKind, description string, at time.Time) corev6.Fact {
	return corev6.Fact{
		ID: id, ProjectID: projectID, Kind: kind,
		Description: corev6.SealText(redactor, description), AssertedBy: "worker", CreatedAt: at,
	}
}

func TestConsoleHandlerAuthLegacyAndStaticFallback(t *testing.T) {
	database, err := sqlitev6.OpenFresh(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	v6Server, err := platformserver.New(store, platformserver.WithToken(testAdminToken, platformstore.Principal{
		Actor: "admin-1", Role: protocol.RoleAdmin,
	}))
	if err != nil {
		t.Fatal(err)
	}

	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>spa</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyCalls := 0
	legacy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyCalls++
		if r.URL.Path != "/api/runs" {
			t.Fatalf("legacy path = %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := newConsoleHandler(v6Server, legacy, web, false, nil)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/projects", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1 status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"projects"`) {
		t.Fatalf("authenticated /v1 status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if recorder.Code != http.StatusNoContent || legacyCalls != 1 {
		t.Fatalf("/api status = %d calls=%d", recorder.Code, legacyCalls)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/projects/p-1/graph", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "spa") {
		t.Fatalf("SPA fallback status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestConsoleHandlerLegacyUnavailableReturns503(t *testing.T) {
	handler := newConsoleHandler(nil, nil, t.TempDir(), false, nil)
	for _, path := range []string{"/api", "/api/runs", "/v1", "/v1/projects"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", path, recorder.Code)
		}
	}
}

func TestOpenV6DatabaseCreatesThenReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	first, err := openV6Database(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := openV6Database(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}
