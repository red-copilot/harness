package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/generic"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
	platformserver "github.com/red-copilot/harness/platform/server"
	platformstore "github.com/red-copilot/harness/platform/store"
	sqlitev6 "github.com/red-copilot/harness/platform/store/sqlite"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

const (
	adminToken    = "admin-secret"
	consumerToken = "consumer-secret"
	workerToken   = "worker-secret"
)

func TestProjectCreateCompleteReopenEndToEnd(t *testing.T) {
	store, api := startV6TestServer(t, []v6config.Token{
		{Token: adminToken, Actor: "admin-1", Role: protocol.RoleAdmin},
		{Token: consumerToken, Actor: "consumer-1", Role: protocol.RoleConsumer},
	})
	tokenFile := writeTokenFile(t, []v6config.Token{
		{Token: adminToken, Actor: "admin-1", Role: protocol.RoleAdmin},
		{Token: consumerToken, Actor: "consumer-1", Role: protocol.RoleConsumer},
	})
	options := testGlobalOptions(tokenFile, api)

	created := runJSONCommand(t, options,
		"project", "create",
		"--origin", "authorized origin",
		"--goal", "find evidence",
		"--target-id", "target-1",
		"--target-description", "authorized lab",
	)
	projectID := created.ProjectID
	if projectID == "" {
		t.Fatalf("created result = %+v", created)
	}
	var listOut, listErr bytes.Buffer
	if err := runCLIWithOptions(context.Background(), options, []string{"project", "list"}, &listOut, &listErr); err != nil {
		t.Fatalf("list err=%v stderr=%s", err, listErr.String())
	}
	var projects []protocol.ProjectView
	if err := json.Unmarshal(listOut.Bytes(), &projects); err != nil {
		t.Fatalf("decode project list: %v", err)
	}
	if len(projects) != 1 || projects[0].ID != projectID {
		t.Fatalf("projects = %+v", projects)
	}
	projection, err := store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	completed := runJSONCommand(t, options,
		"project", "complete",
		"--project", projectID,
		"--cited-fact", projection.Project.OriginFactID,
		"--reason", "consumer accepted evidence",
		"--command-id", "complete-1",
		"--expected-revision", strconv.FormatUint(projection.HeadSeq, 10),
	)
	if completed.Revision <= projection.HeadSeq {
		t.Fatalf("complete result = %+v", completed)
	}
	reopened := runJSONCommand(t, options,
		"project", "reopen",
		"--project", projectID,
		"--feedback", "new external correction",
		"--reason", "reopen for correction",
		"--command-id", "reopen-1",
		"--expected-revision", strconv.FormatUint(completed.Revision, 10),
		"--evidence-ref", "artifact://feedback",
	)
	if reopened.Revision <= completed.Revision {
		t.Fatalf("reopen result = %+v", reopened)
	}
	projection, err = store.Projection(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if projection.Project.Status != corev6.ProjectActive || projection.Project.ReopenCount != 1 {
		t.Fatalf("project after reopen = %+v", projection.Project)
	}
	if err := store.Verify(context.Background(), projectID); err != nil {
		t.Fatal(err)
	}
}

func TestDispatchOnceEndToEnd(t *testing.T) {
	cases := []struct {
		name       string
		packID     string
		packVer    string
		capability string
		rule       platformstore.GoalRule
	}{
		{name: "pentest", packID: pentest.ID, packVer: pentest.Version, capability: "pentest", rule: pentest.New().GoalRule()},
		{name: "generic", packID: generic.ID, packVer: generic.Version, capability: "search", rule: generic.New().GoalRule()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, api := startV6TestServerWithRule(t, []v6config.Token{
				{Token: adminToken, Actor: "admin-1", Role: protocol.RoleAdmin},
				{Token: workerToken, Actor: "worker-1", Role: protocol.RoleWorker},
			}, tc.rule)
			tokenFile := writeTokenFile(t, []v6config.Token{
				{Token: adminToken, Actor: "admin-1", Role: protocol.RoleAdmin},
				{Token: workerToken, Actor: "worker-1", Role: protocol.RoleWorker},
			})
			options := testGlobalOptions(tokenFile, api)
			created := runJSONCommand(t, options,
				"project", "create",
				"--origin", "authorized origin",
				"--goal", "find evidence",
				"--target-id", "target-1",
				"--target-description", "authorized lab",
				"--pack-id", tc.packID,
				"--pack-version", tc.packVer,
			)
			projectID := created.ProjectID

			t.Setenv("HARNESSCTL_WORKER_HELPER", "1")
			workerCommand := strconv.Quote(os.Args[0]) + " -test.run=TestHarnessctlWorkerHelper --"
			var stdout, stderr bytes.Buffer
			err := runCLIWithOptions(context.Background(), options, []string{
				"dispatch",
				"--worker-command", workerCommand,
				"--worker-capability", "reason",
				"--worker-capability", tc.capability,
				"--project", projectID,
				"--poll", "10ms",
				"--lease-ttl", "10s",
				"--heartbeat", "1s",
				"--stagnation-window", "1m",
				"--once",
			}, &stdout, &stderr)
			if err != nil {
				t.Fatalf("dispatch err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
			}
			projection, err := store.Projection(context.Background(), projectID)
			if err != nil {
				t.Fatal(err)
			}
			if projection.Project.Pack.ID != tc.packID || projection.Project.Pack.Version != tc.packVer {
				t.Fatalf("project pack = %s@%s, want %s@%s", projection.Project.Pack.ID, projection.Project.Pack.Version, tc.packID, tc.packVer)
			}
			findings := 0
			for _, fact := range projection.Facts {
				if fact.Kind == corev6.FactFinding {
					findings++
				}
			}
			if findings == 0 {
				t.Fatalf("dispatch produced no finding; projection=%+v stderr=%s", projection, stderr.String())
			}
			if err := store.Verify(context.Background(), projectID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHarnessctlWorkerHelper(t *testing.T) {
	if os.Getenv("HARNESSCTL_WORKER_HELPER") != "1" {
		return
	}
	var task workercontract.Task
	if err := json.NewDecoder(os.Stdin).Decode(&task); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result := workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind:         corev6.FactFinding,
			Description:  "synthetic dispatch finding",
			EvidenceRefs: []string{"artifact://harnessctl-e2e/" + task.TaskID},
		}},
		Reason: "harnessctl dispatch helper completed",
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func startV6TestServer(t *testing.T, tokens []v6config.Token) (*sqlitev6.Store, http.Handler) {
	t.Helper()
	return startV6TestServerWithRule(t, tokens, platformstore.DefaultGoalRule)
}

func startV6TestServerWithRule(t *testing.T, tokens []v6config.Token, rule platformstore.GoalRule) (*sqlitev6.Store, http.Handler) {
	t.Helper()
	database, err := sqlitev6.OpenFresh(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlitev6.NewStore(database, sqlitev6.WithGoalRule(rule))
	if err != nil {
		t.Fatal(err)
	}
	options := make([]platformserver.Option, 0, len(tokens))
	for _, token := range tokens {
		options = append(options, platformserver.WithToken(token.Token, platformstore.Principal{
			Actor: token.Actor, Role: token.Role,
		}))
	}
	api, err := platformserver.New(store, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, api
}

func testGlobalOptions(tokenFile string, handler http.Handler) globalOptions {
	return globalOptions{
		server:     "http://harness.test",
		tokenFile:  tokenFile,
		json:       true,
		httpClient: &http.Client{Transport: handlerTransport{handler: handler}},
	}
}

type handlerTransport struct {
	handler http.Handler
}

func (transport handlerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, request)
	response := recorder.Result()
	response.Request = request
	return response, nil
}

func writeTokenFile(t *testing.T, tokens []v6config.Token) string {
	t.Helper()
	body, err := json.Marshal(v6config.TokenFile{Tokens: tokens})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tokens.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runJSONCommand(t *testing.T, options globalOptions, args ...string) protocol.WriteResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := runCLIWithOptions(context.Background(), options, args, &stdout, &stderr); err != nil {
		t.Fatalf("command %v err=%v stdout=%s stderr=%s", args, err, stdout.String(), stderr.String())
	}
	var result protocol.WriteResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode %v output %q: %v", args, stdout.String(), err)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("validate result %+v: %v", result, err)
	}
	return result
}

func TestVersionDoesNotRequireCredentialsOrServer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("version exit = %d stderr=%s", code, stderr.String())
	}
	for _, want := range []string{"harnessctl", "version=", "revision=", "go_version="} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("version output %q missing %q", stdout.String(), want)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q", stderr.String())
	}
}

func TestHelpAndErrorsUseStableOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("help exit = %d stderr=%s", code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("Usage: harnessctl")) {
		t.Fatalf("help output = %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--server", "http://harness.test", "--token", "token", "project", "unknown"}, &stdout, &stderr); code != 2 {
		t.Fatalf("error exit = %d", code)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("harnessctl: unknown project command")) {
		t.Fatalf("error output = %q", stderr.String())
	}
}
