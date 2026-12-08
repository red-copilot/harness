package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/red-copilot/harness"
)

func TestFactoryPlannerCanOnlyReadAndWriteItsReport(t *testing.T) {
	command := BuildCommand(harness.AgentSpec{ID: "planner"}, harness.AgentRoleReasoner, Config{})
	joined := strings.Join(command, " ")
	if !strings.Contains(joined, "--tools read,write") || strings.Contains(joined, "bash") {
		t.Fatalf("planner command = %v", command)
	}
}

func TestFactoryExecutorUsesConfiguredOrDefaultShellTools(t *testing.T) {
	command := BuildCommand(harness.AgentSpec{ID: "executor"}, harness.AgentRoleExecutor, Config{})
	joined := strings.Join(command, " ")
	if !strings.Contains(joined, "--tools read,bash,edit,write") {
		t.Fatalf("executor command = %v", command)
	}
	command = BuildCommand(harness.AgentSpec{ID: "executor"}, harness.AgentRoleExecutor, Config{Tools: []string{"read", "bash"}})
	if !strings.Contains(strings.Join(command, " "), "--tools read,bash") {
		t.Fatalf("configured tools = %v", command)
	}
}

func TestFactoryRejectsInvalidModelsJSON(t *testing.T) {
	starter := &recordingStarter{}
	_, err := NewFactory().WithStarter(starter).NewSession(context.Background(), harness.RuntimeRequest{RunID: "run", SessionID: "planner", Role: harness.AgentRoleReasoner, Agent: harness.AgentSpec{ID: "planner", RuntimeConfig: []byte(`{"models_json":"not-json"}`)}, WorkspaceDir: t.TempDir(), TaskDir: t.TempDir(), SkillsDir: t.TempDir()})
	if err == nil {
		t.Fatal("expected invalid models JSON error")
	}
	if starter.starts != 0 {
		t.Fatalf("process started %d times", starter.starts)
	}
}

func TestFactoryNeverReceivesDockerSocket(t *testing.T) {
	starter := &recordingStarter{}
	_, err := NewFactory().WithStarter(starter).NewSession(context.Background(), harness.RuntimeRequest{RunID: "run", SessionID: "executor", Role: harness.AgentRoleExecutor, Agent: harness.AgentSpec{ID: "executor", Image: "image"}, WorkspaceDir: t.TempDir(), TaskDir: t.TempDir(), SkillsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if starter.spec.Image != "image" {
		t.Fatalf("spec = %+v", starter.spec)
	}
	for _, mount := range starter.spec.Mounts {
		if strings.Contains(mount.Source, "docker.sock") || strings.Contains(mount.Destination, "docker.sock") {
			t.Fatalf("docker socket mounted: %+v", mount)
		}
	}
	if !starter.spec.ReadOnlyRoot {
		t.Fatal("root filesystem must be read-only")
	}
}

func TestPiStrictLFJSONL(t *testing.T) {
	proc := newTestProcess([]byte("{\"type\":\"agent_end\"}\r"))
	session := newSession(proc)
	defer session.Close(context.Background())
	select {
	case event := <-session.Events():
		if event.Type != "rpc.malformed" {
			t.Fatalf("event = %q", event.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("CR-only framing was not reported malformed")
	}
}

func TestAgentEndDoesNotSettleButAgentSettledDoes(t *testing.T) {
	proc := newTestProcess([]byte("{\"type\":\"agent_end\"}\n{\"type\":\"agent_settled\"}\n"))
	session := newSession(proc)
	defer session.Close(context.Background())
	var types []string
	for len(types) < 2 {
		select {
		case event := <-session.Events():
			types = append(types, event.Type)
		case <-time.After(time.Second):
			t.Fatalf("events = %v", types)
		}
	}
	if types[0] != "agent_end" || types[1] != "agent_settled" {
		t.Fatalf("events = %v", types)
	}
}

func TestUnexpectedProcessExitEmitsTurnFailure(t *testing.T) {
	proc := newTestProcess(nil)
	session := newSession(proc)
	defer session.Close(context.Background())
	proc.close()
	select {
	case event := <-session.Events():
		if event.Kind != harness.AgentEventError || !strings.Contains(event.Text, "exited") {
			t.Fatalf("event = %+v, want process-exit failure", event)
		}
	case <-time.After(time.Second):
		t.Fatal("unexpected process exit did not emit a failure event")
	}
}

func TestResetAllowsSecondTurn(t *testing.T) {
	proc := newScriptProcess()
	session := newSession(proc)
	defer session.Close(context.Background())
	if err := session.Prompt(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	waitEventType(t, session.Events(), "agent_settled")
	if err := session.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Prompt(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	waitEventType(t, session.Events(), "agent_settled")
}

func waitEventType(t *testing.T, events <-chan harness.AgentEvent, want string) {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatalf("events closed before %s", want)
			}
			if event.Type == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", want)
		}
	}
}

type recordingStarter struct {
	mu     sync.Mutex
	starts int
	spec   harness.ProcessSpec
}

func (s *recordingStarter) Start(_ context.Context, spec harness.ProcessSpec) (harness.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts++
	s.spec = spec
	return newTestProcess(nil), nil
}

type testProcess struct {
	stdin     io.WriteCloser
	stdout    io.Reader
	stderr    io.Reader
	wait      chan struct{}
	once      sync.Once
	mu        sync.Mutex
	exited    bool
	responses chan string
	killErr   error
}

func newTestProcess(stdout []byte) *testProcess {
	return &testProcess{stdin: nopWriteCloser{}, stdout: bytes.NewReader(stdout), stderr: strings.NewReader(""), wait: make(chan struct{}), responses: make(chan string, 8)}
}
func newScriptProcess() *testProcess {
	responses := make(chan string, 16)
	return &testProcess{stdin: &recordingWriteCloser{out: responses}, stdout: &responseReader{in: responses}, stderr: strings.NewReader(""), wait: make(chan struct{}), responses: responses}
}
func (p *testProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *testProcess) Stdout() io.Reader     { return p.stdout }
func (p *testProcess) Stderr() io.Reader     { return p.stderr }
func (p *testProcess) Wait(ctx context.Context) (harness.ExitStatus, error) {
	select {
	case <-ctx.Done():
		return harness.ExitStatus{}, ctx.Err()
	case <-p.wait:
		return harness.ExitStatus{}, nil
	}
}
func (p *testProcess) Kill(context.Context) error { p.close(); return p.killErr }
func (p *testProcess) close()                     { p.once.Do(func() { close(p.wait) }) }

type nopWriteCloser struct{}

func (nopWriteCloser) Write(data []byte) (int, error) { return len(data), nil }
func (nopWriteCloser) Close() error                   { return nil }

type responseReader struct {
	in     <-chan string
	buffer bytes.Buffer
}

func (r *responseReader) Read(data []byte) (int, error) {
	if r.buffer.Len() == 0 {
		line, ok := <-r.in
		if !ok {
			return 0, io.EOF
		}
		r.buffer.WriteString(line)
	}
	return r.buffer.Read(data)
}

type recordingWriteCloser struct {
	out    chan<- string
	closed bool
}

func (w *recordingWriteCloser) Write(data []byte) (int, error) {
	var command struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &command)
	response := map[string]any{"type": "response", "id": command.ID, "command": command.Type, "success": true, "data": map[string]string{"disposition": "handled"}}
	encoded, _ := json.Marshal(response)
	w.out <- string(encoded) + "\n"
	if command.Type == "prompt" {
		w.out <- "{\"type\":\"agent_settled\"}\n"
	}
	return len(data), nil
}
func (w *recordingWriteCloser) Close() error {
	if !w.closed {
		w.closed = true
		close(w.out)
	}
	return nil
}

var _ harness.Process = (*testProcess)(nil)
var _ = errors.Is

// TestFactoryRedactsKnownSecretsInModelsJSON: models.json is written into the
// agent-visible workspace, so the Run's known secrets must be gone before the
// file exists.
func TestFactoryRedactsKnownSecretsInModelsJSON(t *testing.T) {
	secret := "sk-\"live\\models-secret"
	modelsJSON, err := json.Marshal(map[string]any{"providers": map[string]any{"p": map[string]any{"apiKey": secret}}})
	if err != nil {
		t.Fatal(err)
	}
	runtimeConfig, err := json.Marshal(Config{ModelsJSON: string(modelsJSON)})
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	_, err = NewFactory().WithStarter(&recordingStarter{}).NewSession(context.Background(), harness.RuntimeRequest{
		RunID: "run", SessionID: "planner", Role: harness.AgentRoleReasoner,
		Agent:        harness.AgentSpec{ID: "planner", RuntimeConfig: runtimeConfig},
		WorkspaceDir: workspace, TaskDir: t.TempDir(), SkillsDir: t.TempDir(),
		Redactor: harness.NewRedactor(secret),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, ".pi", "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Providers map[string]struct {
			APIKey string `json:"apiKey"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("models.json is invalid: %v", err)
	}
	if decoded.Providers["p"].APIKey == secret {
		t.Fatalf("models.json retained a known secret: %s", data)
	}
	if !strings.Contains(string(data), harness.RedactedValue) || !json.Valid(data) {
		t.Fatalf("models.json = %s, want valid redacted JSON", data)
	}
}

func TestSessionClosePropagatesKillFailure(t *testing.T) {
	killErr := errors.New("remove container failed")
	proc := &testProcess{
		stdin:   nopWriteCloser{},
		stdout:  strings.NewReader(""),
		stderr:  strings.NewReader(""),
		wait:    make(chan struct{}),
		killErr: killErr,
	}
	session := newSession(proc)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := session.Close(ctx); !errors.Is(err, killErr) {
		t.Fatalf("Close err = %v, want %v", err, killErr)
	}
}

// TestFactoryEgressProxyReachesTheSessionEnv proves the sandbox's only route
// out is visible to the agent's HTTP clients.
func TestFactoryEgressProxyReachesTheSessionEnv(t *testing.T) {
	starter := &recordingStarter{}
	proxy := "http://harness_egress_proxy_run1:3128"
	request := harness.RuntimeRequest{
		RunID: "run1", SessionID: "executor", Role: harness.AgentRoleExecutor,
		Agent:        harness.AgentSpec{ID: "executor", Image: "image"},
		Target:       harness.TargetBinding{Runtime: &harness.TargetRuntime{EgressProxy: proxy}},
		WorkspaceDir: t.TempDir(), TaskDir: t.TempDir(), SkillsDir: t.TempDir(),
	}
	if _, err := NewFactory().WithStarter(starter).NewSession(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		if starter.spec.Env[key] != proxy {
			t.Fatalf("%s = %q, want %q", key, starter.spec.Env[key], proxy)
		}
	}
	if starter.spec.Env["NO_PROXY"] == "" {
		t.Fatal("NO_PROXY is empty; loopback traffic would be proxied")
	}
}

// TestFactoryWithoutEgressLeavesProxyEnvAlone keeps the default deployment
// untouched: no proxy configuration means no proxy variables.
func TestFactoryWithoutEgressLeavesProxyEnvAlone(t *testing.T) {
	starter := &recordingStarter{}
	request := harness.RuntimeRequest{
		RunID: "run1", SessionID: "executor", Role: harness.AgentRoleExecutor,
		Agent:        harness.AgentSpec{ID: "executor", Image: "image"},
		WorkspaceDir: t.TempDir(), TaskDir: t.TempDir(), SkillsDir: t.TempDir(),
	}
	if _, err := NewFactory().WithStarter(starter).NewSession(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		if value, ok := starter.spec.Env[key]; ok {
			t.Fatalf("%s = %q without egress enforcement", key, value)
		}
	}
}
