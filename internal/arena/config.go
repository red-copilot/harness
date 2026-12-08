package arena

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the declarative description of one arena. Every field is data: no
// value here selects a code path by platform name.
type Config struct {
	APIVersion string       `json:"apiVersion" yaml:"apiVersion"`
	Kind       string       `json:"kind" yaml:"kind"`
	Base       Base         `json:"base,omitempty" yaml:"base,omitempty"`
	Tasks      *Endpoint    `json:"tasks,omitempty" yaml:"tasks,omitempty"`
	Start      *Endpoint    `json:"start,omitempty" yaml:"start,omitempty"`
	Submit     *Endpoint    `json:"submit,omitempty" yaml:"submit,omitempty"`
	Close      *Endpoint    `json:"close,omitempty" yaml:"close,omitempty"`
	Hint       *Endpoint    `json:"hint,omitempty" yaml:"hint,omitempty"`
	Static     *Static      `json:"static,omitempty" yaml:"static,omitempty"`
	File       *File        `json:"file,omitempty" yaml:"file,omitempty"`
	Budget     BudgetConfig `json:"budget,omitempty" yaml:"budget,omitempty"`
	Credit     CreditConfig `json:"credit,omitempty" yaml:"credit,omitempty"`
}

// Base holds where the platform lives and how to authenticate.
type Base struct {
	URL     string `json:"url" yaml:"url"`
	Auth    Auth   `json:"auth,omitempty" yaml:"auth,omitempty"`
	Rate    Rate   `json:"rate,omitempty" yaml:"rate,omitempty"`
	Timeout string `json:"timeout,omitempty" yaml:"timeout,omitempty"`
}

// Auth names the credential header and the environment variable that carries
// it. The value is read at Open time and never stored in an error or a log.
type Auth struct {
	Header string `json:"header" yaml:"header"`
	Env    string `json:"env" yaml:"env"`
}

// Rate caps request pacing. Zero means no client-side pacing; the platform's
// own 429 is still honoured as a typed failure.
type Rate struct {
	RequestsPerSecond float64 `json:"requests_per_second" yaml:"requests_per_second"`
}

// Static describes a single already-provisioned target, for engagements that
// have no task pool and no submission API.
type Static struct {
	ID      string   `json:"id,omitempty" yaml:"id,omitempty"`
	Prompt  string   `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Targets []string `json:"targets,omitempty" yaml:"targets,omitempty"`
	Weight  float64  `json:"weight,omitempty" yaml:"weight,omitempty"`
}

// File describes an offline arena: tasks from a list, submissions appended to
// a result file for a judge that runs later.
type File struct {
	Tasks   string `json:"tasks" yaml:"tasks"`
	Results string `json:"results" yaml:"results"`
}

// Endpoint is one platform call. The same shape covers list, start, submit,
// close and hint; validation enforces which fields each role must set.
type Endpoint struct {
	Method   string            `json:"method,omitempty" yaml:"method,omitempty"`
	Path     string            `json:"path" yaml:"path"`
	ParamsIn string            `json:"params_in,omitempty" yaml:"params_in,omitempty"`
	IDParam  string            `json:"id_param,omitempty" yaml:"id_param,omitempty"`
	Query    map[string]string `json:"query,omitempty" yaml:"query,omitempty"`
	Body     map[string]string `json:"body,omitempty" yaml:"body,omitempty"`

	// Response extraction. Items is the list path for tasks; Fields maps a
	// logical name (id, prompt, weight, done, targets, artifacts, text, cost)
	// to a document path.
	Items     string            `json:"items,omitempty" yaml:"items,omitempty"`
	Fields    map[string]string `json:"fields,omitempty" yaml:"fields,omitempty"`
	Addresses string            `json:"addresses,omitempty" yaml:"addresses,omitempty"`
	Runtime   map[string]string `json:"runtime,omitempty" yaml:"runtime,omitempty"`

	// Accepted is either a boolean path ("correct") or a path with an expected
	// value ("code==accepted"). Confirm lists paths that must be present, and
	// true when boolean, for the call to count as acknowledged.
	Accepted string   `json:"accepted,omitempty" yaml:"accepted,omitempty"`
	Confirm  []string `json:"confirm,omitempty" yaml:"confirm,omitempty"`
	Code     string   `json:"code,omitempty" yaml:"code,omitempty"`
	Message  string   `json:"message,omitempty" yaml:"message,omitempty"`
	Progress []string `json:"progress,omitempty" yaml:"progress,omitempty"`
	Value    string   `json:"value,omitempty" yaml:"value,omitempty"`
}

// BudgetConfig mirrors Budget in YAML. Zero values are "not declared".
type BudgetConfig struct {
	RunSeconds            int  `json:"run_seconds,omitempty" yaml:"run_seconds,omitempty"`
	TaskSeconds           int  `json:"task_seconds,omitempty" yaml:"task_seconds,omitempty"`
	Concurrency           int  `json:"concurrency,omitempty" yaml:"concurrency,omitempty"`
	ExtendOnAcceptSeconds int  `json:"extend_on_accept_seconds,omitempty" yaml:"extend_on_accept_seconds,omitempty"`
	CostScored            bool `json:"cost_scored,omitempty" yaml:"cost_scored,omitempty"`
}

// CreditConfig describes how the arena ranks submissions.
type CreditConfig struct {
	Partial  bool   `json:"partial,omitempty" yaml:"partial,omitempty"`
	Tiebreak string `json:"tiebreak,omitempty" yaml:"tiebreak,omitempty"`
}

const (
	// APIVersion is the only schema this build accepts.
	APIVersion = "arena/v1"

	KindHTTP   = "http"
	KindFile   = "file"
	KindStatic = "static"
)

// Load reads a config with strict field checking: an unknown key is a typo,
// and a typo in a competition config must fail before the run, not during it.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("arena: read config: %w", err)
	}
	var config Config
	if err := decodeStrict(path, raw, &config); err != nil {
		return Config{}, err
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// decodeStrict decodes JSON or YAML by extension and rejects unknown fields: a
// typo in a competition config must fail before the run, not silently drop a
// field.
func decodeStrict(path string, raw []byte, target any) error {
	if strings.EqualFold(filepath.Ext(path), ".json") {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(target); err != nil {
			return fmt.Errorf("arena: decode %s: %w", path, err)
		}
		return nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("arena: decode %s: %w", path, err)
	}
	return nil
}

// Validate refuses every configuration this build cannot honour completely.
// Partial support is worse than none: a run that silently skips submission
// looks like a capability failure and costs a competition attempt.
func (c Config) Validate() error {
	if c.APIVersion != APIVersion {
		return fmt.Errorf("arena: apiVersion %q, want %q", c.APIVersion, APIVersion)
	}
	switch c.Kind {
	case KindHTTP:
		return c.validateHTTP()
	case KindFile:
		return c.validateFile()
	case KindStatic:
		return c.validateStatic()
	case "":
		return fmt.Errorf("arena: kind is required (http, file or static)")
	default:
		return fmt.Errorf("arena: unknown kind %q (http, file or static)", c.Kind)
	}
}

func (c Config) validateHTTP() error {
	if c.Base.URL == "" {
		return fmt.Errorf("arena: base.url is required for kind http")
	}
	if !strings.HasPrefix(c.Base.URL, "http://") && !strings.HasPrefix(c.Base.URL, "https://") {
		return fmt.Errorf("arena: base.url must be http(s), have %q", c.Base.URL)
	}
	if c.Base.Auth.Header == "" && c.Base.Auth.Env != "" {
		return fmt.Errorf("arena: base.auth.header is required when base.auth.env is set")
	}
	if c.Base.Rate.RequestsPerSecond < 0 || c.Base.Rate.RequestsPerSecond > 1000 {
		return fmt.Errorf("arena: base.rate.requests_per_second must be within 0..1000")
	}
	if c.Base.Timeout != "" {
		duration, err := time.ParseDuration(c.Base.Timeout)
		if err != nil || duration <= 0 || duration > 5*time.Minute {
			return fmt.Errorf("arena: base.timeout must be a duration within 0..5m, have %q", c.Base.Timeout)
		}
	}
	if c.Tasks == nil {
		return fmt.Errorf("arena: tasks is required for kind http")
	}
	if err := c.validateEndpoint("tasks", c.Tasks, "GET"); err != nil {
		return err
	}
	for _, name := range []string{"id", "prompt"} {
		if c.Tasks.Fields[name] == "" {
			return fmt.Errorf("arena: tasks.fields.%s is required", name)
		}
	}
	if c.Start != nil {
		if err := c.validateEndpoint("start", c.Start, "POST"); err != nil {
			return err
		}
		if c.Start.Addresses == "" && len(c.Start.Fields) == 0 {
			return fmt.Errorf("arena: start requires addresses or fields to locate the target")
		}
	}
	if c.Submit != nil {
		if err := c.validateEndpoint("submit", c.Submit, "POST"); err != nil {
			return err
		}
		if c.Submit.Accepted == "" {
			return fmt.Errorf("arena: submit.accepted is required; a submission must be judged, not assumed")
		}
		if _, _, _, err := parseAcceptance(c.Submit.Accepted); err != nil {
			return fmt.Errorf("arena: submit.accepted: %w", err)
		}
		if !usesPlaceholder(c.Submit, placeholderSubmission) {
			return fmt.Errorf("arena: submit must send the answer: reference {{submission}} in body or query")
		}
		if len(c.Submit.Progress) != 0 && len(c.Submit.Progress) != 2 {
			return fmt.Errorf("arena: submit.progress must list exactly two paths (done, total)")
		}
	}
	if c.Close != nil {
		if err := c.validateEndpoint("close", c.Close, "POST"); err != nil {
			return err
		}
	}
	if c.Hint != nil {
		if err := c.validateEndpoint("hint", c.Hint, "POST"); err != nil {
			return err
		}
		if c.Hint.Fields["text"] == "" {
			return fmt.Errorf("arena: hint.fields.text is required")
		}
	}
	return c.validateBudget()
}

func (c Config) validateFile() error {
	if c.File == nil {
		return fmt.Errorf("arena: file is required for kind file")
	}
	if c.File.Tasks == "" {
		return fmt.Errorf("arena: file.tasks is required")
	}
	if c.File.Results == "" {
		return fmt.Errorf("arena: file.results is required")
	}
	return c.validateBudget()
}

func (c Config) validateStatic() error {
	if c.Static == nil {
		return fmt.Errorf("arena: static is required for kind static")
	}
	if len(c.Static.Targets) == 0 {
		return fmt.Errorf("arena: static.targets is required")
	}
	for _, target := range c.Static.Targets {
		if !strings.Contains(target, ":") {
			return fmt.Errorf("arena: static target %q must be host:port", target)
		}
	}
	return c.validateBudget()
}

func (c Config) validateBudget() error {
	if c.Budget.RunSeconds < 0 || c.Budget.TaskSeconds < 0 || c.Budget.Concurrency < 0 || c.Budget.ExtendOnAcceptSeconds < 0 {
		return fmt.Errorf("arena: budget values must not be negative")
	}
	if c.Credit.Tiebreak != "" && c.Credit.Tiebreak != "elapsed" {
		return fmt.Errorf("arena: credit.tiebreak must be empty or \"elapsed\", have %q", c.Credit.Tiebreak)
	}
	return nil
}

func (c Config) validateEndpoint(role string, endpoint *Endpoint, defaultMethod string) error {
	if endpoint.Path == "" {
		return fmt.Errorf("arena: %s.path is required", role)
	}
	if !strings.HasPrefix(endpoint.Path, "/") {
		return fmt.Errorf("arena: %s.path must start with /, have %q", role, endpoint.Path)
	}
	switch endpoint.ParamsIn {
	case "", "query", "body", "path":
	default:
		return fmt.Errorf("arena: %s.params_in must be query, body or path, have %q", role, endpoint.ParamsIn)
	}
	if endpoint.IDParam != "" {
		switch endpoint.ParamsIn {
		case "query":
		case "path":
			if !strings.Contains(endpoint.Path, "{{"+placeholderID+"}}") {
				return fmt.Errorf("arena: %s.params_in is path but %s.path has no {{id}}", role, role)
			}
		default:
			return fmt.Errorf("arena: %s.id_param requires params_in query or path", role)
		}
	}
	if endpoint.ParamsIn == "body" && len(endpoint.Body) == 0 && len(endpoint.Query) == 0 {
		return fmt.Errorf("arena: %s.params_in is body but no body or query fields are set", role)
	}
	if endpoint.ParamsIn == "" && len(endpoint.Body) > 0 {
		return fmt.Errorf("arena: %s sets body fields but params_in is empty; say params_in: body", role)
	}
	if endpoint.Items != "" {
		if _, err := parsePath(endpoint.Items); err != nil {
			return fmt.Errorf("arena: %s.items: %w", role, err)
		}
	}
	for _, template := range endpointTemplates(endpoint) {
		names, err := placeholders(template)
		if err != nil {
			return fmt.Errorf("arena: %s: %w", role, err)
		}
		for _, name := range names {
			if name != placeholderID && name != placeholderSubmission {
				return fmt.Errorf("arena: %s uses unknown placeholder {{%s}}", role, name)
			}
			if name == placeholderSubmission && role != "submit" {
				return fmt.Errorf("arena: %s must not reference {{submission}}", role)
			}
		}
	}
	for _, path := range append([]string{endpoint.Items, endpoint.Addresses, endpoint.Accepted, endpoint.Code, endpoint.Message, endpoint.Value}, endpoint.Confirm...) {
		if _, err := parsePath(path); err != nil {
			return fmt.Errorf("arena: %s path %q: %w", role, path, err)
		}
	}
	for name, path := range endpoint.Fields {
		if _, err := parsePath(path); err != nil {
			return fmt.Errorf("arena: %s.fields.%s: %w", role, name, err)
		}
	}
	for name, path := range endpoint.Runtime {
		if _, err := parsePath(path); err != nil {
			return fmt.Errorf("arena: %s.runtime.%s: %w", role, name, err)
		}
	}
	if endpoint.Method == "" {
		endpoint.Method = defaultMethod
	}
	return nil
}

func endpointTemplates(endpoint *Endpoint) []string {
	templates := []string{endpoint.Path}
	for _, value := range endpoint.Query {
		templates = append(templates, value)
	}
	for _, value := range endpoint.Body {
		templates = append(templates, value)
	}
	return templates
}

func usesPlaceholder(endpoint *Endpoint, name string) bool {
	for _, value := range endpoint.Body {
		if strings.Contains(value, "{{"+name+"}}") {
			return true
		}
	}
	for _, value := range endpoint.Query {
		if strings.Contains(value, "{{"+name+"}}") {
			return true
		}
	}
	return false
}

// parseAcceptance splits "correct" (a boolean path) from "code==accepted"
// (a path with an expected scalar).
func parseAcceptance(spec string) (path, want string, hasWant bool, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", "", false, fmt.Errorf("acceptance is empty")
	}
	if index := strings.Index(spec, "=="); index >= 0 {
		path = strings.TrimSpace(spec[:index])
		want = strings.TrimSpace(spec[index+2:])
		if path == "" || want == "" {
			return "", "", false, fmt.Errorf("acceptance %q must be path==value", spec)
		}
		return path, want, true, nil
	}
	return spec, "", false, nil
}

// DeclaredBudget converts the declared config into the runtime value.
func (c Config) DeclaredBudget() Budget {
	return Budget{
		RunSeconds:            c.Budget.RunSeconds,
		TaskSeconds:           c.Budget.TaskSeconds,
		Concurrency:           c.Budget.Concurrency,
		ExtendOnAcceptSeconds: c.Budget.ExtendOnAcceptSeconds,
		CostScored:            c.Budget.CostScored,
	}
}
