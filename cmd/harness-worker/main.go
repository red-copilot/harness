// Command harness-worker is a reference stdin/stdout worker for Red Harness v6.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/internal/buildinfo"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

const (
	defaultBaseURL      = "https://api.openai.com"
	defaultTimeout      = 60 * time.Second
	maxTaskFrameBytes   = 8 << 20
	maxResponseBytes    = 4 << 20
	maxResultFrameBytes = 4 << 20
	defaultSystemPrompt = "You are a Red Harness external worker. Return exactly one worker/contract.Result JSON object and no markdown. Do not claim that a project is complete. On reason or bootstrap tasks, return one plan fact and, optionally, at most four non-authoritative explore intent proposals."
)

type workerConfig struct {
	mode            string
	baseURL         string
	model           string
	apiKey          string
	timeout         time.Duration
	systemPrompt    string
	maxResponseBody int
	httpClient      *http.Client
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	err := runWorker(args, stdin, stdout, stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintf(stderr, "harness-worker: %v\n", err)
	return 1
}

func runWorker(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return runWorkerWithClient(args, stdin, stdout, stderr, nil)
}

func runWorkerWithClient(args []string, stdin io.Reader, stdout, stderr io.Writer, httpClient *http.Client) error {
	if buildinfo.VersionRequested(args) {
		return buildinfo.WriteVersion(stdout, "harness-worker")
	}
	cfg, err := parseConfig(args, stderr)
	if err != nil {
		return err
	}
	cfg.httpClient = httpClient
	if stdin == nil {
		return errors.New("stdin is required")
	}
	if stdout == nil {
		return errors.New("stdout is required")
	}

	frame, err := readJSONLine(stdin, maxTaskFrameBytes)
	if err != nil {
		return fmt.Errorf("read task: %w", err)
	}
	var task workercontract.Task
	if err := strictDecode(frame, &task); err != nil {
		return fmt.Errorf("decode task: %w", err)
	}
	if err := task.Validate(); err != nil {
		return fmt.Errorf("validate task: %w", err)
	}

	timeout := deadlineForTask(cfg.timeout, task)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var result workercontract.Result
	switch cfg.mode {
	case "demo":
		result = demoResult(task)
	case "openai":
		result, err = openAIResult(ctx, cfg, task)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported worker mode %q", cfg.mode)
	}
	if err := result.ValidateFor(task); err != nil {
		return fmt.Errorf("validate result: %w", err)
	}
	if err := writeResult(stdout, result); err != nil {
		return fmt.Errorf("write result: %w", err)
	}
	return nil
}

func parseConfig(args []string, stderr io.Writer) (workerConfig, error) {
	timeoutDefault := defaultTimeout
	if raw := strings.TrimSpace(os.Getenv("HARNESS_WORKER_TIMEOUT")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return workerConfig{}, fmt.Errorf("parse HARNESS_WORKER_TIMEOUT: %w", err)
		}
		timeoutDefault = parsed
	}
	cfg := workerConfig{
		mode:            "demo",
		baseURL:         envOrDefault("HARNESS_WORKER_BASE_URL", defaultBaseURL),
		model:           envOrDefault("HARNESS_WORKER_MODEL", ""),
		timeout:         timeoutDefault,
		systemPrompt:    envOrDefault("HARNESS_WORKER_SYSTEM", defaultSystemPrompt),
		maxResponseBody: maxResponseBytes,
	}

	flags := flag.NewFlagSet("harness-worker", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&cfg.mode, "mode", cfg.mode, "worker mode: demo or openai")
	flags.StringVar(&cfg.baseURL, "base-url", cfg.baseURL, "OpenAI-compatible base URL")
	flags.StringVar(&cfg.model, "model", cfg.model, "chat completions model")
	flags.StringVar(&cfg.apiKey, "api-key", "", "API key (HARNESS_WORKER_API_KEY takes precedence)")
	flags.DurationVar(&cfg.timeout, "timeout", cfg.timeout, "OpenAI request timeout")
	flags.StringVar(&cfg.systemPrompt, "system", cfg.systemPrompt, "OpenAI system prompt")
	flags.Usage = func() {
		fmt.Fprintln(stderr, `Usage: harness-worker [--version] [options] < task.json

Reads one worker/contract.Task JSON line from stdin and writes one
worker/contract.Result JSON line to stdout. Errors are written to stderr.

Environment:
  HARNESS_WORKER_BASE_URL   default for --base-url
  HARNESS_WORKER_MODEL      default for --model
  HARNESS_WORKER_API_KEY    OpenAI API key; takes precedence over --api-key
  HARNESS_WORKER_TIMEOUT    default for --timeout, as a Go duration
  HARNESS_WORKER_SYSTEM     default for --system`)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return workerConfig{}, err
	}
	if flags.NArg() != 0 {
		return workerConfig{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	cfg.mode = strings.ToLower(strings.TrimSpace(cfg.mode))
	cfg.baseURL = strings.TrimSpace(cfg.baseURL)
	cfg.model = strings.TrimSpace(cfg.model)
	if cfg.mode != "demo" && cfg.mode != "openai" {
		return workerConfig{}, fmt.Errorf("--mode must be demo or openai")
	}
	if cfg.timeout <= 0 {
		return workerConfig{}, errors.New("--timeout must be positive")
	}
	if envKey := os.Getenv("HARNESS_WORKER_API_KEY"); envKey != "" {
		cfg.apiKey = envKey
	}
	if cfg.mode == "openai" {
		if cfg.model == "" {
			return workerConfig{}, errors.New("--model or HARNESS_WORKER_MODEL is required in openai mode")
		}
		if cfg.apiKey == "" {
			return workerConfig{}, errors.New("--api-key or HARNESS_WORKER_API_KEY is required in openai mode")
		}
		if err := validateBaseURL(cfg.baseURL); err != nil {
			return workerConfig{}, err
		}
	}
	return cfg, nil
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func validateBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse --base-url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("--base-url must use http or https")
	}
	if parsed.Host == "" {
		return errors.New("--base-url must include a host")
	}
	return nil
}

func deadlineForTask(configured time.Duration, task workercontract.Task) time.Duration {
	taskLimit := time.Duration(task.Limits.TimeoutSeconds) * time.Second
	if taskLimit > 0 && taskLimit < configured {
		return taskLimit
	}
	return configured
}

func demoResult(task workercontract.Task) workercontract.Result {
	payload := marshalPayload(map[string]any{
		"mode":    "demo",
		"action":  task.Action,
		"task_id": task.TaskID,
	})
	if len(payload) > task.Limits.MaxPayloadBytes {
		payload = nil
	}
	if isPlanningAction(task.Action) {
		return demoPlanResult(task, payload)
	}
	return workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind: "finding",
			Description: fmt.Sprintf(
				"demo worker produced a finding for task %s with action %s from prompt %q",
				truncateText(task.TaskID, 256),
				truncateText(task.Action, 128),
				truncateText(task.Prompt, 512),
			),
			Payload:      payload,
			EvidenceRefs: []string{promptEvidenceRef(task.Prompt)},
		}},
		Reason: "demo worker produced a finding proposal for consumer review",
	}
}

// demoPlanResult exercises the planning path without a model: it records a
// plan fact and, when the prompt exposes Fact IDs, suggests one bounded explore
// step. The server still decides whether the direction is acceptable.
func demoPlanResult(task workercontract.Task, payload json.RawMessage) workercontract.Result {
	from := promptFactIDs(task.Prompt)
	if len(from) > 2 {
		from = from[:2]
	}
	result := workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind: core.FactPlan,
			Description: fmt.Sprintf(
				"demo planner chose the next direction for task %s with action %s from prompt %q",
				truncateText(task.TaskID, 256),
				truncateText(task.Action, 128),
				truncateText(task.Prompt, 512),
			),
			Payload: payload,
		}},
		Reason: "demo planner recorded a plan and proposed the next explore step",
	}
	if len(from) > 0 {
		result.IntentProposals = []workercontract.IntentProposal{{
			From:      from,
			Kind:      core.IntentExplore,
			Action:    "explore",
			Rationale: "demo planner proposes the next bounded explore step from the cited facts",
		}}
	}
	return result
}

func isPlanningAction(action string) bool {
	switch strings.TrimSpace(strings.ToLower(action)) {
	case "bootstrap", "reason":
		return true
	default:
		return false
	}
}

// promptFactIDs extracts anchorable Fact IDs from the deterministic
// "- <id> [kind]" lines rendered by the shipped packs. Plan, negative and
// goal-candidate facts are skipped because the server rejects them as premises.
// It is a demo helper, not a protocol parser.
func promptFactIDs(prompt string) []string {
	seen := make(map[string]struct{})
	ids := make([]string, 0, 4)
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		fields := strings.Fields(line[2:])
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "f-") {
			continue
		}
		kind := strings.Trim(fields[1], "[]")
		switch kind {
		case "plan", "negative", "goal_candidate":
			continue
		}
		id := fields[0]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func openAIResult(ctx context.Context, cfg workerConfig, task workercontract.Task) (workercontract.Result, error) {
	taskJSON, err := json.Marshal(task)
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("encode task for model: %w", err)
	}
	messages := make([]chatMessage, 0, 2)
	if cfg.systemPrompt != "" {
		messages = append(messages, chatMessage{Role: "system", Content: cfg.systemPrompt})
	}
	messages = append(messages, chatMessage{
		Role: "user",
		Content: "Return one worker/contract.Result JSON object for this task. " +
			"Use schema_version 1, echo task_id exactly, and do not claim project completion. " +
			"For reason or bootstrap actions, include one conclusion fact with kind \"plan\" and optionally " +
			"up to four intent_proposals; each proposal needs from (existing Fact IDs), kind \"explore\", " +
			"an action declared by the pack, and a short rationale.\n\nTask JSON:\n" + string(taskJSON),
	})
	requestBody, err := json.Marshal(chatCompletionRequest{Model: cfg.model, Messages: messages})
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("encode chat request: %w", err)
	}
	endpoint := strings.TrimRight(cfg.baseURL, "/") + "/v1/chat/completions"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("create chat request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	client := cfg.httpClient
	if client == nil {
		client = &http.Client{Timeout: cfg.timeout}
	}
	response, err := client.Do(request)
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("call chat completions: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return workercontract.Result{}, fmt.Errorf("chat completions returned HTTP %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}
	responseBody, err := readBounded(response.Body, cfg.maxResponseBody)
	if err != nil {
		return workercontract.Result{}, fmt.Errorf("read chat completion response: %w", err)
	}
	var completion chatCompletionResponse
	if err := json.Unmarshal(responseBody, &completion); err != nil {
		return workercontract.Result{}, fmt.Errorf("decode chat completion response: %w", err)
	}
	if len(completion.Choices) == 0 {
		return workercontract.Result{}, errors.New("chat completion response has no choices")
	}
	content := completion.Choices[0].Message.Content

	var result workercontract.Result
	if err := strictDecode([]byte(content), &result); err == nil {
		if err := result.ValidateFor(task); err == nil {
			return result, nil
		}
	}
	return openAIFallbackResult(task, cfg.model, content), nil
}

func openAIFallbackResult(task workercontract.Task, model, content string) workercontract.Result {
	summary := strings.TrimSpace(content)
	if summary == "" {
		summary = "empty model response"
	}
	summary = truncateText(summary, 2048)
	payload := marshalPayload(map[string]any{
		"mode":           "openai_fallback",
		"action":         task.Action,
		"task_id":        task.TaskID,
		"model":          model,
		"content_sha256": hashText(content),
	})
	if len(payload) > task.Limits.MaxPayloadBytes {
		payload = nil
	}
	return workercontract.Result{
		SchemaVersion: workercontract.SchemaVersion,
		TaskID:        task.TaskID,
		ConclusionFacts: []workercontract.FactProposal{{
			Kind: "finding",
			Description: fmt.Sprintf(
				"openai worker output for task %s with action %s was wrapped as a finding: %s",
				truncateText(task.TaskID, 256),
				truncateText(task.Action, 128),
				summary,
			),
			Payload:      payload,
			EvidenceRefs: []string{"artifact:sha256:" + hashText(content)},
		}},
		Reason: "model content did not validate as a worker result and was preserved as a finding proposal",
	}
}

func marshalPayload(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}

func promptEvidenceRef(prompt string) string {
	return "artifact:sha256:" + hashText(prompt)
}

func hashText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func truncateText(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}

func readJSONLine(reader io.Reader, limit int) ([]byte, error) {
	if reader == nil {
		return nil, errors.New("input reader is nil")
	}
	if limit <= 0 {
		return nil, errors.New("input limit must be positive")
	}
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("task frame is larger than %d bytes", limit)
	}
	if len(data) == 0 {
		return nil, errors.New("task frame is empty")
	}
	if bytes.HasSuffix(data, []byte("\n")) {
		data = data[:len(data)-1]
	}
	if len(data) == 0 {
		return nil, errors.New("task frame is empty")
	}
	if bytes.ContainsAny(data, "\r\n") {
		return nil, errors.New("task must be exactly one JSONL frame")
	}
	return data, nil
}

func strictDecode(data []byte, value any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("JSON document is empty")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("JSON document contains more than one value")
		}
		return fmt.Errorf("decode trailing JSON: %w", err)
	}
	return nil
}

func readBounded(reader io.Reader, limit int) ([]byte, error) {
	if reader == nil {
		return nil, errors.New("response reader is nil")
	}
	if limit <= 0 {
		return nil, errors.New("response limit must be positive")
	}
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("response is larger than %d bytes", limit)
	}
	return data, nil
}

func writeResult(writer io.Writer, result workercontract.Result) error {
	frame, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if len(frame) > maxResultFrameBytes {
		return fmt.Errorf("result frame is %d bytes, limit is %d", len(frame), maxResultFrameBytes)
	}
	frame = append(frame, '\n')
	_, err = writer.Write(frame)
	return err
}
