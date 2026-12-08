package pi

import (
	"strings"
	"testing"

	"github.com/red-copilot/harness"
)

// TestSystemPromptDeclaresTheToolchain: an installed tool the agent does not
// know about costs the same as an uninstalled one.
func TestSystemPromptDeclaresTheToolchain(t *testing.T) {
	prompt := composeSystemPrompt(Config{
		SystemPrompt: "You are an operator.",
		Toolchain:    []string{"nuclei", "searchsploit", "my-custom-scanner"},
	})
	for _, want := range []string{
		"You are an operator.",
		"nuclei: template-driven vulnerability scan",
		"$NUCLEI_TEMPLATES",
		"searchsploit -m",
		"my-custom-scanner",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "Controlled channel") {
		t.Fatal("prompt claims a channel that was not configured")
	}
}

func TestSystemPromptDescribesTheChannel(t *testing.T) {
	prompt := composeSystemPrompt(Config{ReverseShell: &ReverseShell{Ports: []int{4444, 8080}}})
	for _, want := range []string{"$REVERSE_HOST", "$REVERSE_PORT", "$REVERSE_LISTEN_PORT", "4444,8080", "never use localhost"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

// TestBuildCommandCarriesTheSystemPrompt proves the block reaches the process
// arguments rather than being composed and dropped.
func TestBuildCommandCarriesTheSystemPrompt(t *testing.T) {
	args := BuildCommand(harness.AgentSpec{}, harness.AgentRoleExecutor, Config{
		Toolchain: []string{"nuclei"},
	})
	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "--append-system-prompt") || !strings.Contains(joined, "nuclei:") {
		t.Fatalf("toolchain did not reach the command line: %v", args)
	}
}

func TestReverseShellEnvPublishesEveryPort(t *testing.T) {
	env, publish, err := ReverseShellEnv(&ReverseShell{Host: "10.0.0.9", Ports: []int{4444, 8080}, HostPorts: []int{4444, 8080}}, nil, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if env["REVERSE_HOST"] != "10.0.0.9" || env["REVERSE_PORT"] != "4444" || env["REVERSE_PORTS"] != "4444,8080" {
		t.Fatalf("env = %+v", env)
	}
	if len(publish) != 2 || publish[0] != "4444:4444" || publish[1] != "8080:8080" {
		t.Fatalf("publish = %v", publish)
	}
}

// TestReverseShellWithoutHostFailsClosed: guessing the callback address is how
// a whole engagement gets spent on a listener nobody can reach.
func TestReverseShellWithoutHostFailsClosed(t *testing.T) {
	if _, _, err := ReverseShellEnv(&ReverseShell{Ports: []int{4444}}, []string{"not-a-host"}, "session-1"); err == nil {
		t.Fatal("a channel without an address was accepted")
	}
	if _, _, err := ReverseShellEnv(&ReverseShell{Host: "10.0.0.9", Ports: []int{0}}, nil, "session-1"); err == nil {
		t.Fatal("port 0 was accepted")
	}
}

// TestReverseShellDerivesTheRoutableAddress checks the default: the address is
// taken from the route to the target, never from loopback.
func TestReverseShellDerivesTheRoutableAddress(t *testing.T) {
	// 127.0.0.1 is loopback, so the helper must refuse to hand it back.
	env, _, err := ReverseShellEnv(&ReverseShell{}, []string{"127.0.0.1:9"}, "session-1")
	if err == nil && env["REVERSE_HOST"] == "127.0.0.1" {
		t.Fatal("loopback was offered as a callback address")
	}
}

// TestKnowledgeRuleOnlyWithAKnowledgeBase: the rule names commands, so it must
// not appear in an image that does not ship them.
func TestKnowledgeRuleOnlyWithAKnowledgeBase(t *testing.T) {
	with := composeSystemPrompt(Config{Toolchain: []string{"nmap", "searchsploit"}})
	if !strings.Contains(with, "Knowledge rule") || !strings.Contains(with, "citable id") {
		t.Fatalf("no knowledge rule with a knowledge base:\n%s", with)
	}
	without := composeSystemPrompt(Config{Toolchain: []string{"nmap", "curl"}})
	if strings.Contains(without, "Knowledge rule") {
		t.Fatalf("knowledge rule without a knowledge base:\n%s", without)
	}
}
