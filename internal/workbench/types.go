package workbench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/red-copilot/harness/internal/workbench/store"
)

// Error is a stable control-plane failure consumable by the API.
type Error struct {
	Code       string
	Message    string
	RetryAfter int
}

func (e *Error) Error() string { return e.Message }

// NewError creates a coded controller error.
func NewError(code, message string) error { return &Error{Code: code, Message: message} }

// Duration accepts both JSON duration strings ("5m") and integer nanoseconds.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		parsed, err := time.ParseDuration(text)
		if err != nil {
			return err
		}
		*d = Duration(parsed)
		return nil
	}
	var nanos int64
	if err := json.Unmarshal(data, &nanos); err != nil {
		return fmt.Errorf("duration must be a string or integer nanoseconds")
	}
	*d = Duration(nanos)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// PolicyOverride is the only policy surface accepted from API callers. Pointer
// fields preserve the difference between omitted and explicitly zeroed values.
type PolicyOverride struct {
	MaxTotalIntents       *int            `json:"max_total_intents,omitempty"`
	MaxAttemptsPerIntent  *int            `json:"max_attempts_per_intent,omitempty"`
	MaxConcurrentAttempts *int            `json:"max_concurrent_attempts,omitempty"`
	MaxWallTimePerAttempt *Duration       `json:"max_wall_time_per_attempt,omitempty"`
	Budget                *BudgetOverride `json:"budget,omitempty"`
	// BudgetWallTime is accepted for early workbench clients; new callers use
	// the documented nested budget.wall_time shape.
	BudgetWallTime *Duration `json:"budget_wall_time,omitempty"`
}

// BudgetOverride is the only budget field accepted from API callers.
type BudgetOverride struct {
	WallTime *Duration `json:"wall_time,omitempty"`
}

// StartRequest is the complete API-visible Run creation request.
type StartRequest struct {
	PresetID       string          `json:"preset_id"`
	TargetID       string          `json:"target_id"`
	Task           StartTask       `json:"task"`
	Policy         *PolicyOverride `json:"policy,omitempty"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
}

// StartTask carries task identity and the operator objective.
type StartTask struct {
	ID        string `json:"id,omitempty"`
	Objective string `json:"objective"`
}

// StartResult is returned immediately after the request is durably queued.
type StartResult struct {
	RunID     string `json:"run_id"`
	Phase     string `json:"phase"`
	StreamURL string `json:"stream_url"`
	Reused    bool   `json:"reused,omitempty"`
}

// QueuedRequest is persisted in the sidecar so a queued request can be
// reconstructed after a control-plane restart.
type QueuedRequest struct {
	Request   StartRequest `json:"request"`
	Actor     string       `json:"actor"`
	ActorRole string       `json:"actor_role"`
	TaskID    string       `json:"task_id"`
	// Target is the immutable authorization snapshot taken when the request
	// was accepted. A queued Run must not be rebound to later address edits.
	Target *store.Target `json:"target,omitempty"`
}
