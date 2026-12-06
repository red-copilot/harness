package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	workercontract "github.com/red-copilot/harness/worker/contract"
)

// DefaultMaxOutputBytes bounds one worker response frame.
const DefaultMaxOutputBytes = 4 << 20

// AgentRequest is one framed invocation handed to an AgentRunner. Command uses
// exec-style argument ordering: Command[0] is the executable.
type AgentRequest struct {
	Command        []string
	Dir            string
	Env            []string
	Stdin          []byte
	MaxOutputBytes int
}

// AgentResponse is the bounded raw output returned by an AgentRunner.
type AgentResponse struct {
	Stdout []byte
	Stderr []byte
}

// AgentRunner executes an external agent process. It is injectable so callers
// can use a fake in tests or a future container-backed runtime without changing
// the worker protocol.
type AgentRunner interface {
	Run(context.Context, AgentRequest) (AgentResponse, error)
}

// Option configures a process Worker.
type Option func(*Worker) error

// WithRunner installs an AgentRunner. A nil runner is rejected.
func WithRunner(runner AgentRunner) Option {
	return func(worker *Worker) error {
		if runner == nil {
			return errors.New("agent runner is nil")
		}
		worker.runner = runner
		return nil
	}
}

// WithDir sets the external process working directory.
func WithDir(dir string) Option {
	return func(worker *Worker) error {
		worker.dir = dir
		return nil
	}
}

// WithEnv appends environment entries to the inherited process environment.
func WithEnv(env []string) Option {
	return func(worker *Worker) error {
		worker.env = append([]string(nil), env...)
		return nil
	}
}

// WithMaxOutputBytes bounds the external worker response frame.
func WithMaxOutputBytes(limit int) Option {
	return func(worker *Worker) error {
		if limit <= 0 {
			return errors.New("max output bytes must be positive")
		}
		worker.maxOutputBytes = limit
		return nil
	}
}

// Worker drives one external process per contract.Task invocation.
type Worker struct {
	command        []string
	runner         AgentRunner
	dir            string
	env            []string
	maxOutputBytes int
}

// New constructs a process worker. The default runner starts a host process;
// tests and container runtimes may inject another AgentRunner.
func New(command []string, options ...Option) (*Worker, error) {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return nil, errors.New("worker command is required")
	}
	for _, argument := range command {
		if strings.IndexByte(argument, 0) >= 0 {
			return nil, errors.New("worker command contains a NUL byte")
		}
	}
	worker := &Worker{
		command:        append([]string(nil), command...),
		runner:         ExecRunner{},
		maxOutputBytes: DefaultMaxOutputBytes,
	}
	for _, option := range options {
		if option == nil {
			continue
		}
		if err := option(worker); err != nil {
			return nil, err
		}
	}
	return worker, nil
}

// Execute sends one task as one JSONL frame, strictly decodes one result frame,
// and validates it against the originating task before returning it.
func (w *Worker) Execute(ctx context.Context, task workercontract.Task) (workercontract.Result, error) {
	if w == nil || w.runner == nil {
		return workercontract.Result{}, errors.New("process worker is not configured")
	}
	if ctx == nil {
		return workercontract.Result{}, errors.New("process worker context is nil")
	}
	if err := task.Validate(); err != nil {
		return workercontract.Result{}, fmt.Errorf("validate task: %w", err)
	}
	frame, err := json.Marshal(task)
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("encode task: %w", err)
	}
	frame = append(frame, '\n')
	response, err := w.runner.Run(ctx, AgentRequest{
		Command:        append([]string(nil), w.command...),
		Dir:            w.dir,
		Env:            append([]string(nil), w.env...),
		Stdin:          append([]byte(nil), frame...),
		MaxOutputBytes: w.maxOutputBytes,
	})
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("run external worker: %w", err)
	}
	result, err := decodeResult(response.Stdout, w.maxOutputBytes)
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("decode external worker result: %w", err)
	}
	if err := result.ValidateFor(task); err != nil {
		return workercontract.Result{}, fmt.Errorf("validate external worker result: %w", err)
	}
	return result, nil
}

// ExecRunner starts a host process and connects its stdin/stdout to one framed
// task. Container-backed runners can implement the same interface later.
type ExecRunner struct{}

// Run executes request.Command and captures bounded stdout/stderr.
func (ExecRunner) Run(ctx context.Context, request AgentRequest) (AgentResponse, error) {
	if ctx == nil {
		return AgentResponse{}, errors.New("runner context is nil")
	}
	if len(request.Command) == 0 || strings.TrimSpace(request.Command[0]) == "" {
		return AgentResponse{}, errors.New("runner command is required")
	}
	limit := request.MaxOutputBytes
	if limit <= 0 {
		limit = DefaultMaxOutputBytes
	}
	command := exec.CommandContext(ctx, request.Command[0], request.Command[1:]...)
	command.Dir = request.Dir
	command.Env = append(os.Environ(), request.Env...)
	command.Stdin = bytes.NewReader(request.Stdin)
	stdout := &limitedBuffer{limit: limit}
	stderr := &limitedBuffer{limit: limit}
	command.Stdout = stdout
	command.Stderr = stderr
	err := command.Run()
	response := AgentResponse{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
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

func decodeResult(data []byte, limit int) (workercontract.Result, error) {
	if limit <= 0 {
		return workercontract.Result{}, errors.New("result output limit must be positive")
	}
	if len(data) == 0 {
		return workercontract.Result{}, errors.New("result frame is empty")
	}
	if len(data) > limit {
		return workercontract.Result{}, fmt.Errorf("result frame is %d bytes, limit is %d", len(data), limit)
	}
	frame := data
	if bytes.HasSuffix(frame, []byte("\n")) {
		frame = frame[:len(frame)-1]
	}
	if len(frame) == 0 {
		return workercontract.Result{}, errors.New("result frame is empty")
	}
	if bytes.ContainsAny(frame, "\r\n") {
		return workercontract.Result{}, errors.New("result must be exactly one JSONL frame")
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	decoder.DisallowUnknownFields()
	var result workercontract.Result
	if err := decoder.Decode(&result); err != nil {
		return workercontract.Result{}, fmt.Errorf("parse result JSON: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return workercontract.Result{}, errors.New("result contains more than one JSON value")
		}
		return workercontract.Result{}, fmt.Errorf("parse trailing result data: %w", err)
	}
	return result, nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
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

var _ workercontract.Worker = (*Worker)(nil)
var _ AgentRunner = ExecRunner{}
