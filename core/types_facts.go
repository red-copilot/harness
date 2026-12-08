package core

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxFactValueBytes bounds one fact value. It is a constant rather than a
// policy field on purpose: adding a field to ContextPolicy would change the
// canonical encoding of every stored manifest and invalidate its digest.
const MaxFactValueBytes = 512

// ErrFactProvenance marks a fact that cannot be tied to archived evidence. The
// kernel turns it into a failed attempt, never into an accepted observation.
var ErrFactProvenance = errors.New("fact provenance is missing")

// Taint marks whether observed content may be treated as instructions. The zero
// value is untrusted: a fact that does not say it is clean is not clean.
type Taint string

const (
	// TaintClean means the content came from the harness itself, not from the
	// target.
	TaintClean Taint = "clean"
	// TaintUntrusted means the content came from the target or the network and
	// may carry injected instructions.
	TaintUntrusted Taint = "untrusted"
)

// Effective resolves the fail-closed default: anything that is not explicitly
// clean is untrusted.
func (t Taint) Effective() Taint {
	if t == TaintClean {
		return TaintClean
	}
	return TaintUntrusted
}

// Valid reports whether the taint is a declared value (empty included).
func (t Taint) Valid() bool {
	return t == "" || t == TaintClean || t == TaintUntrusted
}

// FactSource names where a fact came from. The minimal closed loop only accepts
// observation-backed facts; model recollection is not a source.
type FactSource string

const (
	// FactSourceObservation is a fact extracted from an archived observation.
	FactSourceObservation FactSource = "observation"
)

// Fact is one structured, provenance-carrying assertion about the target. It is
// what makes "what did we see" queryable instead of prose in a summary.
type Fact struct {
	Kind       string     `json:"kind"`
	Subject    string     `json:"subject"`
	Predicate  string     `json:"predicate"`
	Value      string     `json:"value"`
	Confidence float64    `json:"confidence,omitempty"`
	Taint      Taint      `json:"taint,omitempty"`
	Source     FactSource `json:"source"`
	// ObservationID and ArtifactIDs are filled by the kernel, never by the
	// model: the model cannot name evidence it has not produced.
	ObservationID string   `json:"observation_id,omitempty"`
	ArtifactIDs   []string `json:"artifact_ids,omitempty"`
}

// FactProposal is the model-supplied half of a Fact. It cites workspace files
// that must belong to the same Observation.
type FactProposal struct {
	Kind          string   `json:"kind"`
	Subject       string   `json:"subject"`
	Predicate     string   `json:"predicate"`
	Value         string   `json:"value"`
	Confidence    float64  `json:"confidence,omitempty"`
	Taint         Taint    `json:"taint,omitempty"`
	EvidenceFiles []string `json:"evidence_files,omitempty"`
}

// ValidateFact rejects a fact that cannot be traced back to archived evidence.
func ValidateFact(fact Fact) error {
	if err := validateFactFields(fact.Kind, fact.Subject, fact.Predicate, fact.Value, fact.Confidence, fact.Taint); err != nil {
		return err
	}
	if fact.Source != FactSourceObservation {
		return fmt.Errorf("%w: fact source %q is not supported", ErrFactProvenance, fact.Source)
	}
	if strings.TrimSpace(fact.ObservationID) == "" {
		return fmt.Errorf("%w: fact has no observation id", ErrFactProvenance)
	}
	if len(fact.ArtifactIDs) == 0 {
		return fmt.Errorf("%w: fact has no artifact ids", ErrFactProvenance)
	}
	return nil
}

// ValidateFactProposal rejects a proposed fact before any evidence is archived.
func ValidateFactProposal(fact FactProposal) error {
	if err := validateFactFields(fact.Kind, fact.Subject, fact.Predicate, fact.Value, fact.Confidence, fact.Taint); err != nil {
		return err
	}
	if len(fact.EvidenceFiles) == 0 {
		return fmt.Errorf("%w: fact has no evidence files", ErrFactProvenance)
	}
	return nil
}

func validateFactFields(kind, subject, predicate, value string, confidence float64, taint Taint) error {
	if strings.TrimSpace(kind) == "" || strings.TrimSpace(subject) == "" || strings.TrimSpace(predicate) == "" {
		return errors.New("fact requires kind, subject and predicate")
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("fact requires a value")
	}
	if utf8.RuneCountInString(value) > MaxFactValueBytes {
		return fmt.Errorf("fact value exceeds %d characters", MaxFactValueBytes)
	}
	if confidence < 0 || confidence > 1 {
		return fmt.Errorf("fact confidence %v is outside [0,1]", confidence)
	}
	if !taint.Valid() {
		return fmt.Errorf("fact taint %q is unknown", taint)
	}
	return nil
}

// FactRejection records a fact the kernel refused to put on the board. The
// attempt continues: dropping an annotation is cheap, dropping a whole attempt
// because one metadata field was wrong throws away the work that produced it.
type FactRejection struct {
	Observation string
	Index       int
	Reason      string
}

// MaterializeFactsLenient binds the facts it can and reports the ones it
// cannot. Two failures stay fatal because they are structural, not content:
// a missing observation id, and a file/artifact list that is not index
// aligned. Everything else is per-fact.
func MaterializeFactsLenient(proposals []FactProposal, observation string, observationID string, files []string, artifacts []Artifact) ([]Fact, []FactRejection, error) {
	if len(proposals) == 0 {
		return nil, nil, nil
	}
	if strings.TrimSpace(observationID) == "" {
		return nil, nil, fmt.Errorf("%w: observation id is required", ErrFactProvenance)
	}
	if len(files) != len(artifacts) {
		return nil, nil, fmt.Errorf("%w: %d files archived as %d artifacts", ErrFactProvenance, len(files), len(artifacts))
	}
	idsByFile := make(map[string][]string, len(files))
	for i, file := range files {
		clean := strings.TrimPrefix(file, "./")
		idsByFile[clean] = append(idsByFile[clean], artifacts[i].ID)
	}
	out := make([]Fact, 0, len(proposals))
	var rejected []FactRejection
	for i, proposal := range proposals {
		if err := ValidateFactProposal(proposal); err != nil {
			rejected = append(rejected, FactRejection{Observation: observation, Index: i, Reason: err.Error()})
			continue
		}
		var ids []string
		var missing string
		for _, file := range proposal.EvidenceFiles {
			clean := strings.TrimPrefix(file, "./")
			matched, ok := idsByFile[clean]
			if !ok {
				missing = file
				break
			}
			ids = append(ids, matched...)
		}
		if missing != "" {
			rejected = append(rejected, FactRejection{
				Observation: observation, Index: i,
				Reason: fmt.Sprintf("cites %q which is not evidence of this observation", missing),
			})
			continue
		}
		if len(ids) == 0 {
			rejected = append(rejected, FactRejection{Observation: observation, Index: i, Reason: "cites no archived artifact"})
			continue
		}
		out = append(out, Fact{
			Kind: proposal.Kind, Subject: proposal.Subject, Predicate: proposal.Predicate,
			Value: proposal.Value, Confidence: proposal.Confidence, Taint: proposal.Taint.Effective(),
			Source: FactSourceObservation, ObservationID: observationID, ArtifactIDs: ids,
		})
	}
	return out, rejected, nil
}

// MaterializeFacts is the strict form: any rejected fact fails the call. It
// stays for callers that must not proceed with a partial fact set.
func MaterializeFacts(proposals []FactProposal, observationID string, files []string, artifacts []Artifact) ([]Fact, error) {
	facts, rejected, err := MaterializeFactsLenient(proposals, observationID, observationID, files, artifacts)
	if err != nil {
		return nil, err
	}
	if len(rejected) > 0 {
		return nil, fmt.Errorf("%w: fact %d %s", ErrFactProvenance, rejected[0].Index, rejected[0].Reason)
	}
	return facts, nil
}
