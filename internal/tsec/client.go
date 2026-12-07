package tsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultRequestsPerSecond is the platform request budget.
	DefaultRequestsPerSecond = 3.0
	// DefaultBurst is the platform's short-term request burst allowance.
	DefaultBurst = 3
	// DefaultInstanceLimit is the number of simultaneously started challenges.
	DefaultInstanceLimit = 3

	defaultTimeout         = 30 * time.Second
	defaultRetryDelay      = time.Second
	maxResponseBytes       = 4 << 20
	challengePath          = "/openapi/v1/challenges"
	benchmarkTokenHeader   = "BENCHMARK_TOKEN"
	tokenRedactionPlacehol = "[REDACTED]"
)

// ErrorCode is one documented TSecBench control-plane error code.
type ErrorCode string

const (
	ErrorTaskNotFound        ErrorCode = "task_not_found"
	ErrorChallengeNotFound   ErrorCode = "challenge_not_found"
	ErrorInvalidState        ErrorCode = "invalid_state"
	ErrorDuplicate           ErrorCode = "duplicate"
	ErrorResourceUnavailable ErrorCode = "resource_unavailable"
	ErrorInternal            ErrorCode = "internal_error"
	ErrorValidation          ErrorCode = "validation_error"
	ErrorMalformedResponse   ErrorCode = "malformed_response"
	ErrorInstanceLimit       ErrorCode = "instance_limit"
)

// APIError is a strict, token-safe projection of a TSec API failure.
type APIError struct {
	Status  int
	Code    ErrorCode
	Message string
	Detail  json.RawMessage
}

// Error implements error without exposing response bodies or credentials.
func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Status > 0 && e.Code != "" {
		return fmt.Sprintf("tsec API HTTP %d %s: %s", e.Status, e.Code, e.Message)
	}
	if e.Code != "" {
		return fmt.Sprintf("tsec API %s: %s", e.Code, e.Message)
	}
	return "tsec API: " + e.Message
}

// Config configures one TSec API client.
type Config struct {
	BaseURL           string
	Token             string
	RequestsPerSecond float64
	Burst             int
	InstanceLimit     int
	Timeout           time.Duration
	RetryDelay        time.Duration
	HTTPClient        *http.Client
}

// LoadConfigFromEnv reads BENCHMARK_BASE_URL and BENCHMARK_TOKEN.
func LoadConfigFromEnv() (Config, error) {
	baseURL := strings.TrimSpace(getenv("BENCHMARK_BASE_URL"))
	token := strings.TrimSpace(getenv("BENCHMARK_TOKEN"))
	if baseURL == "" {
		return Config{}, errors.New("BENCHMARK_BASE_URL is required")
	}
	if token == "" {
		return Config{}, errors.New("BENCHMARK_TOKEN is required")
	}
	return Config{BaseURL: baseURL, Token: token}, nil
}

// LoadConfig is an alias for LoadConfigFromEnv.
func LoadConfig() (Config, error) { return LoadConfigFromEnv() }

// Option configures a client after config defaults are applied.
type Option func(*Client) error

// Limiter gates one API request. The default implementation is a 3 req/s,
// burst-3 token bucket shared by all methods on a client.
type Limiter interface {
	Wait(context.Context) error
}

// WithHTTPClient installs a caller-owned HTTP client. TLS and proxy behavior
// remain the caller's responsibility.
func WithHTTPClient(client *http.Client) Option {
	return func(target *Client) error {
		if client == nil {
			return errors.New("HTTP client is nil")
		}
		target.httpClient = client
		return nil
	}
}

// WithLimiter replaces the default rate limiter.
func WithLimiter(limiter Limiter) Option {
	return func(target *Client) error {
		if limiter == nil {
			return errors.New("limiter is nil")
		}
		target.limiter = limiter
		return nil
	}
}

// WithInstanceLimit changes the tracked started-instance limit.
func WithInstanceLimit(limit int) Option {
	return func(target *Client) error {
		if limit <= 0 {
			return errors.New("instance limit must be positive")
		}
		target.instances = newInstanceRegistry(limit)
		return nil
	}
}

// WithRetryDelay changes the single 429 retry delay.
func WithRetryDelay(delay time.Duration) Option {
	return func(target *Client) error {
		if delay < 0 {
			return errors.New("retry delay must not be negative")
		}
		target.retryDelay = delay
		return nil
	}
}

// Client is a strict TSecBench Challenges API client.
type Client struct {
	base       *url.URL
	token      string
	httpClient *http.Client
	limiter    Limiter
	instances  *instanceRegistry
	retryDelay time.Duration
}

// New constructs a client from Config.
func New(config Config, options ...Option) (*Client, error) {
	config.BaseURL = strings.TrimSpace(config.BaseURL)
	config.Token = strings.TrimSpace(config.Token)
	if config.BaseURL == "" {
		return nil, errors.New("TSec base URL is required")
	}
	if config.Token == "" {
		return nil, errors.New("TSec token is required")
	}
	base, err := url.Parse(config.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse TSec base URL: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("TSec base URL scheme must be http or https")
	}
	if base.Host == "" {
		return nil, errors.New("TSec base URL host is required")
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("TSec base URL must not contain a query or fragment")
	}
	base.Path = strings.TrimRight(base.Path, "/")

	if config.RequestsPerSecond < 0 || config.Burst < 0 || config.InstanceLimit < 0 || config.Timeout < 0 || config.RetryDelay < 0 {
		return nil, errors.New("TSec client numeric settings must not be negative")
	}
	rate := config.RequestsPerSecond
	if rate == 0 {
		rate = DefaultRequestsPerSecond
	}
	burst := config.Burst
	if burst == 0 {
		burst = DefaultBurst
	}
	limit := config.InstanceLimit
	if limit == 0 {
		limit = DefaultInstanceLimit
	}
	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	retryDelay := config.RetryDelay
	if retryDelay == 0 {
		retryDelay = defaultRetryDelay
	}
	httpClient := config.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	client := &Client{
		base:       base,
		token:      config.Token,
		httpClient: httpClient,
		limiter:    newTokenBucket(rate, burst),
		instances:  newInstanceRegistry(limit),
		retryDelay: retryDelay,
	}
	for _, option := range options {
		if option == nil {
			continue
		}
		if err := option(client); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// NewClient is the two-argument convenience constructor used by small tools.
func NewClient(baseURL, token string, options ...Option) (*Client, error) {
	return New(Config{BaseURL: baseURL, Token: token}, options...)
}

// Challenge is one entry from GET /openapi/v1/challenges.
type Challenge struct {
	UniqueCode       string   `json:"unique_code"`
	Description      string   `json:"description"`
	Difficulty       string   `json:"difficulty"`
	Level            int      `json:"level"`
	TotalScore       int      `json:"total_score"`
	FlagCount        int      `json:"flag_count"`
	CorrectFlagCount int      `json:"correct_flag_count"`
	IsCompleted      bool     `json:"is_completed"`
	ContainerStatus  string   `json:"container_status"`
	ContainerAddr    []string `json:"container_addr"`
}

// StartResult is returned after a challenge container has been started.
type StartResult struct {
	UniqueCode    string   `json:"unique_code"`
	ContainerAddr []string `json:"container_addr"`
}

// HintResult contains an optional score-affecting challenge hint.
type HintResult struct {
	UniqueCode string  `json:"unique_code"`
	Hint       *string `json:"hint"`
}

// SubmitResult is the platform's judgement of one flag submission.
type SubmitResult struct {
	Correct          bool `json:"correct"`
	Awarded          int  `json:"awarded"`
	CumulativeScore  int  `json:"cumulative_score"`
	CorrectFlagCount int  `json:"correct_flag_count"`
	TotalFlagCount   int  `json:"total_flag_count"`
	MatchedFlagIndex *int `json:"matched_flag_index"`
}

// CloseResult reports challenge instance release.
type CloseResult struct {
	UniqueCode string `json:"unique_code"`
	Closed     bool   `json:"closed"`
}

// ListChallenges returns every challenge and its current progress.
func (c *Client) ListChallenges(ctx context.Context) ([]Challenge, error) {
	var challenges []Challenge
	if err := c.do(ctx, http.MethodGet, challengePath, nil, nil, &challenges, false); err != nil {
		return nil, err
	}
	for i, challenge := range challenges {
		if err := validateUniqueCode(challenge.UniqueCode); err != nil {
			return nil, malformedResponse("challenge[%d].unique_code is invalid: %v", i, err)
		}
		if challenge.Level < 0 || challenge.TotalScore < 0 || challenge.FlagCount < 0 ||
			challenge.CorrectFlagCount < 0 || challenge.CorrectFlagCount > challenge.FlagCount {
			return nil, malformedResponse("challenge[%d] has invalid progress fields", i)
		}
	}
	return challenges, nil
}

// Start starts (or idempotently reuses) one challenge container. The client
// accounts for started instances locally so a single process cannot exceed the
// platform's three-instance ceiling.
func (c *Client) Start(ctx context.Context, uniqueCode string) (StartResult, error) {
	if c == nil || c.instances == nil {
		return StartResult{}, errors.New("TSec client is not configured")
	}
	if err := validateUniqueCode(uniqueCode); err != nil {
		return StartResult{}, err
	}
	if err := c.instances.register(uniqueCode); err != nil {
		return StartResult{}, err
	}
	query := url.Values{"unique_code": []string{uniqueCode}}
	var result StartResult
	if err := c.do(ctx, http.MethodPost, challengePath+"/start", query, nil, &result, false); err != nil {
		c.instances.release(uniqueCode)
		return StartResult{}, err
	}
	if result.UniqueCode != uniqueCode {
		c.instances.release(uniqueCode)
		return StartResult{}, malformedResponse("start response unique_code mismatch")
	}
	return result, nil
}

// Submit submits one candidate flag.
func (c *Client) Submit(ctx context.Context, uniqueCode, flag string) (SubmitResult, error) {
	if err := validateUniqueCode(uniqueCode); err != nil {
		return SubmitResult{}, err
	}
	if strings.TrimSpace(flag) == "" {
		return SubmitResult{}, errors.New("flag is required")
	}
	if len(flag) > 4096 {
		return SubmitResult{}, errors.New("flag exceeds 4096 bytes")
	}
	body := struct {
		UniqueCode string `json:"unique_code"`
		Flag       string `json:"flag"`
	}{UniqueCode: uniqueCode, Flag: flag}
	var result SubmitResult
	if err := c.do(ctx, http.MethodPost, challengePath+"/submit", nil, body, &result, false); err != nil {
		return SubmitResult{}, err
	}
	if result.Awarded < 0 || result.CumulativeScore < 0 || result.CorrectFlagCount < 0 || result.TotalFlagCount < 0 {
		return SubmitResult{}, malformedResponse("submit response contains negative counters")
	}
	return result, nil
}

// Hint fetches the challenge hint. This can reduce the final challenge score;
// callers must opt in explicitly.
func (c *Client) Hint(ctx context.Context, uniqueCode string) (HintResult, error) {
	if err := validateUniqueCode(uniqueCode); err != nil {
		return HintResult{}, err
	}
	query := url.Values{"unique_code": []string{uniqueCode}}
	var result HintResult
	if err := c.do(ctx, http.MethodGet, challengePath+"/hint", query, nil, &result, false); err != nil {
		return HintResult{}, err
	}
	if result.UniqueCode != uniqueCode {
		return HintResult{}, malformedResponse("hint response unique_code mismatch")
	}
	return result, nil
}

// Close releases one challenge container even when the platform reports that
// the container was already stopped.
func (c *Client) Close(ctx context.Context, uniqueCode string) (CloseResult, error) {
	if c == nil || c.instances == nil {
		return CloseResult{}, errors.New("TSec client is not configured")
	}
	if err := validateUniqueCode(uniqueCode); err != nil {
		return CloseResult{}, err
	}
	defer c.instances.release(uniqueCode)
	query := url.Values{"unique_code": []string{uniqueCode}}
	var result CloseResult
	if err := c.do(ctx, http.MethodPost, challengePath+"/close", query, nil, &result, false); err != nil {
		return CloseResult{}, err
	}
	if result.UniqueCode != uniqueCode {
		return CloseResult{}, malformedResponse("close response unique_code mismatch")
	}
	return result, nil
}

// StartChallenge, SubmitFlag, GetHint and CloseChallenge are compatibility
// aliases for callers that use the upstream SDK's vocabulary.
func (c *Client) StartChallenge(ctx context.Context, code string) (StartResult, error) {
	return c.Start(ctx, code)
}
func (c *Client) SubmitFlag(ctx context.Context, code, flag string) (SubmitResult, error) {
	return c.Submit(ctx, code, flag)
}
func (c *Client) GetHint(ctx context.Context, code string) (HintResult, error) {
	return c.Hint(ctx, code)
}
func (c *Client) CloseChallenge(ctx context.Context, code string) (CloseResult, error) {
	return c.Close(ctx, code)
}

// OpenInstances returns the sorted set of locally tracked started challenges.
func (c *Client) OpenInstances() []string {
	if c == nil || c.instances == nil {
		return nil
	}
	return c.instances.openCodes()
}

// ClassifyError returns the documented TSec error code carried by err.
func ClassifyError(err error) ErrorCode {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}

// ErrorCodeOf is an alias for ClassifyError.
func ErrorCodeOf(err error) ErrorCode { return ClassifyError(err) }

// IsErrorCode reports whether err carries the given TSec platform code.
func IsErrorCode(err error, code ErrorCode) bool {
	return ClassifyError(err) == code
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any, retried bool) error {
	if c == nil || c.base == nil || c.httpClient == nil || c.limiter == nil {
		return errors.New("TSec client is not configured")
	}
	if ctx == nil {
		return errors.New("request context is nil")
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return err
	}
	target := *c.base
	target.Path = strings.TrimRight(c.base.Path, "/") + path
	target.RawPath = ""
	target.RawQuery = query.Encode()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode TSec request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return fmt.Errorf("create TSec request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set(benchmarkTokenHeader, c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return c.safeError(fmt.Errorf("TSec request %s %s failed: %w", method, path, err))
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests && !retried {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		if c.retryDelay > 0 {
			timer := time.NewTimer(c.retryDelay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
		return c.do(ctx, method, path, query, body, out, true)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return c.decodeError(response)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxResponseBytes))
		return nil
	}
	if err := decodeStrict(response.Body, out); err != nil {
		return &APIError{Status: response.StatusCode, Code: ErrorMalformedResponse, Message: "invalid JSON response"}
	}
	return nil
}

func (c *Client) decodeError(response *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return &APIError{Status: response.StatusCode, Code: ErrorMalformedResponse, Message: "could not read error response"}
	}
	if len(body) > maxResponseBytes {
		return &APIError{Status: response.StatusCode, Code: ErrorMalformedResponse, Message: "error response exceeds size limit"}
	}
	message := http.StatusText(response.StatusCode)
	code := ErrorCode("")
	var detail json.RawMessage
	var payload struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	if len(body) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err == nil && ensureDecoderEOF(decoder) == nil {
			code = ErrorCode(strings.TrimSpace(payload.Code))
			if strings.TrimSpace(payload.Message) != "" {
				message = payload.Message
			}
			detail = payload.Detail
		} else if response.StatusCode == http.StatusUnprocessableEntity {
			code = ErrorValidation
			message = "request validation failed"
			detail = append(json.RawMessage(nil), body...)
		} else {
			code = ErrorMalformedResponse
			message = "malformed TSec error response"
		}
	} else if response.StatusCode == http.StatusUnprocessableEntity {
		code = ErrorValidation
		message = "request validation failed"
	}
	if code == "" {
		code = ErrorInternal
	}
	if c != nil && c.token != "" && len(detail) > 0 {
		detail = bytes.ReplaceAll(detail, []byte(c.token), []byte(tokenRedactionPlacehol))
	}
	return &APIError{
		Status:  response.StatusCode,
		Code:    code,
		Message: c.redact(message),
		Detail:  append(json.RawMessage(nil), detail...),
	}
}

func (c *Client) safeError(err error) error {
	if err == nil || c == nil || c.token == "" {
		return err
	}
	return &tokenSafeError{err: err, message: c.redact(err.Error())}
}

type tokenSafeError struct {
	err     error
	message string
}

func (e *tokenSafeError) Error() string { return e.message }
func (e *tokenSafeError) Unwrap() error { return e.err }

func (c *Client) redact(value string) string {
	if c == nil || c.token == "" {
		return value
	}
	return strings.ReplaceAll(value, c.token, tokenRedactionPlacehol)
}

func decodeStrict(reader io.Reader, target any) error {
	if target == nil {
		return errors.New("decode target is nil")
	}
	body, err := io.ReadAll(io.LimitReader(reader, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return errors.New("response exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return ensureDecoderEOF(decoder)
}

func malformedResponse(format string, args ...any) *APIError {
	return &APIError{Code: ErrorMalformedResponse, Message: fmt.Sprintf(format, args...)}
}

func ensureDecoderEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("response contains more than one JSON value")
		}
		return err
	}
	return nil
}

func validateUniqueCode(code string) error {
	if strings.TrimSpace(code) == "" {
		return errors.New("unique_code is required")
	}
	if strings.ContainsAny(code, "\x00\r\n") {
		return errors.New("unique_code contains an invalid character")
	}
	return nil
}

type instanceRegistry struct {
	mu    sync.Mutex
	limit int
	open  map[string]struct{}
}

func newInstanceRegistry(limit int) *instanceRegistry {
	return &instanceRegistry{limit: limit, open: make(map[string]struct{})}
}

func (r *instanceRegistry) register(code string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.open[code]; ok {
		return nil
	}
	if len(r.open) >= r.limit {
		return &APIError{Code: ErrorInstanceLimit, Message: fmt.Sprintf("concurrent instance limit reached (%d)", r.limit)}
	}
	r.open[code] = struct{}{}
	return nil
}

func (r *instanceRegistry) release(code string) {
	r.mu.Lock()
	delete(r.open, code)
	r.mu.Unlock()
}

func (r *instanceRegistry) openCodes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	codes := make([]string, 0, len(r.open))
	for code := range r.open {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
}

// tokenBucket is a context-aware token bucket with a monotonic injected clock.
type tokenBucket struct {
	mu       sync.Mutex
	rate     float64
	capacity float64
	tokens   float64
	last     time.Time
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
}

func newTokenBucket(rate float64, capacity int) *tokenBucket {
	return &tokenBucket{
		rate: rate, capacity: float64(capacity), tokens: float64(capacity),
		now: time.Now, sleep: sleepContext,
	}
}

func (b *tokenBucket) Wait(ctx context.Context) error {
	if ctx == nil {
		return errors.New("limiter context is nil")
	}
	for {
		b.mu.Lock()
		now := b.now()
		if b.last.IsZero() {
			b.last = now
		}
		if elapsed := now.Sub(b.last); elapsed > 0 {
			b.tokens += elapsed.Seconds() * b.rate
			if b.tokens > b.capacity {
				b.tokens = b.capacity
			}
			b.last = now
		}
		if b.tokens >= 1 {
			b.tokens--
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration(((1 - b.tokens) / b.rate) * float64(time.Second))
		if wait <= 0 {
			wait = time.Nanosecond
		}
		b.mu.Unlock()
		if err := b.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Keep tests and embedders from accidentally depending on os.Getenv directly.
var getenv = os.Getenv
