package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/red-copilot/harness"
)

// Command is an external verifier contract. It receives one JSON object on
// stdin and must return a harness Verdict JSON object on stdout.
type Command struct {
	Path    string
	Args    []string
	Dir     string
	Env     []string
	Timeout time.Duration
}

func (c Command) Verify(ctx context.Context, req harness.VerifyRequest) (harness.Verdict, error) {
	if c.Path == "" {
		return harness.Verdict{}, errors.New("verifier command path is required")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	payload, err := json.Marshal(struct {
		RunID       string                `json:"run_id"`
		Task        harness.Task          `json:"task"`
		Target      harness.TargetBinding `json:"target"`
		EvidenceDir string                `json:"evidence_dir"`
		Claims      []harness.Claim       `json:"claims,omitempty"`
	}{
		RunID: req.RunID, Task: req.Task, Target: req.Target, EvidenceDir: req.EvidenceDir,
		Claims: req.Claims,
	})
	if err != nil {
		return harness.Verdict{}, err
	}
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return harness.Verdict{}, fmt.Errorf("verifier process: %w: %s", err, detail)
		}
		return harness.Verdict{}, fmt.Errorf("verifier process: %w", err)
	}
	var verdict harness.Verdict
	if err := json.Unmarshal(stdout.Bytes(), &verdict); err != nil {
		return harness.Verdict{}, fmt.Errorf("verifier returned invalid JSON: %w", err)
	}
	return verdict, nil
}

// BindingDigest identifies the adapter configuration resume must re-bind. It
// covers the command shape and the referenced environment keys, never the
// environment values, so secret rotation does not invalidate a resume and no
// secret material is persisted as a hash.
func (c Command) BindingDigest() string {
	keys := make([]string, 0, len(c.Env))
	for _, entry := range c.Env {
		key, _, _ := strings.Cut(entry, "=")
		keys = append(keys, key)
	}
	sort.Strings(keys)
	payload, err := json.Marshal(struct {
		Path    string        `json:"path"`
		Args    []string      `json:"args,omitempty"`
		Dir     string        `json:"dir,omitempty"`
		EnvKeys []string      `json:"env_keys,omitempty"`
		Timeout time.Duration `json:"timeout,omitempty"`
	}{Path: c.Path, Args: c.Args, Dir: c.Dir, EnvKeys: keys, Timeout: c.Timeout})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

var _ harness.Verifier = Command{}
