package tsec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"

	workerprocess "github.com/red-copilot/harness/worker/process"
)

// trackedExecRunner is a bounded host-process runner that records the worker
// PID and strips benchmark credentials from the inherited environment.
type trackedExecRunner struct {
	pid atomic.Int64
}

func (r *trackedExecRunner) Run(ctx context.Context, request workerprocess.AgentRequest) (workerprocess.AgentResponse, error) {
	if ctx == nil {
		return workerprocess.AgentResponse{}, errors.New("runner context is nil")
	}
	if len(request.Command) == 0 || strings.TrimSpace(request.Command[0]) == "" {
		return workerprocess.AgentResponse{}, errors.New("runner command is required")
	}
	limit := request.MaxOutputBytes
	if limit <= 0 {
		limit = workerprocess.DefaultMaxOutputBytes
	}
	command := exec.CommandContext(ctx, request.Command[0], request.Command[1:]...)
	command.Dir = request.Dir
	command.Env = environmentWithoutBenchmarkToken(request.Env...)
	command.Stdin = bytes.NewReader(request.Stdin)
	stdout := &boundedBuffer{limit: limit}
	stderr := &boundedBuffer{limit: limit}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return workerprocess.AgentResponse{}, fmt.Errorf("start external worker: %w", err)
	}
	r.pid.Store(int64(command.Process.Pid))
	err := command.Wait()
	response := workerprocess.AgentResponse{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if stdout.exceeded || stderr.exceeded {
		return response, fmt.Errorf("external worker output exceeded %d bytes", limit)
	}
	if err != nil {
		if ctx.Err() != nil {
			return response, fmt.Errorf("external worker canceled: %w", ctx.Err())
		}
		return response, fmt.Errorf("external worker exited: %w", err)
	}
	return response, nil
}

func (r *trackedExecRunner) PID() int {
	if r == nil {
		return 0
	}
	return int(r.pid.Load())
}

func environmentWithoutBenchmarkToken(extra ...string) []string {
	environment := append(os.Environ(), extra...)
	filtered := make([]string, 0, len(environment))
	for _, entry := range environment {
		name := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			name = entry[:index]
		}
		switch name {
		case "BENCHMARK_TOKEN", "BENCHMARK_BASE_URL":
			continue
		default:
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

type boundedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.exceeded = true
		return 0, errors.New("output limit exceeded")
	}
	if len(data) > remaining {
		_, _ = b.Buffer.Write(data[:remaining])
		b.exceeded = true
		return remaining, errors.New("output limit exceeded")
	}
	return b.Buffer.Write(data)
}

var _ workerprocess.AgentRunner = (*trackedExecRunner)(nil)
