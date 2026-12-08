package docker_test

import (
	"strings"
	"testing"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/sandbox/docker"
)

// TestPublishIsValidatedBeforeDocker keeps a malformed mapping from becoming a
// silent "the exploit did not work": an unreachable listener has no other
// symptom than a payload that never calls back.
func TestPublishIsValidatedBeforeDocker(t *testing.T) {
	cases := map[string]struct {
		mapping string
		want    string
		wantErr bool
	}{
		"host to container":     {"4444:4444", "4444:4444/tcp", false},
		"explicit address":      {"10.0.0.5:4444:4444", "10.0.0.5:4444:4444/tcp", false},
		"udp":                   {"53:53/udp", "53:53/udp", false},
		"empty":                 {"", "", true},
		"missing container":     {"4444", "", true},
		"port out of range":     {"70000:4444", "", true},
		"non numeric":           {"http:4444", "", true},
		"unknown protocol":      {"4444:4444/sctp", "", true},
		"bad address":           {"localhost:4444:4444", "", true},
		"too many colon groups": {"a:b:4444:4444", "", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			args, err := docker.BuildRunArgsChecked(harness.ProcessSpec{
				Image: "image", Publish: []string{tc.mapping},
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("mapping %q was accepted", tc.mapping)
				}
				return
			}
			if err != nil {
				t.Fatalf("mapping %q rejected: %v", tc.mapping, err)
			}
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "--publish "+tc.want) {
				t.Fatalf("args %q do not publish %q", joined, tc.want)
			}
		})
	}
}

// TestNoPublishAddsNoFlag keeps the default deployment untouched.
func TestNoPublishAddsNoFlag(t *testing.T) {
	args := docker.BuildRunArgs(harness.ProcessSpec{Image: "image"})
	if strings.Contains(strings.Join(args, " "), "--publish") {
		t.Fatalf("a spec without publish produced --publish: %v", args)
	}
}
