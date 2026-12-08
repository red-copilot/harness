package core

import (
	"encoding/json"
	"io"
	"time"
)

// ObservationProposal references workspace files, never artifact identities.
type ObservationProposal struct {
	LocalID       string   `json:"local_id"`
	Kind          string   `json:"kind"`
	Summary       string   `json:"summary"`
	Target        string   `json:"target"`
	EvidenceFiles []string `json:"evidence_files"`
	// Facts is the structured half of the observation. Each fact must cite
	// evidence files of this same observation; the kernel resolves them to
	// artifact ids and rejects anything it cannot trace.
	Facts []FactProposal `json:"facts,omitempty"`
}

// Observation is immutable evidence-backed state.
type Observation struct {
	ID        string     `json:"id"`
	RunID     string     `json:"run_id"`
	IntentID  string     `json:"intent_id"`
	AttemptID string     `json:"attempt_id"`
	Kind      string     `json:"kind"`
	Summary   string     `json:"summary"`
	Target    string     `json:"target"`
	Evidence  []Artifact `json:"evidence,omitempty"`
	// Facts are the queryable assertions extracted from this observation. They
	// carry provenance and taint so the planner can use them without trusting
	// them as instructions.
	Facts     []Fact    `json:"facts,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Artifact and ArtifactInput are content-addressed evidence records.
type Artifact struct {
	ID        string    `json:"id"`
	RunID     string    `json:"run_id"`
	AttemptID string    `json:"attempt_id"`
	SessionID string    `json:"session_id"`
	Name      string    `json:"name"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Redacted  bool      `json:"redacted,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type ArtifactInput struct {
	RunID     string
	AttemptID string
	SessionID string
	Name      string
	MediaType string
	Size      int64
	Content   io.Reader
}

// VerdictAuthority names what may declare a Run successful.
type VerdictAuthority string

const (
	// VerdictAuthorityVerifier is an external verifier program's judgement.
	VerdictAuthorityVerifier VerdictAuthority = "verifier"
	// VerdictAuthorityBackend is a backend's own terminal completion.
	VerdictAuthorityBackend VerdictAuthority = "backend"
	// VerdictAuthorityGraph is the exploration graph's own prove_goal record:
	// every goal node reached met with at least one proving edge. This is the
	// ARTEX-style in-graph authority.
	VerdictAuthorityGraph VerdictAuthority = "graph"
)

type Verdict struct {
	Authority VerdictAuthority `json:"authority,omitempty"`
	Success   bool             `json:"success"`
	// Level is the strength of the check behind this verdict. Zero means the
	// verifier did not declare one, which is the pre-MCL behaviour.
	Level VerificationLevel `json:"level,omitempty"`
	Score float64           `json:"score,omitempty"`
	// Complete reports whether the objective is fully satisfied. Nil means the
	// verifier did not say, which keeps every existing verifier on the old
	// "success means done" path.
	Complete *bool `json:"complete,omitempty"`
	// Progress is a human-readable "1/4" used by the report and the planner.
	Progress string `json:"progress,omitempty"`
	Message  string `json:"message,omitempty"`
	// Claims carries the per-finding judgement. A finding without an entry is
	// reported as needs_review rather than confirmed.
	Claims   []ClaimVerdict  `json:"claims,omitempty"`
	Evidence json.RawMessage `json:"evidence,omitempty"`
}

type EvidenceArchiveRequest struct {
	Now           time.Time
	RunID         string
	IntentID      string
	AttemptID     string
	SessionID     string
	WorkspaceDir  string
	Target        TargetBinding
	Observations  []ObservationProposal
	MaxFiles      int
	MaxFileBytes  int64
	MaxTotalBytes int64
}
