package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	domain "github.com/red-copilot/harness/core/v6"
)

// CommandMetadata is present on every write body. Deduplication happens before
// any other validation, so replayed requests never fail due to later state.
type CommandMetadata struct {
	CommandID        string  `json:"command_id"`
	ExpectedRevision *uint64 `json:"expected_revision,omitempty"`
}

// Validate checks command identity and optimistic concurrency input.
func (m CommandMetadata) Validate() error {
	if err := ValidateComponent("command_id", m.CommandID); err != nil {
		return err
	}
	if m.ExpectedRevision != nil && *m.ExpectedRevision == 0 {
		return fmt.Errorf("expected_revision must be positive when present")
	}
	return nil
}

// Origin describes the authorized search starting point.
type Origin struct {
	Description string `json:"description"`
}

// Goal describes the consumer's target condition.
type Goal struct {
	Description string `json:"description"`
}

// Target is the authorized starting target declaration. Metadata is bounded and
// validated by the server/pack.
type Target struct {
	ID          string          `json:"id"`
	Description string          `json:"description"`
	Addresses   []string        `json:"addresses,omitempty"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
}

// Validate checks target wire shape.
func (t Target) Validate() error {
	if err := ValidateComponent("target.id", t.ID); err != nil {
		return err
	}
	if err := ValidateComponent("target.description", t.Description); err != nil {
		return err
	}
	if err := domain.ValidateTargetAddresses(t.Addresses); err != nil {
		return err
	}
	if len(t.Metadata) > 0 && !json.Valid(t.Metadata) {
		return fmt.Errorf("target.metadata is invalid JSON")
	}
	return nil
}

// Pack identifies the domain pack version fixed at Project creation.
type Pack struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// Validate checks pack identity.
func (p Pack) Validate() error {
	if err := ValidateComponent("pack.id", p.ID); err != nil {
		return err
	}
	if err := ValidateComponent("pack.version", p.Version); err != nil {
		return err
	}
	return nil
}

// ProjectCreateRequest creates a Project and its genesis event.
type ProjectCreateRequest struct {
	CommandMetadata
	Origin Origin                `json:"origin"`
	Goal   Goal                  `json:"goal"`
	Target Target                `json:"target"`
	Scope  *domain.ScopeManifest `json:"scope,omitempty"`
	Pack   Pack                  `json:"pack"`
}

// Validate checks the create command.
func (r ProjectCreateRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("origin.description", r.Origin.Description); err != nil {
		return err
	}
	if err := ValidateComponent("goal.description", r.Goal.Description); err != nil {
		return err
	}
	if err := r.Target.Validate(); err != nil {
		return err
	}
	if r.Scope != nil {
		if strings.TrimSpace(r.Scope.AuthorizationRef) == "" {
			return errors.New(domain.ScopeReasonAuthorizationRequired)
		}
		if err := r.Scope.Validate(); err != nil {
			return errors.New(domain.ScopeReasonInvalid)
		}
		if err := r.Scope.CheckTarget(domain.Target{Addresses: r.Target.Addresses}); err != nil {
			return err
		}
	}
	return r.Pack.Validate()
}

// ProjectActionRequest is used by stop/resume with a required reason.
type ProjectActionRequest struct {
	CommandMetadata
	Reason string `json:"reason"`
}

// Validate checks a project action command.
func (r ProjectActionRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return ValidateComponent("reason", r.Reason)
}

// ProjectStagnateRequest records a no-progress window and starts one reason
// Intent in the same command. It is admin-only; the reason Intent remains
// ordinary open work and never marks the Project complete.
type ProjectStagnateRequest struct {
	CommandMetadata
	From   []string `json:"from"`
	Action string   `json:"action"`
	Reason string   `json:"reason"`
}

// Validate checks a stagnation request.
func (r ProjectStagnateRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if len(r.From) == 0 {
		return fmt.Errorf("from is required")
	}
	if err := validateUniqueStrings("reason Intent source fact", r.From); err != nil {
		return err
	}
	if err := ValidateComponent("action", r.Action); err != nil {
		return err
	}
	return ValidateComponent("reason", r.Reason)
}

// ProjectCompleteRequest requests a consumer graph judgement.
type ProjectCompleteRequest struct {
	CommandMetadata
	CitedFacts []string `json:"cited_facts"`
	Reason     string   `json:"reason"`
}

// Validate checks a completion request.
func (r ProjectCompleteRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if len(r.CitedFacts) == 0 {
		return fmt.Errorf("cited_facts is required")
	}
	seen := make(map[string]struct{}, len(r.CitedFacts))
	for _, id := range r.CitedFacts {
		if err := ValidateComponent("cited fact id", id); err != nil {
			return err
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("cited fact id %q is duplicated", id)
		}
		seen[id] = struct{}{}
	}
	return ValidateComponent("reason", r.Reason)
}

// Feedback is external correction input used by reopen.
type Feedback struct {
	Description  string   `json:"description"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
}

// Validate checks feedback shape.
func (f Feedback) Validate() error {
	if err := ValidateComponent("feedback.description", f.Description); err != nil {
		return err
	}
	return validateUniqueStrings("feedback evidence ref", f.EvidenceRefs)
}

// ProjectReopenRequest reverses a completion by appending compensation events.
type ProjectReopenRequest struct {
	CommandMetadata
	Feedback Feedback `json:"feedback"`
	Reason   string   `json:"reason"`
}

// Validate checks a reopen request.
func (r ProjectReopenRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := r.Feedback.Validate(); err != nil {
		return err
	}
	return ValidateComponent("reason", r.Reason)
}

// FactProposal is the server-validated content of a new Fact.
type FactProposal struct {
	Kind         domain.FactKind `json:"kind"`
	Description  string          `json:"description"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	EvidenceRefs []string        `json:"evidence_refs,omitempty"`
}

// Validate checks a Fact proposal.
func (f FactProposal) Validate() error {
	if strings.TrimSpace(string(f.Kind)) == "" {
		return fmt.Errorf("fact.kind is required")
	}
	if err := ValidateComponent("fact.description", f.Description); err != nil {
		return err
	}
	if len(f.Payload) > 0 && !json.Valid(f.Payload) {
		return fmt.Errorf("fact.payload is invalid JSON")
	}
	return validateUniqueStrings("fact evidence ref", f.EvidenceRefs)
}

// FactCreateRequest is a consumer-authored graph fact.
type FactCreateRequest struct {
	CommandMetadata
	FactProposal
}

// Validate checks a Fact command.
func (r FactCreateRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return r.FactProposal.Validate()
}

// HintCreateRequest adds operator input without changing Project status.
type HintCreateRequest struct {
	CommandMetadata
	Body string `json:"body"`
}

// Validate checks a hint command.
func (r HintCreateRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return ValidateComponent("hint body", r.Body)
}

// IntentAbandonRequest abandons an Intent that no worker has claimed. It carries
// no lease identity on purpose: abandoning a direction is a policy decision, and
// the worker role is reserved for lease lifecycle commands.
type IntentAbandonRequest struct {
	CommandMetadata
	IntentID string `json:"intent_id"`
	Reason   string `json:"reason"`
}

// Validate checks an abandon request.
func (r IntentAbandonRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("intent_id", r.IntentID); err != nil {
		return err
	}
	return ValidateComponent("reason", r.Reason)
}

// IntentCreateRequest declares a directed action from existing Fact ids.
type IntentCreateRequest struct {
	CommandMetadata
	From     []string          `json:"from"`
	Kind     domain.IntentKind `json:"kind"`
	Action   string            `json:"action"`
	Payload  json.RawMessage   `json:"payload,omitempty"`
	Priority *int              `json:"priority,omitempty"`
}

// Validate checks an Intent create command.
func (r IntentCreateRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if len(r.From) == 0 {
		return fmt.Errorf("intent.from is required")
	}
	if err := validateUniqueStrings("intent source fact", r.From); err != nil {
		return err
	}
	if len(r.From) > domain.MaxIntentSources {
		return fmt.Errorf("intent.from has %d sources, limit is %d", len(r.From), domain.MaxIntentSources)
	}
	if strings.TrimSpace(string(r.Kind)) == "" {
		return fmt.Errorf("intent.kind is required")
	}
	if err := validateIntentAction(r.Action); err != nil {
		return err
	}
	if r.Priority != nil && *r.Priority < 0 {
		return fmt.Errorf("intent.priority must be non-negative")
	}
	if len(r.Payload) > 0 && !json.Valid(r.Payload) {
		return fmt.Errorf("intent.payload is invalid JSON")
	}
	return nil
}

// IntentProposeRequest is an untrusted planner proposal for a new direction. It
// is deliberately narrower than intents.create: the planner cannot choose a
// server-authored kind, cannot exceed the priority cap, and cannot duplicate an
// already pending direction.
type IntentProposeRequest struct {
	CommandMetadata
	From      []string          `json:"from"`
	Kind      domain.IntentKind `json:"kind"`
	Action    string            `json:"action"`
	Payload   json.RawMessage   `json:"payload,omitempty"`
	Priority  *int              `json:"priority,omitempty"`
	Rationale string            `json:"rationale,omitempty"`
}

// Validate checks a planner proposal.
func (r IntentProposeRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if len(r.From) == 0 {
		return fmt.Errorf("intent.from is required")
	}
	if err := validateUniqueStrings("intent source fact", r.From); err != nil {
		return err
	}
	if len(r.From) > domain.MaxIntentSources {
		return fmt.Errorf("intent.from has %d sources, limit is %d", len(r.From), domain.MaxIntentSources)
	}
	if r.Kind != domain.IntentExplore && r.Kind != domain.IntentReason {
		return fmt.Errorf("planner may only propose explore or reason intents, got %q", r.Kind)
	}
	if err := validateIntentAction(r.Action); err != nil {
		return err
	}
	if len(r.Rationale) > domain.MaxPlannerRationaleBytes {
		return fmt.Errorf("intent.rationale has %d bytes, limit is %d", len(r.Rationale), domain.MaxPlannerRationaleBytes)
	}
	if r.Priority != nil {
		if *r.Priority < 0 {
			return fmt.Errorf("intent.priority must be non-negative")
		}
		if *r.Priority > domain.MaxPlannerPriority {
			return fmt.Errorf("intent.priority %d exceeds planner cap %d", *r.Priority, domain.MaxPlannerPriority)
		}
	}
	if len(r.Payload) > 0 && !json.Valid(r.Payload) {
		return fmt.Errorf("intent.payload is invalid JSON")
	}
	return nil
}

// IntentClaimRequest atomically claims an open Intent.
type IntentClaimRequest struct {
	CommandMetadata
	IntentID   string `json:"intent_id"`
	WorkerID   string `json:"worker_id"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// Validate checks a claim request.
func (r IntentClaimRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("intent_id", r.IntentID); err != nil {
		return err
	}
	if err := ValidateComponent("worker_id", r.WorkerID); err != nil {
		return err
	}
	if r.TTLSeconds <= 0 {
		return fmt.Errorf("ttl_seconds must be positive")
	}
	return nil
}

// IntentHeartbeatRequest renews an active claim.
type IntentHeartbeatRequest struct {
	CommandMetadata
	IntentID   string `json:"intent_id"`
	WorkerID   string `json:"worker_id"`
	LeaseToken string `json:"lease_token"`
	Fence      uint64 `json:"fence"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// Validate checks a heartbeat request.
func (r IntentHeartbeatRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return validateClaimIdentity(r.IntentID, r.WorkerID, r.LeaseToken, r.Fence, r.TTLSeconds)
}

// IntentReleaseRequest requeues (target=open) or abandons (target=released).
type IntentReleaseRequest struct {
	CommandMetadata
	IntentID   string             `json:"intent_id"`
	WorkerID   string             `json:"worker_id,omitempty"`
	LeaseToken string             `json:"lease_token,omitempty"`
	Fence      uint64             `json:"fence,omitempty"`
	Target     domain.IntentState `json:"target"`
	Reason     string             `json:"reason"`
}

// Validate checks a release request.
func (r IntentReleaseRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("intent_id", r.IntentID); err != nil {
		return err
	}
	if r.Target != domain.IntentOpen && r.Target != domain.IntentReleased {
		return fmt.Errorf("release target %q is invalid", r.Target)
	}
	if r.Target == domain.IntentOpen {
		if err := validateClaimIdentity(r.IntentID, r.WorkerID, r.LeaseToken, r.Fence, 1); err != nil {
			return err
		}
	}
	if err := ValidateComponent("reason", r.Reason); err != nil {
		return err
	}
	return nil
}

// IntentConcludeRequest atomically appends conclusion facts and concludes a
// claimed Intent.
type IntentConcludeRequest struct {
	CommandMetadata
	IntentID   string         `json:"intent_id"`
	WorkerID   string         `json:"worker_id"`
	LeaseToken string         `json:"lease_token"`
	Fence      uint64         `json:"fence"`
	Facts      []FactProposal `json:"facts"`
	Reason     string         `json:"reason"`
}

// Validate checks a conclusion request.
func (r IntentConcludeRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := validateClaimIdentity(r.IntentID, r.WorkerID, r.LeaseToken, r.Fence, 1); err != nil {
		return err
	}
	if len(r.Facts) == 0 {
		return fmt.Errorf("facts is required")
	}
	for i, fact := range r.Facts {
		if err := fact.Validate(); err != nil {
			return fmt.Errorf("facts[%d]: %w", i, err)
		}
	}
	return ValidateComponent("reason", r.Reason)
}

// IntentReapRequest asks the server to requeue expired claims.
type IntentReapRequest struct {
	CommandMetadata
	Reason string `json:"reason"`
}

// Validate checks a reap request.
func (r IntentReapRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return ValidateComponent("reason", r.Reason)
}

// WorkerRegisterRequest registers or updates a worker capability set.
type WorkerRegisterRequest struct {
	CommandMetadata
	WorkerID     string   `json:"worker_id,omitempty"`
	Kind         string   `json:"kind"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// Validate checks worker registration.
func (r WorkerRegisterRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("worker kind", r.Kind); err != nil {
		return err
	}
	return validateUniqueStrings("worker capability", r.Capabilities)
}

// VerifyRequest checks a Project's chain and projection.
type VerifyRequest struct {
	CommandMetadata
	ProjectID string `json:"project_id"`
}

// Validate checks a verify request.
func (r VerifyRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	return ValidateComponent("project_id", r.ProjectID)
}

// ExportFormat is the required export representation.
type ExportFormat string

const (
	ExportYAML     ExportFormat = "yaml"
	ExportJSON     ExportFormat = "json"
	ExportTimeline ExportFormat = "timeline"
)

// ExportRequest selects an export representation.
type ExportRequest struct {
	CommandMetadata
	Format ExportFormat `json:"format"`
}

// Validate checks an export request.
func (r ExportRequest) Validate() error {
	if err := r.CommandMetadata.Validate(); err != nil {
		return err
	}
	switch r.Format {
	case ExportYAML, ExportJSON, ExportTimeline:
		return nil
	default:
		return fmt.Errorf("export format %q is invalid", r.Format)
	}
}

// SnapshotRequest requests an offline replay snapshot.
type SnapshotRequest struct {
	CommandMetadata
}

// Validate checks a snapshot request.
func (r SnapshotRequest) Validate() error { return r.CommandMetadata.Validate() }

// WriteResult is the common successful write response.
type WriteResult struct {
	ProjectID string `json:"project_id"`
	EventSeq  uint64 `json:"event_seq"`
	Revision  uint64 `json:"revision"`
	Replayed  bool   `json:"replayed"`
}

// Validate checks a successful write response.
func (r WriteResult) Validate() error {
	if err := ValidateComponent("result.project_id", r.ProjectID); err != nil {
		return err
	}
	if r.EventSeq == 0 || r.Revision == 0 {
		return fmt.Errorf("result event_seq and revision are required")
	}
	return nil
}

// ClaimResult includes the one-time claim credentials.
type ClaimResult struct {
	WriteResult
	IntentID   string `json:"intent_id"`
	Fence      uint64 `json:"fence"`
	LeaseToken string `json:"lease_token"`
	ExpiresAt  string `json:"expires_at"`
}

// Validate checks a claim response.
func (r ClaimResult) Validate() error {
	if err := r.WriteResult.Validate(); err != nil {
		return err
	}
	if err := ValidateComponent("claim.intent_id", r.IntentID); err != nil {
		return err
	}
	if r.Fence == 0 {
		return fmt.Errorf("claim.fence must be positive")
	}
	if err := ValidateComponent("claim.lease_token", r.LeaseToken); err != nil {
		return err
	}
	return ValidateComponent("claim.expires_at", r.ExpiresAt)
}

// CommandEnvelope is the transport-neutral command shape used by conformance
// clients. HTTP handlers decode the typed Body according to Type.
type CommandEnvelope struct {
	Type             CommandType     `json:"type"`
	CommandID        string          `json:"command_id"`
	ExpectedRevision *uint64         `json:"expected_revision,omitempty"`
	ProjectID        string          `json:"project_id,omitempty"`
	Body             json.RawMessage `json:"body"`
}

// Validate checks the envelope and project scope requirements.
func (e CommandEnvelope) Validate() error {
	if !e.Type.Valid() {
		return fmt.Errorf("unknown command type %q", e.Type)
	}
	if err := (CommandMetadata{CommandID: e.CommandID, ExpectedRevision: e.ExpectedRevision}).Validate(); err != nil {
		return err
	}
	if len(e.Body) == 0 || !json.Valid(e.Body) {
		return fmt.Errorf("command body is required and must be valid JSON")
	}
	if commandRequiresProject(e.Type) {
		if err := ValidateComponent("project_id", e.ProjectID); err != nil {
			return err
		}
	}
	return nil
}

// DecodeBody decodes the typed command body corresponding to Type.
func (e CommandEnvelope) DecodeBody() (any, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	var target any
	switch e.Type {
	case CommandProjectCreate:
		target = &ProjectCreateRequest{}
	case CommandProjectStop, CommandProjectResume:
		target = &ProjectActionRequest{}
	case CommandProjectComplete:
		target = &ProjectCompleteRequest{}
	case CommandProjectReopen:
		target = &ProjectReopenRequest{}
	case CommandProjectStagnate:
		target = &ProjectStagnateRequest{}
	case CommandFactCreate:
		target = &FactCreateRequest{}
	case CommandHintCreate:
		target = &HintCreateRequest{}
	case CommandIntentAbandon:
		target = &IntentAbandonRequest{}
	case CommandIntentCreate:
		target = &IntentCreateRequest{}
	case CommandIntentPropose:
		target = &IntentProposeRequest{}
	case CommandIntentClaim:
		target = &IntentClaimRequest{}
	case CommandIntentHeartbeat:
		target = &IntentHeartbeatRequest{}
	case CommandIntentRelease:
		target = &IntentReleaseRequest{}
	case CommandIntentConclude:
		target = &IntentConcludeRequest{}
	case CommandIntentReap:
		target = &IntentReapRequest{}
	case CommandWorkerRegister:
		target = &WorkerRegisterRequest{}
	case CommandVerify:
		target = &VerifyRequest{}
	case CommandExport:
		target = &ExportRequest{}
	case CommandSnapshot:
		target = &SnapshotRequest{}
	default:
		return nil, fmt.Errorf("unsupported command type %q", e.Type)
	}
	if e.Type == CommandIntentPropose {
		// The untrusted proposal body is decoded strictly: a misspelled field must
		// fail the command instead of silently defaulting.
		decoder := json.NewDecoder(bytes.NewReader(e.Body))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(target); err != nil {
			return nil, fmt.Errorf("decode %s body: %w", e.Type, err)
		}
		if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("decode %s body: trailing content", e.Type)
		}
	} else if err := json.Unmarshal(e.Body, target); err != nil {
		return nil, fmt.Errorf("decode %s body: %w", e.Type, err)
	}
	validator, ok := target.(interface{ Validate() error })
	if !ok {
		return nil, fmt.Errorf("command type %q has no validator", e.Type)
	}
	if err := validator.Validate(); err != nil {
		return nil, err
	}
	bodyMetadata, ok := commandMetadata(target)
	if !ok {
		return nil, fmt.Errorf("command type %q has no metadata", e.Type)
	}
	if bodyMetadata.CommandID != e.CommandID {
		return nil, fmt.Errorf("command body command_id %q does not match envelope %q", bodyMetadata.CommandID, e.CommandID)
	}
	if !equalOptionalRevision(bodyMetadata.ExpectedRevision, e.ExpectedRevision) {
		return nil, fmt.Errorf("command body expected_revision does not match envelope")
	}
	if verify, ok := target.(*VerifyRequest); ok && verify.ProjectID != e.ProjectID {
		return nil, fmt.Errorf("verify project_id %q does not match envelope %q", verify.ProjectID, e.ProjectID)
	}
	return target, nil
}

// Fingerprint returns a deterministic hash of the complete envelope. It is
// diagnostic only: a repeated command id still wins even if this changes.
func (e CommandEnvelope) Fingerprint() (string, error) {
	return domain.CommandFingerprint(e)
}

// Allows reports whether role may execute command. read is intentionally absent
// from every write command.
func Allows(role Role, command CommandType) bool {
	if !role.Valid() || !command.Valid() {
		return false
	}
	if role == RoleAdmin {
		// Admin is not an implicit worker. Lease mutation requires the worker
		// role so worker_id/token/fence always bind to an authenticated worker.
		switch command {
		case CommandIntentClaim, CommandIntentHeartbeat, CommandIntentRelease, CommandIntentConclude, CommandWorkerRegister:
			return false
		default:
			return true
		}
	}
	switch role {
	case RoleRead:
		return command == CommandVerify || command == CommandExport || command == CommandSnapshot
	case RoleWorker:
		switch command {
		case CommandIntentClaim, CommandIntentHeartbeat, CommandIntentRelease, CommandIntentConclude, CommandWorkerRegister:
			return true
		default:
			return false
		}
	case RoleConsumer:
		switch command {
		case CommandProjectComplete, CommandProjectReopen, CommandFactCreate, CommandHintCreate:
			return true
		default:
			return false
		}
	case RolePlanner:
		// A planner is an untrusted proposer: it may only submit fact-grounded
		// directions. It can never claim, conclude, complete, or write Facts, so
		// an injected proposal has no path to execution authority.
		return command == CommandIntentPropose
	default:
		return false
	}
}

func commandRequiresProject(command CommandType) bool {
	switch command {
	case CommandProjectCreate, CommandWorkerRegister:
		return false
	default:
		return true
	}
}

// validateIntentAction bounds the action name; it is echoed into prompts.
func validateIntentAction(action string) error {
	if err := ValidateComponent("intent.action", action); err != nil {
		return err
	}
	if len(action) > domain.MaxIntentActionBytes {
		return fmt.Errorf("intent.action has %d bytes, limit is %d", len(action), domain.MaxIntentActionBytes)
	}
	return nil
}

func validateClaimIdentity(intentID, workerID, leaseToken string, fence uint64, ttlSeconds int) error {
	if err := ValidateComponent("intent_id", intentID); err != nil {
		return err
	}
	if err := ValidateComponent("worker_id", workerID); err != nil {
		return err
	}
	if err := ValidateComponent("lease_token", leaseToken); err != nil {
		return err
	}
	if fence == 0 {
		return fmt.Errorf("fence must be positive")
	}
	if ttlSeconds <= 0 {
		return fmt.Errorf("ttl_seconds must be positive")
	}
	return nil
}

func validateUniqueStrings(name string, values []string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if err := ValidateComponent(name, value); err != nil {
			return err
		}
		if _, ok := seen[value]; ok {
			return fmt.Errorf("%s %q is duplicated", name, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func commandMetadata(command any) (CommandMetadata, bool) {
	switch typed := command.(type) {
	case *ProjectCreateRequest:
		return typed.CommandMetadata, true
	case *ProjectActionRequest:
		return typed.CommandMetadata, true
	case *ProjectCompleteRequest:
		return typed.CommandMetadata, true
	case *ProjectReopenRequest:
		return typed.CommandMetadata, true
	case *ProjectStagnateRequest:
		return typed.CommandMetadata, true
	case *FactCreateRequest:
		return typed.CommandMetadata, true
	case *HintCreateRequest:
		return typed.CommandMetadata, true
	case *IntentAbandonRequest:
		return typed.CommandMetadata, true
	case *IntentCreateRequest:
		return typed.CommandMetadata, true
	case *IntentProposeRequest:
		return typed.CommandMetadata, true
	case *IntentClaimRequest:
		return typed.CommandMetadata, true
	case *IntentHeartbeatRequest:
		return typed.CommandMetadata, true
	case *IntentReleaseRequest:
		return typed.CommandMetadata, true
	case *IntentConcludeRequest:
		return typed.CommandMetadata, true
	case *IntentReapRequest:
		return typed.CommandMetadata, true
	case *WorkerRegisterRequest:
		return typed.CommandMetadata, true
	case *VerifyRequest:
		return typed.CommandMetadata, true
	case *ExportRequest:
		return typed.CommandMetadata, true
	case *SnapshotRequest:
		return typed.CommandMetadata, true
	default:
		return CommandMetadata{}, false
	}
}

func equalOptionalRevision(left, right *uint64) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
