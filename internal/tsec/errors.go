package tsec

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// FailureCategory is the stable runner-level failure taxonomy persisted in
// result files.
type FailureCategory string

const (
	FailureTargetUnreachable FailureCategory = "target_unreachable"
	FailureNoFlag            FailureCategory = "no_flag"
	FailureSubmitRejected    FailureCategory = "submit_rejected"
	FailureTimeout           FailureCategory = "timeout"
	FailureAPIError          FailureCategory = "api_error"
)

// Failure carries one runner failure category and its underlying error.
type Failure struct {
	Category FailureCategory
	Err      error
}

func (f *Failure) Error() string {
	if f == nil {
		return "tsec failure"
	}
	if f.Err == nil {
		return string(f.Category)
	}
	return fmt.Sprintf("%s: %v", f.Category, f.Err)
}

func (f *Failure) Unwrap() error { return f.Err }

// NewFailure constructs a categorized failure.
func NewFailure(category FailureCategory, err error) *Failure {
	return &Failure{Category: category, Err: err}
}

// ClassifyFailure maps arbitrary runner errors to the public failure taxonomy.
func ClassifyFailure(err error) FailureCategory {
	if err == nil {
		return ""
	}
	var failure *Failure
	if errors.As(err, &failure) {
		return failure.Category
	}
	var unreachable *TargetUnreachableError
	if errors.As(err, &unreachable) {
		return FailureTargetUnreachable
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return FailureTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return FailureTimeout
	}
	return FailureAPIError
}

// RetryableFailure reports whether one start+run pass may be retried safely.
// task_not_found and invalid_state are terminal platform states, while a
// rejected flag indicates the worker produced a wrong candidate and should not
// cause another full container launch by default.
func RetryableFailure(err error) bool {
	if err == nil {
		return false
	}
	var failure *Failure
	if errors.As(err, &failure) {
		switch failure.Category {
		case FailureNoFlag, FailureTargetUnreachable, FailureTimeout, FailureAPIError:
			code := ClassifyError(failure.Err)
			return code != ErrorTaskNotFound && code != ErrorInvalidState
		default:
			return false
		}
	}
	switch ClassifyFailure(err) {
	case FailureNoFlag, FailureTargetUnreachable, FailureTimeout, FailureAPIError:
		code := ClassifyError(err)
		return code != ErrorTaskNotFound && code != ErrorInvalidState
	default:
		return false
	}
}
