package arena

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Task is one unit of work the Arena can hand out. Prompt is opaque: the
// harness passes it to the planner verbatim and never parses it, so a
// competition can change its wording without touching this package.
type Task struct {
	ID        string
	Prompt    string
	Artifacts []string
	Targets   []string
	Weight    float64
	Done      bool
}

// Submission is the opaque answer. Kind lets a config map it to the right
// field ("flag" today; "poc", "patch" or "report" for other arenas) without
// the adapter assuming a flag.
type Submission struct {
	Value string
	Kind  string
}

// Credit is the platform's judgement of one Submission. Pending means the
// arena recorded the answer but an offline judge has not scored it yet.
type Credit struct {
	Accepted bool
	Pending  bool
	Partial  float64
	Value    float64
	Progress string
	Code     string
	Message  string
}

// Cost counts what a Run spent, in the units the arena charges.
type Cost struct {
	Seconds float64
	Credits float64
	Tokens  int64
}

// Budget is what the arena allows. Zero fields mean "not declared", which is
// different from "unlimited": callers must treat zero as unknown, not as
// permission.
type Budget struct {
	RunSeconds            int
	TaskSeconds           int
	Concurrency           int
	ExtendOnAcceptSeconds int
	CostScored            bool
}

// Binding is a provisioned environment for one Task.
type Binding struct {
	TaskID  string
	Targets []string
	Runtime map[string]string
}

// Info is paid information: a hint, a nudge, a partial answer.
type Info struct {
	Text string
	Cost Cost
}

// Arena is the control plane of one arena. Every method is optional: an
// implementation returns an error wrapping ErrUnsupported rather than
// inventing behaviour the platform does not have.
type Arena interface {
	Tasks(context.Context) ([]Task, error)
	Start(context.Context, string) (Binding, error)
	Submit(context.Context, string, Submission) (Credit, error)
	Close(context.Context, string) error
	Budget(context.Context) (Budget, error)
}

// Informer is implemented when the arena sells information. It is a separate
// interface because buying a hint is not part of solving: most arenas do not
// offer it, and folding it into Arena would force every adapter to answer.
type Informer interface {
	Buy(context.Context, string) (Info, error)
}

// ErrUnsupported marks an operation the arena does not offer. Callers must not
// treat it as failure: a static engagement has nothing to close, a scored
// benchmark has nothing to provision by hand.
var ErrUnsupported = errors.New("arena: operation not supported by this platform")

// Kind classifies a failure so callers can separate "fix the link" from
// "the flag was wrong".
type Kind int

const (
	// KindTransport is a dial, TLS, or context failure.
	KindTransport Kind = iota + 1
	// KindUnauthorized is 401 or 403: the credential is missing or rejected.
	KindUnauthorized
	// KindNotFound is 404: the task or endpoint does not exist.
	KindNotFound
	// KindConflict is 409 or 422: the platform refused the state change.
	KindConflict
	// KindRateLimited is 429.
	KindRateLimited
	// KindServer is 5xx.
	KindServer
	// KindInvalidResponse is a 2xx body the config could not extract from, or
	// a confirmation field that was absent or false.
	KindInvalidResponse
	// KindRejected is a 4xx the platform answered with a code we understand and
	// that does not indicate a broken link.
	KindRejected
)

func (k Kind) String() string {
	switch k {
	case KindTransport:
		return "transport"
	case KindUnauthorized:
		return "unauthorized"
	case KindNotFound:
		return "not_found"
	case KindConflict:
		return "conflict"
	case KindRateLimited:
		return "rate_limited"
	case KindServer:
		return "server"
	case KindInvalidResponse:
		return "invalid_response"
	case KindRejected:
		return "rejected"
	default:
		return "unknown"
	}
}

// Error is a typed arena failure. It never carries headers, so the benchmark
// credential cannot leak through an error string.
type Error struct {
	Op      string
	Kind    Kind
	Status  int
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	detail := e.Message
	if detail == "" && e.Code != "" {
		detail = e.Code
	}
	if detail == "" && e.Err != nil {
		detail = e.Err.Error()
	}
	if detail == "" {
		return fmt.Sprintf("arena: %s: %s", e.Op, e.Kind)
	}
	return fmt.Sprintf("arena: %s: %s: %s", e.Op, e.Kind, detail)
}

func (e *Error) Unwrap() error { return e.Err }

// IsInfra reports whether a failure is the link's fault rather than the
// answer's. Unknown errors are treated as infrastructure: assuming a broken
// link is recoverable, assuming a wrong answer is not.
func IsInfra(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUnsupported) {
		return false
	}
	var arenaErr *Error
	if !errors.As(err, &arenaErr) {
		return true
	}
	return arenaErr.Kind != KindRejected
}

func transportError(op string, err error) *Error {
	return &Error{Op: op, Kind: KindTransport, Err: err}
}

// statusKind maps an HTTP status to a typed failure.
func statusKind(status int) Kind {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return KindUnauthorized
	case status == http.StatusNotFound:
		return KindNotFound
	case status == http.StatusConflict || status == http.StatusUnprocessableEntity:
		return KindConflict
	case status == http.StatusTooManyRequests:
		return KindRateLimited
	case status >= 500:
		return KindServer
	default:
		return KindRejected
	}
}
