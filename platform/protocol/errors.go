package protocol

import (
	"errors"
	"fmt"
)

// Error is the protocol's non-leaking error envelope.
type Error struct {
	Code            ErrorCode `json:"code"`
	Message         string    `json:"message"`
	Retryable       bool      `json:"retryable"`
	CurrentRevision uint64    `json:"current_revision,omitempty"`
}

// Error implements error.
func (e Error) Error() string {
	if e.CurrentRevision == 0 {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("%s (revision %d): %s", e.Code, e.CurrentRevision, e.Message)
}

// ErrorResponse is the JSON wrapper for all failures.
type ErrorResponse struct {
	Error Error `json:"error"`
}

// Validate checks an error envelope.
func (e Error) Validate() error {
	if !e.Code.Valid() {
		return fmt.Errorf("unknown error code %q", e.Code)
	}
	if err := ValidateComponent("error message", e.Message); err != nil {
		return err
	}
	return nil
}

// AsError extracts a protocol Error from an error chain.
func AsError(err error) (Error, bool) {
	var target Error
	if errors.As(err, &target) {
		return target, true
	}
	var pointer *Error
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return Error{}, false
}
