package arena

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// maxResponseBytes bounds how much of a platform response is read. A hostile
// or broken endpoint must not be able to exhaust the agent's memory before the
// first flag is submitted.
const maxResponseBytes = 8 << 20

// HTTP is the declarative adapter: every platform call is described by the
// config, so a new platform is a YAML file rather than a package.
type HTTP struct {
	cfg    Config
	base   *url.URL
	client *http.Client
	header string
	token  string
	// spacing is the minimum interval between request starts.
	spacing time.Duration
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error

	mu   sync.Mutex
	next time.Time
}

// NewHTTP validates the config and resolves the credential. A declared but
// empty environment variable is an error: running unauthenticated would show
// up as a capability failure on the first submission.
func NewHTTP(cfg Config) (*HTTP, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Kind != KindHTTP {
		return nil, fmt.Errorf("arena: NewHTTP requires kind http, have %q", cfg.Kind)
	}
	base, err := url.Parse(cfg.Base.URL)
	if err != nil {
		return nil, fmt.Errorf("arena: base.url: %w", err)
	}
	timeout := 30 * time.Second
	if cfg.Base.Timeout != "" {
		timeout, err = time.ParseDuration(cfg.Base.Timeout)
		if err != nil {
			return nil, fmt.Errorf("arena: base.timeout: %w", err)
		}
	}
	adapter := &HTTP{
		cfg:    cfg,
		base:   base,
		client: &http.Client{Timeout: timeout},
		header: cfg.Base.Auth.Header,
		now:    time.Now,
		sleep:  sleepContext,
	}
	if cfg.Base.Auth.Env != "" {
		token := strings.TrimSpace(os.Getenv(cfg.Base.Auth.Env))
		if token == "" {
			return nil, fmt.Errorf("arena: base.auth.env %s is empty", cfg.Base.Auth.Env)
		}
		adapter.token = token
	}
	if cfg.Base.Rate.RequestsPerSecond > 0 {
		adapter.spacing = time.Duration(float64(time.Second) / cfg.Base.Rate.RequestsPerSecond)
	}
	return adapter, nil
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Tasks lists the arena's work. It never filters: selection is the allocator's
// decision, and hiding tasks here would silently change the score denominator.
func (a *HTTP) Tasks(ctx context.Context) ([]Task, error) {
	endpoint := a.cfg.Tasks
	doc, err := a.call(ctx, "tasks", *endpoint, "", "")
	if err != nil {
		return nil, err
	}
	itemsPath := endpoint.Items
	if itemsPath == "" {
		itemsPath = "$"
	}
	raw, ok := lookup(doc, itemsPath)
	if !ok {
		return nil, invalidResponse("tasks", "items path %q is missing", itemsPath)
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, invalidResponse("tasks", "items path %q is not an array", itemsPath)
	}

	tasks := make([]Task, 0, len(items))
	for index, item := range items {
		id, err := requiredString(item, endpoint.Fields["id"], "id", index)
		if err != nil {
			return nil, err
		}
		prompt, err := requiredString(item, endpoint.Fields["prompt"], "prompt", index)
		if err != nil {
			return nil, err
		}
		task := Task{ID: id, Prompt: prompt}
		if path := endpoint.Fields["weight"]; path != "" {
			if value, ok := lookup(item, path); ok {
				if weight, conv := asFloat(value); conv {
					task.Weight = weight
				}
			}
		}
		if path := endpoint.Fields["done"]; path != "" {
			if value, ok := lookup(item, path); ok {
				if done, conv := asBool(value); conv {
					task.Done = done
				}
			}
		}
		if path := endpoint.Fields["targets"]; path != "" {
			if value, ok := lookup(item, path); ok {
				if targets, conv := asStrings(value); conv {
					task.Targets = targets
				}
			}
		}
		if path := endpoint.Fields["artifacts"]; path != "" {
			if value, ok := lookup(item, path); ok {
				if artifacts, conv := asStrings(value); conv {
					task.Artifacts = artifacts
				}
			}
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

// Start provisions one task and returns its addresses.
func (a *HTTP) Start(ctx context.Context, id string) (Binding, error) {
	if a.cfg.Start == nil {
		return Binding{}, fmt.Errorf("arena: start: %w", ErrUnsupported)
	}
	endpoint := a.cfg.Start
	doc, err := a.call(ctx, "start", *endpoint, id, "")
	if err != nil {
		return Binding{}, err
	}
	binding := Binding{TaskID: id, Runtime: map[string]string{}}
	if endpoint.Addresses != "" {
		value, ok := lookup(doc, endpoint.Addresses)
		if !ok {
			return Binding{}, invalidResponse("start", "addresses path %q is missing", endpoint.Addresses)
		}
		targets, ok := asStrings(value)
		if !ok {
			return Binding{}, invalidResponse("start", "addresses path %q is not a list of addresses", endpoint.Addresses)
		}
		binding.Targets = targets
	} else if path := endpoint.Fields["targets"]; path != "" {
		value, ok := lookup(doc, path)
		if !ok {
			return Binding{}, invalidResponse("start", "targets path %q is missing", path)
		}
		targets, ok := asStrings(value)
		if !ok {
			return Binding{}, invalidResponse("start", "targets path %q is not a list of addresses", path)
		}
		binding.Targets = targets
	}
	if len(binding.Targets) == 0 {
		return Binding{}, invalidResponse("start", "no target address in the response; the run would have nothing to authorize")
	}
	for name, path := range endpoint.Runtime {
		if value, ok := lookup(doc, path); ok {
			if text, conv := asString(value); conv {
				binding.Runtime[name] = text
			}
		}
	}
	return binding, nil
}

// Submit sends one answer. A rejected answer is a normal Credit, never an
// error; a missing confirmation field is an error, because claiming a score
// the platform did not acknowledge is worse than conceding the task.
func (a *HTTP) Submit(ctx context.Context, id string, submission Submission) (Credit, error) {
	if a.cfg.Submit == nil {
		return Credit{}, fmt.Errorf("arena: submit: %w", ErrUnsupported)
	}
	endpoint := a.cfg.Submit
	doc, err := a.call(ctx, "submit", *endpoint, id, submission.Value)
	if err != nil {
		return Credit{}, err
	}
	credit := Credit{}
	if endpoint.Code != "" {
		if value, ok := lookup(doc, endpoint.Code); ok {
			credit.Code, _ = asString(value)
		}
	}
	if endpoint.Message != "" {
		if value, ok := lookup(doc, endpoint.Message); ok {
			credit.Message, _ = asString(value)
		}
	}
	acceptPath, want, hasWant, err := parseAcceptance(endpoint.Accepted)
	if err != nil {
		return Credit{}, invalidResponse("submit", "%v", err)
	}
	value, ok := lookup(doc, acceptPath)
	if !ok {
		return Credit{}, invalidResponse("submit", "acceptance path %q is missing", acceptPath)
	}
	if hasWant {
		text, _ := asString(value)
		credit.Accepted = text == want
	} else {
		accepted, conv := asBool(value)
		if !conv {
			return Credit{}, invalidResponse("submit", "acceptance path %q is not boolean", acceptPath)
		}
		credit.Accepted = accepted
	}
	if credit.Accepted {
		for _, path := range endpoint.Confirm {
			if _, ok := lookup(doc, path); !ok {
				return Credit{}, invalidResponse("submit", "accepted but confirmation %q is missing", path)
			}
		}
	}
	if len(endpoint.Progress) == 2 {
		done, _ := lookup(doc, endpoint.Progress[0])
		total, _ := lookup(doc, endpoint.Progress[1])
		doneText, _ := asString(done)
		totalText, _ := asString(total)
		if doneText != "" && totalText != "" {
			credit.Progress = doneText + "/" + totalText
		}
	}
	if endpoint.Value != "" {
		if value, ok := lookup(doc, endpoint.Value); ok {
			credit.Value, _ = asFloat(value)
		}
	}
	return credit, nil
}

// Close releases one task. The confirmation field is required when declared:
// "the container is gone" is an assertion the platform has to make.
func (a *HTTP) Close(ctx context.Context, id string) error {
	if a.cfg.Close == nil {
		return fmt.Errorf("arena: close: %w", ErrUnsupported)
	}
	endpoint := a.cfg.Close
	doc, err := a.call(ctx, "close", *endpoint, id, "")
	if err != nil {
		return err
	}
	for _, path := range endpoint.Confirm {
		value, ok := lookup(doc, path)
		if !ok {
			return invalidResponse("close", "confirmation %q is missing", path)
		}
		if confirmed, conv := asBool(value); conv && !confirmed {
			return invalidResponse("close", "confirmation %q is false", path)
		}
	}
	return nil
}

// Buy purchases paid information when the arena sells it.
func (a *HTTP) Buy(ctx context.Context, id string) (Info, error) {
	if a.cfg.Hint == nil {
		return Info{}, fmt.Errorf("arena: hint: %w", ErrUnsupported)
	}
	endpoint := a.cfg.Hint
	doc, err := a.call(ctx, "hint", *endpoint, id, "")
	if err != nil {
		return Info{}, err
	}
	info := Info{}
	value, ok := lookup(doc, endpoint.Fields["text"])
	if !ok {
		return Info{}, invalidResponse("hint", "text path %q is missing", endpoint.Fields["text"])
	}
	info.Text, _ = asString(value)
	if path := endpoint.Fields["cost"]; path != "" {
		if value, ok := lookup(doc, path); ok {
			cost, _ := asFloat(value)
			info.Cost.Credits = cost
		}
	}
	return info, nil
}

// Budget returns the declared budget. Live accounting is the ledger's job; an
// adapter that guessed remaining time would double-count extensions.
func (a *HTTP) Budget(context.Context) (Budget, error) {
	declared := a.cfg.DeclaredBudget()
	if declared == (Budget{}) {
		return Budget{}, fmt.Errorf("arena: budget: %w", ErrUnsupported)
	}
	return declared, nil
}

// call performs one described request and returns the decoded document.
func (a *HTTP) call(ctx context.Context, op string, endpoint Endpoint, id, submission string) (any, error) {
	if err := a.wait(ctx); err != nil {
		return nil, transportError(op, err)
	}
	method := endpoint.Method
	if method == "" {
		method = http.MethodGet
	}
	path, err := render(endpoint.Path, url.PathEscape(id), submission)
	if err != nil {
		return nil, &Error{Op: op, Kind: KindInvalidResponse, Message: err.Error()}
	}
	target := *a.base
	target.Path = strings.TrimSuffix(a.base.Path, "/") + path
	query := target.Query()
	for name, template := range endpoint.Query {
		value, err := render(template, id, submission)
		if err != nil {
			return nil, &Error{Op: op, Kind: KindInvalidResponse, Message: err.Error()}
		}
		query.Set(name, value)
	}
	if endpoint.ParamsIn == "query" && endpoint.IDParam != "" {
		query.Set(endpoint.IDParam, id)
	}
	target.RawQuery = query.Encode()

	var body io.Reader
	if endpoint.ParamsIn == "body" && len(endpoint.Body) > 0 {
		payload := make(map[string]string, len(endpoint.Body))
		for name, template := range endpoint.Body {
			value, err := render(template, id, submission)
			if err != nil {
				return nil, &Error{Op: op, Kind: KindInvalidResponse, Message: err.Error()}
			}
			payload[name] = value
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, &Error{Op: op, Kind: KindInvalidResponse, Err: err}
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, &Error{Op: op, Kind: KindTransport, Err: err}
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if a.header != "" && a.token != "" {
		request.Header.Set(a.header, a.token)
	}

	response, err := a.client.Do(request)
	if err != nil {
		return nil, transportError(op, err)
	}
	defer response.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if readErr != nil {
		return nil, transportError(op, readErr)
	}

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, errorFromResponse(op, response.StatusCode, raw)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var doc any
	if err := decoder.Decode(&doc); err != nil {
		return nil, invalidResponse(op, "response is not JSON: %s", snippet(raw))
	}
	return doc, nil
}

// wait enforces the configured request pacing.
func (a *HTTP) wait(ctx context.Context) error {
	if a.spacing <= 0 {
		return nil
	}
	a.mu.Lock()
	now := a.now()
	start := now
	if a.next.After(now) {
		start = a.next
	}
	a.next = start.Add(a.spacing)
	a.mu.Unlock()
	if delay := start.Sub(now); delay > 0 {
		return a.sleep(ctx, delay)
	}
	return nil
}

func errorFromResponse(op string, status int, raw []byte) *Error {
	failure := &Error{Op: op, Kind: statusKind(status), Status: status}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err == nil {
		for _, key := range []string{"code", "error", "detail"} {
			if value, ok := document[key]; ok {
				if text, conv := asString(value); conv && text != "" {
					failure.Code = text
					break
				}
			}
		}
		for _, key := range []string{"message", "detail", "error_description"} {
			if value, ok := document[key]; ok {
				if text, conv := asString(value); conv && text != "" {
					failure.Message = text
					break
				}
			}
		}
	}
	if failure.Message == "" {
		failure.Message = snippet(raw)
	}
	return failure
}

func invalidResponse(op, format string, args ...any) *Error {
	return &Error{Op: op, Kind: KindInvalidResponse, Message: fmt.Sprintf(format, args...)}
}

func requiredString(doc any, path, name string, index int) (string, error) {
	if path == "" {
		return "", invalidResponse("tasks", "item %d has no configured field for %s", index, name)
	}
	value, ok := lookup(doc, path)
	if !ok {
		return "", invalidResponse("tasks", "item %d: %s path %q is missing", index, name, path)
	}
	text, ok := asString(value)
	if !ok || text == "" {
		return "", invalidResponse("tasks", "item %d: %s path %q is not a non-empty string", index, name, path)
	}
	return text, nil
}

// snippet keeps an error readable without dumping a whole page.
func snippet(raw []byte) string {
	text := strings.Join(strings.Fields(string(raw)), " ")
	if len(text) > 160 {
		text = text[:160] + "..."
	}
	if text == "" {
		return "(empty body)"
	}
	return text
}
