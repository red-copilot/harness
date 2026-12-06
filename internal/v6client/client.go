package v6client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

const (
	defaultTimeout    = 60 * time.Second
	maxResponseBytes  = 32 << 20
	eventsPageSize    = 1000
	defaultProjectCap = 100
)

// APIError is a parsed protocol error response.
type APIError struct {
	Status          int
	Code            protocol.ErrorCode
	Message         string
	Retryable       bool
	CurrentRevision uint64
}

// Error implements error without adding untrusted response bytes.
func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Code == "" {
		if e.Status == 0 {
			return e.Message
		}
		return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
	}
	if e.CurrentRevision != 0 {
		return fmt.Sprintf("HTTP %d %s (revision %d): %s", e.Status, e.Code, e.CurrentRevision, e.Message)
	}
	return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

// Unwrap exposes the stable protocol error to dispatcher retry and conflict
// classification while retaining the HTTP status in APIError.Error.
func (e *APIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return protocol.Error{
		Code:            e.Code,
		Message:         e.Message,
		Retryable:       e.Retryable,
		CurrentRevision: e.CurrentRevision,
	}
}

// Option configures a Client.
type Option func(*Client) error

// WithHTTPClient injects the transport client.
func WithHTTPClient(client *http.Client) Option {
	return func(target *Client) error {
		if client == nil {
			return errors.New("HTTP client is nil")
		}
		target.httpClient = client
		return nil
	}
}

// Client is an authenticated v6 protocol client. It implements the dispatcher
// Client and ProjectLister surfaces.
type Client struct {
	base       *url.URL
	token      string
	httpClient *http.Client
}

// New constructs a client for server. The server may include a path prefix.
func New(server, token string, options ...Option) (*Client, error) {
	server = strings.TrimSpace(server)
	token = strings.TrimSpace(token)
	if server == "" {
		return nil, errors.New("server URL is required")
	}
	if token == "" {
		return nil, errors.New("bearer token is required")
	}
	base, err := url.Parse(server)
	if err != nil {
		return nil, fmt.Errorf("parse server URL: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("server URL scheme %q must be http or https", base.Scheme)
	}
	if base.Host == "" {
		return nil, errors.New("server URL host is required")
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("server URL must not contain a query or fragment")
	}
	base.Path = strings.TrimRight(base.Path, "/")
	client := &Client{
		base:       base,
		token:      token,
		httpClient: &http.Client{Timeout: defaultTimeout},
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

// Execute sends one protocol command and strictly decodes its result.
func (c *Client) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	if c == nil || c.httpClient == nil || c.base == nil {
		return protocol.WriteResult{}, errors.New("v6 client is not configured")
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return protocol.WriteResult{}, fmt.Errorf("encode command: %w", err)
	}
	response, err := c.request(ctx, http.MethodPost, "/v1/commands", payload)
	if err != nil {
		return protocol.WriteResult{}, err
	}
	defer response.Body.Close()
	if envelope.Type == protocol.CommandIntentClaim {
		var claim protocol.ClaimResult
		if err := decodeJSON(response.Body, &claim); err != nil {
			return protocol.WriteResult{}, fmt.Errorf("decode claim result: %w", err)
		}
		if err := claim.Validate(); err != nil {
			return protocol.WriteResult{}, fmt.Errorf("validate claim result: %w", err)
		}
		return claim.WriteResult, nil
	}
	var result protocol.WriteResult
	if err := decodeJSON(response.Body, &result); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("decode command result: %w", err)
	}
	if err := result.Validate(); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("validate command result: %w", err)
	}
	return result, nil
}

// ExecuteRequest marshals one typed command and sends it through Execute. The
// request must embed protocol.CommandMetadata so the envelope and body identity
// can be checked before network I/O.
func (c *Client) ExecuteRequest(ctx context.Context, typ protocol.CommandType, projectID string, request any) (protocol.WriteResult, error) {
	if request == nil {
		return protocol.WriteResult{}, errors.New("command request is nil")
	}
	body, err := json.Marshal(request)
	if err != nil {
		return protocol.WriteResult{}, fmt.Errorf("encode %s body: %w", typ, err)
	}
	var metadata protocol.CommandMetadata
	if err := json.Unmarshal(body, &metadata); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("decode %s command metadata: %w", typ, err)
	}
	envelope := protocol.CommandEnvelope{
		Type:             typ,
		CommandID:        metadata.CommandID,
		ExpectedRevision: metadata.ExpectedRevision,
		ProjectID:        projectID,
		Body:             body,
	}
	if _, err := envelope.DecodeBody(); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("validate %s command: %w", typ, err)
	}
	return c.Execute(ctx, envelope)
}

// CreateFact appends one consumer-authored Fact.
func (c *Client) CreateFact(ctx context.Context, projectID string, request protocol.FactCreateRequest) (protocol.WriteResult, error) {
	if err := protocol.ValidateComponent("project id", projectID); err != nil {
		return protocol.WriteResult{}, err
	}
	if err := request.Validate(); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("validate facts.create: %w", err)
	}
	return c.ExecuteRequest(ctx, protocol.CommandFactCreate, projectID, request)
}

// CreateHint appends one operator Hint.
func (c *Client) CreateHint(ctx context.Context, projectID string, request protocol.HintCreateRequest) (protocol.WriteResult, error) {
	if err := protocol.ValidateComponent("project id", projectID); err != nil {
		return protocol.WriteResult{}, err
	}
	if err := request.Validate(); err != nil {
		return protocol.WriteResult{}, fmt.Errorf("validate hints.create: %w", err)
	}
	return c.ExecuteRequest(ctx, protocol.CommandHintCreate, projectID, request)
}

// ListFacts returns the authoritative Fact projection.
func (c *Client) ListFacts(ctx context.Context, projectID string) ([]protocol.FactView, error) {
	if err := protocol.ValidateComponent("project id", projectID); err != nil {
		return nil, err
	}
	response, err := c.request(ctx, http.MethodGet, projectPath(projectID, "/facts"), nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var facts []protocol.FactView
	if err := decodeJSON(response.Body, &facts); err != nil {
		return nil, fmt.Errorf("decode facts: %w", err)
	}
	return facts, nil
}

// ListIntents returns the authoritative Intent projection.
func (c *Client) ListIntents(ctx context.Context, projectID string) ([]protocol.IntentView, error) {
	if err := protocol.ValidateComponent("project id", projectID); err != nil {
		return nil, err
	}
	response, err := c.request(ctx, http.MethodGet, projectPath(projectID, "/intents"), nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var intents []protocol.IntentView
	if err := decodeJSON(response.Body, &intents); err != nil {
		return nil, fmt.Errorf("decode intents: %w", err)
	}
	return intents, nil
}

// ListHints returns the authoritative Hint projection.
func (c *Client) ListHints(ctx context.Context, projectID string) ([]protocol.HintView, error) {
	if err := protocol.ValidateComponent("project id", projectID); err != nil {
		return nil, err
	}
	response, err := c.request(ctx, http.MethodGet, projectPath(projectID, "/hints"), nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var hints []protocol.HintView
	if err := decodeJSON(response.Body, &hints); err != nil {
		return nil, fmt.Errorf("decode hints: %w", err)
	}
	return hints, nil
}

// Projection reconstructs the authoritative projection by replaying the full
// event journal. This keeps the HTTP client from inventing a second projection
// conversion path.
func (c *Client) Projection(ctx context.Context, projectID string) (core.Projection, error) {
	events, err := c.Events(ctx, projectID, 0)
	if err != nil {
		return core.Projection{}, err
	}
	projection, err := core.Replay(events)
	if err != nil {
		return core.Projection{}, fmt.Errorf("replay project %s: %w", projectID, err)
	}
	return projection, nil
}

// Events returns all events after a sequence, following the server cursor.
func (c *Client) Events(ctx context.Context, projectID string, after uint64) ([]core.Event, error) {
	if strings.TrimSpace(projectID) == "" {
		return nil, errors.New("project id is required")
	}
	var events []core.Event
	for {
		page, err := c.EventPage(ctx, projectID, after, eventsPageSize)
		if err != nil {
			return nil, err
		}
		if err := page.Validate(); err != nil {
			return nil, fmt.Errorf("validate event page: %w", err)
		}
		for _, wire := range page.Events {
			event, err := wire.ToDomain()
			if err != nil {
				return nil, fmt.Errorf("validate event seq %d: %w", wire.Seq, err)
			}
			if len(events) > 0 && event.Seq != events[len(events)-1].Seq+1 {
				return nil, fmt.Errorf("event seq %d does not follow %d", event.Seq, events[len(events)-1].Seq)
			}
			events = append(events, event)
		}
		if len(page.Events) == 0 {
			break
		}
		if page.NextAfter == 0 {
			break
		}
		if page.NextAfter <= after {
			return nil, fmt.Errorf("event cursor did not advance from %d", after)
		}
		after = page.NextAfter
	}
	return events, nil
}

// EventPage returns one event page.
func (c *Client) EventPage(ctx context.Context, projectID string, after uint64, limit int) (protocol.EventPage, error) {
	if limit <= 0 || limit > 1000 {
		return protocol.EventPage{}, fmt.Errorf("event limit must be between 1 and 1000")
	}
	query := url.Values{}
	query.Set("after", strconv.FormatUint(after, 10))
	query.Set("limit", strconv.Itoa(limit))
	response, err := c.request(ctx, http.MethodGet, projectPath(projectID, "/events")+"?"+query.Encode(), nil)
	if err != nil {
		return protocol.EventPage{}, err
	}
	defer response.Body.Close()
	var page protocol.EventPage
	if err := decodeJSON(response.Body, &page); err != nil {
		return protocol.EventPage{}, fmt.Errorf("decode event page: %w", err)
	}
	return page, nil
}

// ListProjects implements dispatcher ProjectLister.
func (c *Client) ListProjects(ctx context.Context, limit int) ([]core.Project, error) {
	views, err := c.ListProjectViews(ctx, limit)
	if err != nil {
		return nil, err
	}
	projects := make([]core.Project, 0, len(views))
	for _, view := range views {
		project, err := projectFromView(view)
		if err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	return projects, nil
}

// ListProjectViews returns the Project list from the read API.
func (c *Client) ListProjectViews(ctx context.Context, limit int) ([]protocol.ProjectView, error) {
	if limit <= 0 {
		limit = defaultProjectCap
	}
	response, err := c.request(ctx, http.MethodGet, "/v1/projects?limit="+strconv.Itoa(limit), nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var body struct {
		Projects []protocol.ProjectView `json:"projects"`
	}
	if err := decodeJSON(response.Body, &body); err != nil {
		return nil, fmt.Errorf("decode project list: %w", err)
	}
	return body.Projects, nil
}

// GetProjectView returns one Project projection.
func (c *Client) GetProjectView(ctx context.Context, projectID string) (protocol.ProjectView, error) {
	response, err := c.request(ctx, http.MethodGet, projectPath(projectID, ""), nil)
	if err != nil {
		return protocol.ProjectView{}, err
	}
	defer response.Body.Close()
	var view protocol.ProjectView
	if err := decodeJSON(response.Body, &view); err != nil {
		return protocol.ProjectView{}, fmt.Errorf("decode project: %w", err)
	}
	if _, err := projectFromView(view); err != nil {
		return protocol.ProjectView{}, err
	}
	return view, nil
}

// GetRaw performs an authenticated read and returns its body and media type.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, string, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, "", errors.New("request path must start with /")
	}
	response, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	body, err := readAll(response.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}
	return body, response.Header.Get("Content-Type"), nil
}

func projectPath(projectID, suffix string) string {
	return "/v1/projects/" + url.PathEscape(projectID) + suffix
}

func projectFromView(view protocol.ProjectView) (core.Project, error) {
	targetDescription := core.SealText(core.NewRedactor(), view.Target.Description)
	var metadata *core.SealedJSON
	if len(view.Target.Metadata) > 0 {
		var sealed core.SealedJSON
		if err := json.Unmarshal(view.Target.Metadata, &sealed); err != nil {
			return core.Project{}, fmt.Errorf("decode project target metadata: %w", err)
		}
		metadata = &sealed
	}
	project := core.Project{
		ID:                 view.ID,
		OriginFactID:       view.OriginFactID,
		GoalFactID:         view.GoalFactID,
		Pack:               core.PackRef{ID: view.Pack.ID, Version: view.Pack.Version, Digest: view.Pack.Digest},
		Target:             core.Target{ID: view.Target.ID, Description: targetDescription, Metadata: metadata},
		Status:             view.Status,
		CompletionIntentID: view.CompletionIntentID,
		Revision:           view.Revision,
		ReopenCount:        view.ReopenCount,
		CreatedAt:          view.CreatedAt,
		UpdatedAt:          view.UpdatedAt,
	}
	if err := project.Validate(); err != nil {
		return core.Project{}, fmt.Errorf("validate project %s: %w", view.ID, err)
	}
	return project, nil
}

func (c *Client) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	if ctx == nil {
		return nil, errors.New("request context is nil")
	}
	target, err := c.resolve(path)
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, fmt.Errorf("create %s request: %w", method, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		apiErr, err := decodeError(response)
		if err != nil {
			return nil, fmt.Errorf("HTTP %d: %w", response.StatusCode, err)
		}
		return nil, apiErr
	}
	return response, nil
}

func (c *Client) resolve(path string) (string, error) {
	relative, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("parse request path: %w", err)
	}
	if relative.IsAbs() || relative.Host != "" {
		return "", errors.New("request path must be relative")
	}
	target := *c.base
	target.Path = strings.TrimRight(c.base.Path, "/") + relative.Path
	target.RawPath = ""
	target.RawQuery = relative.RawQuery
	target.Fragment = ""
	return target.String(), nil
}

func decodeError(response *http.Response) (*APIError, error) {
	body, err := readAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read protocol error: %w", err)
	}
	var envelope protocol.ErrorResponse
	if err := decodeJSON(bytes.NewReader(body), &envelope); err != nil {
		return nil, fmt.Errorf("malformed protocol error: %w", err)
	}
	if err := envelope.Error.Validate(); err != nil {
		return nil, fmt.Errorf("malformed protocol error: %w", err)
	}
	return &APIError{
		Status:          response.StatusCode,
		Code:            envelope.Error.Code,
		Message:         envelope.Error.Message,
		Retryable:       envelope.Error.Retryable,
		CurrentRevision: envelope.Error.CurrentRevision,
	}, nil
}

func decodeJSON(reader io.Reader, target any) error {
	if target == nil {
		return errors.New("decode target is nil")
	}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("response contains multiple JSON values")
		}
		return fmt.Errorf("decode trailing JSON: %w", err)
	}
	return nil
}

func readAll(reader io.Reader) ([]byte, error) {
	limited := io.LimitReader(reader, maxResponseBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	return body, nil
}
