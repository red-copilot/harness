package conformance

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

// Backend is the minimum surface N2 store/server implementations expose to the
// shared conformance suite. Implementations must not expose journal write
// methods outside Execute.
type Backend interface {
	Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error)
	Projection(context.Context, string) (domain.Projection, error)
	Events(context.Context, string, uint64) ([]domain.Event, error)
	Verify(context.Context, string) error
}

// Factory opens one isolated backend for a conformance case.
type Factory func() (Backend, error)

// CheckID is a stable identifier for one protocol consistency requirement.
type CheckID string

const (
	CheckIdempotentReplay CheckID = "idempotent_replay"
	CheckFence            CheckID = "stale_fence"
	CheckStop             CheckID = "stop_invalidates_claims"
	CheckComplete         CheckID = "consumer_complete"
	CheckReopen           CheckID = "reopen_compensates"
	CheckChain            CheckID = "chain_tamper_detection"
	CheckReplay           CheckID = "projection_replay"
	CheckCrash            CheckID = "crash_atomicity"
)

// Requirement describes one mandatory conformance check.
type Requirement struct {
	ID          CheckID `json:"id"`
	Description string  `json:"description"`
}

// Requirements returns the N1 contract skeleton from protocol.md section 9.
func Requirements() []Requirement {
	return []Requirement{
		{ID: CheckIdempotentReplay, Description: "one command id executes once and replays its first result"},
		{ID: CheckFence, Description: "stale worker, token or fence cannot heartbeat or conclude"},
		{ID: CheckStop, Description: "stop invalidates all in-flight claims before they can commit"},
		{ID: CheckComplete, Description: "only consumers complete with existing cited facts accepted by the goal rule"},
		{ID: CheckReopen, Description: "reopen supersedes completion history and returns the project to active"},
		{ID: CheckChain, Description: "tampering or a missing event is detected by chain verification"},
		{ID: CheckReplay, Description: "replay from empty matches the online projection"},
		{ID: CheckCrash, Description: "an interrupted transaction leaves no partial event or projection"},
	}
}

// Case is one executable conformance check supplied by an implementation's
// test suite in N2. The N1 skeleton defines the required IDs without pretending
// an unimplemented backend already passes them.
type Case struct {
	ID          CheckID
	Description string
	Run         func(context.Context, Backend) error
}

// ValidateSuite rejects missing, duplicate, unknown or unimplemented cases.
func ValidateSuite(cases []Case) error {
	required := make(map[CheckID]struct{}, len(Requirements()))
	for _, requirement := range Requirements() {
		required[requirement.ID] = struct{}{}
	}
	seen := make(map[CheckID]struct{}, len(cases))
	for _, testCase := range cases {
		if testCase.ID == "" {
			return errors.New("conformance case id is required")
		}
		if _, ok := required[testCase.ID]; !ok {
			return fmt.Errorf("unknown conformance case %q", testCase.ID)
		}
		if _, ok := seen[testCase.ID]; ok {
			return fmt.Errorf("conformance case %q is duplicated", testCase.ID)
		}
		seen[testCase.ID] = struct{}{}
		if testCase.Run == nil {
			return fmt.Errorf("conformance case %q has no implementation", testCase.ID)
		}
		if strings.TrimSpace(testCase.Description) == "" {
			return fmt.Errorf("conformance case %q has no description", testCase.ID)
		}
	}
	for id := range required {
		if _, ok := seen[id]; !ok {
			return fmt.Errorf("required conformance case %q is missing", id)
		}
	}
	return nil
}

// CheckReplayProjection verifies the event chain, replays it from empty, and
// compares the replay digest with the backend's online projection.
func CheckReplayProjection(ctx context.Context, backend Backend, projectID string) error {
	if backend == nil {
		return errors.New("conformance backend is nil")
	}
	if strings.TrimSpace(projectID) == "" {
		return errors.New("project id is required")
	}
	if err := backend.Verify(ctx, projectID); err != nil {
		return fmt.Errorf("verify backend chain: %w", err)
	}
	events, err := backend.Events(ctx, projectID, 0)
	if err != nil {
		return fmt.Errorf("read events: %w", err)
	}
	replayed, err := domain.Replay(events)
	if err != nil {
		return fmt.Errorf("replay events: %w", err)
	}
	online, err := backend.Projection(ctx, projectID)
	if err != nil {
		return fmt.Errorf("read online projection: %w", err)
	}
	if !reflect.DeepEqual(replayed, online) {
		replayDigest, _ := replayed.Digest()
		onlineDigest, _ := online.Digest()
		return fmt.Errorf("online projection %s does not match replay %s", onlineDigest, replayDigest)
	}
	return nil
}

// MissingCaseIDs returns required IDs absent from cases in deterministic order.
func MissingCaseIDs(cases []Case) []CheckID {
	present := make(map[CheckID]struct{}, len(cases))
	for _, testCase := range cases {
		present[testCase.ID] = struct{}{}
	}
	var missing []CheckID
	for _, requirement := range Requirements() {
		if _, ok := present[requirement.ID]; !ok {
			missing = append(missing, requirement.ID)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	return missing
}
