package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Board is the deterministic projection of a Run journal's Claim/Intent,
// evidence and exploration-graph records. Revision increments once per
// board-changing record.
type Board struct {
	RunID        string          `json:"run_id"`
	Revision     uint64          `json:"revision"`
	Claims       []Claim         `json:"claims,omitempty"`
	Intents      []Intent        `json:"intents,omitempty"`
	Attempts     []IntentAttempt `json:"attempts,omitempty"`
	Observations []Observation   `json:"observations,omitempty"`
	Artifacts    []Artifact      `json:"artifacts,omitempty"`
	Nodes        []Node          `json:"nodes,omitempty"`
	Edges        []Edge          `json:"edges,omitempty"`
}

// NewBoard returns an empty board for one Run.
func NewBoard(runID string) *Board { return &Board{RunID: runID} }

// Apply applies one journal record. Non-board records are valid replay input
// and leave the board unchanged.
func (b *Board) Apply(record Record) error {
	if b == nil {
		return errors.New("board is required")
	}
	if record.RunID != b.RunID {
		return fmt.Errorf("record run_id %q does not match board %q", record.RunID, b.RunID)
	}
	payload, err := DecodeRecord(record)
	if err != nil {
		return err
	}
	switch p := payload.(type) {
	case ClaimCreatedRecord:
		return b.addClaim(p.Claim)
	case IntentProposedRecord:
		return b.addIntent(p.Intent)
	// A denied proposal is an audit fact, not board state: it was never
	// authorized, so it must not appear in the frontier, in the revision count
	// or in any projection of what the Run decided to do.
	case IntentDeniedRecord:
		return nil
	case IntentClaimedRecord:
		return b.claimIntent(p)
	case IntentConcludedRecord:
		return b.concludeIntent(p)
	case IntentAbandonedRecord:
		return b.abandonIntent(p)
	case IntentReopenedRecord:
		return b.reopenIntent(p)
	case AttemptStartedRecord:
		return b.addAttempt(p.Attempt)
	case AttemptConcludedRecord:
		return b.updateAttempt(p.AttemptID, IntentAttemptConcluded, p.Conclusion, "", p.At)
	case AttemptFailedRecord:
		return b.updateAttempt(p.AttemptID, IntentAttemptFailed, "", p.Error, p.At)
	case AttemptCancelledRecord:
		return b.updateAttempt(p.AttemptID, IntentAttemptCancelled, "", "", p.At)
	case AttemptTimedOutRecord:
		return b.updateAttempt(p.AttemptID, IntentAttemptTimedOut, "", "", p.At)
	case ObservationCreatedRecord:
		return b.addObservation(p.Observation)
	case ArtifactStoredRecord:
		return b.addArtifact(p.Artifact)
	case NodeCreatedRecord:
		return b.addNode(p.Node)
	case NodeStateChangedRecord:
		return b.updateNodeState(p)
	case EdgeCreatedRecord:
		return b.addEdge(p.Edge)
	case GoalMetRecord:
		return b.markGoalMet(p)
	case RunResumedRecord:
		return b.normalizeResume(p.Normalizations, record.At)
	default:
		return nil
	}
}

// ApplyAll applies a record sequence and validates the resulting board.
func (b *Board) ApplyAll(records []Record) error {
	for _, record := range records {
		if err := b.Apply(record); err != nil {
			return err
		}
	}
	return b.Validate()
}

func (b *Board) addClaim(claim Claim) error {
	if err := ValidateClaim(claim); err != nil {
		return err
	}
	if _, _, ok := b.findClaim(claim.ID); ok {
		return fmt.Errorf("duplicate claim id %q", claim.ID)
	}
	b.Claims = append(b.Claims, claim)
	b.Revision++
	return nil
}

func (b *Board) addIntent(intent Intent) error {
	if err := ValidateIntent(intent); err != nil {
		return err
	}
	if _, _, ok := b.findIntent(intent.ID); ok {
		return fmt.Errorf("duplicate intent id %q", intent.ID)
	}
	b.Intents = append(b.Intents, intent)
	b.Revision++
	return nil
}

func (b *Board) claimIntent(p IntentClaimedRecord) error {
	i, intent, ok := b.findIntent(p.IntentID)
	if !ok {
		return fmt.Errorf("intent %q not found", p.IntentID)
	}
	if intent.State != IntentOpen {
		return fmt.Errorf("intent %q is %s, not open", intent.ID, intent.State)
	}
	if strings.TrimSpace(p.ExecutorID) == "" {
		return errors.New("intent claim requires executor_id")
	}
	at := p.At.UTC()
	intent.State = IntentClaimed
	intent.ExecutorID = p.ExecutorID
	intent.ClaimedAt = &at
	b.Intents[i] = intent
	b.Revision++
	return nil
}

func (b *Board) concludeIntent(p IntentConcludedRecord) error {
	i, intent, ok := b.findIntent(p.IntentID)
	if !ok {
		return fmt.Errorf("intent %q not found", p.IntentID)
	}
	if intent.State != IntentClaimed {
		return fmt.Errorf("intent %q is %s, not claimed", intent.ID, intent.State)
	}
	if _, _, ok := b.findClaim(p.ResultClaimID); !ok {
		return fmt.Errorf("result claim %q not found", p.ResultClaimID)
	}
	at := p.At.UTC()
	intent.State = IntentConcluded
	intent.ResultClaimID = p.ResultClaimID
	intent.ConcludedAt = &at
	b.Intents[i] = intent
	b.Revision++
	return nil
}

func (b *Board) abandonIntent(p IntentAbandonedRecord) error {
	i, intent, ok := b.findIntent(p.IntentID)
	if !ok {
		return fmt.Errorf("intent %q not found", p.IntentID)
	}
	if intent.State != IntentOpen && intent.State != IntentClaimed {
		return fmt.Errorf("intent %q is %s and cannot be abandoned", intent.ID, intent.State)
	}
	intent.State = IntentAbandoned
	intent.Error = p.Reason
	b.Intents[i] = intent
	b.Revision++
	return nil
}

// reopenIntent returns a claimed Intent to the open column after an attempt
// failed but the per-Intent attempt budget is not exhausted.
func (b *Board) reopenIntent(p IntentReopenedRecord) error {
	i, intent, ok := b.findIntent(p.IntentID)
	if !ok {
		return fmt.Errorf("intent %q not found", p.IntentID)
	}
	if intent.State != IntentClaimed {
		return fmt.Errorf("intent %q is %s, not claimed", intent.ID, intent.State)
	}
	intent.State = IntentOpen
	intent.ExecutorID = ""
	intent.ClaimedAt = nil
	b.Intents[i] = intent
	b.Revision++
	return nil
}

func (b *Board) addAttempt(attempt IntentAttempt) error {
	if err := validateAttempt(attempt); err != nil {
		return err
	}
	if _, _, ok := b.findAttempt(attempt.ID); ok {
		return fmt.Errorf("duplicate attempt id %q", attempt.ID)
	}
	b.Attempts = append(b.Attempts, attempt)
	b.Revision++
	return nil
}

func (b *Board) updateAttempt(id string, phase IntentAttemptPhase, conclusion, failure string, at time.Time) error {
	i, attempt, ok := b.findAttempt(id)
	if !ok {
		return fmt.Errorf("attempt %q not found", id)
	}
	if attempt.Phase != IntentAttemptRunning {
		return fmt.Errorf("attempt %q is %s, not running", id, attempt.Phase)
	}
	attempt.Phase = phase
	attempt.Conclusion = conclusion
	attempt.Error = failure
	attempt.FinishedAt = at.UTC()
	b.Attempts[i] = attempt
	b.Revision++
	return nil
}

func (b *Board) addObservation(observation Observation) error {
	if err := validateObservation(observation); err != nil {
		return err
	}
	if _, _, ok := b.findObservation(observation.ID); ok {
		return fmt.Errorf("duplicate observation id %q", observation.ID)
	}
	b.Observations = append(b.Observations, observation)
	b.Revision++
	return nil
}

func (b *Board) addArtifact(artifact Artifact) error {
	if err := validateArtifact(artifact); err != nil {
		return err
	}
	for _, existing := range b.Artifacts {
		if existing.ID == artifact.ID && existing.AttemptID == artifact.AttemptID && existing.Name == artifact.Name {
			return fmt.Errorf("duplicate artifact %q for attempt %q", artifact.Name, artifact.AttemptID)
		}
	}
	b.Artifacts = append(b.Artifacts, artifact)
	b.Revision++
	return nil
}

// markGoalMet applies a prove_goal: the evidence node must exist and the goal
// must be an open goal node. It adds the proves edge idempotently and flips the
// goal to met in one board revision.
//
// Evidence is validated here, not only in the kernel, because GoalMetRecord and
// EdgeCreatedRecord can be replayed or applied through the public Board API. A
// proves edge must always run from confirmed, provenance-bearing evidence; the
// origin fact restates the objective and must never prove it.
func (b *Board) markGoalMet(p GoalMetRecord) error {
	goalIndex, goal, ok := b.findNode(p.GoalID)
	if !ok {
		return fmt.Errorf("goal %q not found", p.GoalID)
	}
	if goal.Kind != NodeGoal {
		return fmt.Errorf("node %q is %s, not a goal", p.GoalID, goal.Kind)
	}
	if goal.State != NodeOpen {
		return fmt.Errorf("goal %q is %s, not open", p.GoalID, goal.State)
	}
	if p.EvidenceID == p.GoalID {
		return fmt.Errorf("goal %q cannot prove itself", p.GoalID)
	}
	_, evidence, ok := b.findNode(p.EvidenceID)
	if !ok {
		return fmt.Errorf("evidence node %q not found", p.EvidenceID)
	}
	if err := b.validateEvidenceNode(evidence); err != nil {
		return err
	}
	at := p.At.UTC()
	// goal.State == NodeOpen above already guarantees the goal->met transition is
	// legal, so no ValidateNodeTransition re-check is needed here.
	b.Nodes[goalIndex].State = NodeMet
	b.Nodes[goalIndex].UpdatedAt = at
	if p.Reason != "" {
		b.Nodes[goalIndex].Reason = p.Reason
	}
	b.addEdgeNoRevision(Edge{RunID: b.RunID, From: p.EvidenceID, Rel: EdgeProves, To: p.GoalID, CreatedAt: at})
	b.Revision++
	return nil
}

// indexOfNode returns the slice index of a validated node ID.
func indexOfNode(nodes []Node, id string) int {
	for i := range nodes {
		if nodes[i].ID == id {
			return i
		}
	}
	return -1
}

// addEdgeNoRevision appends an edge that is part of a larger atomic board
// change, so the caller owns the single revision increment.
func (b *Board) addEdgeNoRevision(edge Edge) {
	for _, existing := range b.Edges {
		if existing.From == edge.From && existing.Rel == edge.Rel && existing.To == edge.To {
			return
		}
	}
	b.Edges = append(b.Edges, edge)
}

// GoalsMet reports whether every goal node is met and each has a valid proving
// edge. Success re-checks provenance rather than trusting an edge that a replay
// or a direct Board mutation may have inserted.
func (b *Board) GoalsMet() bool {
	found := false
	for _, node := range b.Nodes {
		if node.Kind != NodeGoal {
			continue
		}
		found = true
		if node.State != NodeMet || !b.goalHasValidProof(node.ID) {
			return false
		}
	}
	return found
}

// ProvenArtifacts returns the artifacts cited by the valid proving edges that
// GoalsMet accepts, deduplicated by SHA-256. It lets a caller re-open and
// re-hash the evidence that a graph success actually rests on, rather than
// trusting the board's own references.
func (b *Board) ProvenArtifacts() []Artifact {
	byID := make(map[string]Artifact, len(b.Artifacts))
	for _, artifact := range b.Artifacts {
		byID[artifact.ID] = artifact
	}
	observations := make(map[string]Observation, len(b.Observations))
	for _, observation := range b.Observations {
		observations[observation.ID] = observation
	}
	seen := make(map[string]bool)
	var out []Artifact
	add := func(artifact Artifact) {
		key := artifact.SHA256
		if key == "" {
			key = artifact.ID
		}
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, artifact)
	}
	for _, edge := range b.Edges {
		if edge.Rel != EdgeProves {
			continue
		}
		if err := b.validateProvesEdge(edge); err != nil {
			continue
		}
		_, source, ok := b.findNode(edge.From)
		if !ok {
			continue
		}
		claimID, ok := b.nodeClaimID(source)
		if !ok {
			continue
		}
		_, claim, ok := b.findClaim(claimID)
		if !ok {
			continue
		}
		for _, artifactID := range claim.ArtifactIDs {
			if artifact, ok := byID[artifactID]; ok {
				add(artifact)
			}
		}
		for _, observationID := range claim.ObservationIDs {
			observation, ok := observations[observationID]
			if !ok {
				continue
			}
			for _, artifact := range observation.Evidence {
				add(artifact)
			}
		}
	}
	return out
}

// nodeClaimID returns the claim id a node's payload names, if any.
func (b *Board) nodeClaimID(node Node) (string, bool) {
	return NodeClaimID(node)
}

// NodeClaimID returns the claim id a node's payload names, if any. Payloads are
// opaque to the graph, so an unparseable or claim-less payload reports false.
func NodeClaimID(node Node) (string, bool) {
	var payload struct {
		ClaimID string `json:"claim_id"`
	}
	if err := json.Unmarshal(node.Payload, &payload); err != nil || payload.ClaimID == "" {
		return "", false
	}
	return payload.ClaimID, true
}

// validateEvidenceNode enforces that a proof source node is confirmed evidence:
// a fact or finding backed by a claim that itself requires and carries archived
// observations or artifacts. Origin is mirrored as a fact, so the claim kind
// check (not the node kind) is what rejects it.
func (b *Board) validateEvidenceNode(node Node) error {
	if node.Kind != NodeFact && node.Kind != NodeFinding {
		return fmt.Errorf("evidence node %q is a %s node; a proof must cite a fact or finding", node.ID, node.Kind)
	}
	if node.State != NodeConfirmed {
		return fmt.Errorf("evidence node %q is %s, not confirmed", node.ID, node.State)
	}
	claimID, ok := b.nodeClaimID(node)
	if !ok {
		return fmt.Errorf("evidence node %q records no claim provenance", node.ID)
	}
	_, claim, ok := b.findClaim(claimID)
	if !ok {
		return fmt.Errorf("evidence node %q references missing claim %q", node.ID, claimID)
	}
	if !claim.Kind.RequiresEvidence() {
		return fmt.Errorf("evidence node %q is backed by a %s claim, which requires no evidence", node.ID, claim.Kind)
	}
	if len(claim.ObservationIDs) == 0 && len(claim.ArtifactIDs) == 0 {
		return fmt.Errorf("evidence node %q records no observation or artifact", node.ID)
	}
	return nil
}

// validateProvesEdge enforces the full proves invariant: a confirmed fact or
// finding with real claim provenance, pointing at a goal.
func (b *Board) validateProvesEdge(edge Edge) error {
	if edge.Rel != EdgeProves {
		return fmt.Errorf("edge relation %q is not %s", edge.Rel, EdgeProves)
	}
	if edge.From == edge.To {
		return fmt.Errorf("proves edge %q cannot prove itself", edge.From)
	}
	_, source, ok := b.findNode(edge.From)
	if !ok {
		return fmt.Errorf("proves edge references missing source node %q", edge.From)
	}
	_, target, ok := b.findNode(edge.To)
	if !ok {
		return fmt.Errorf("proves edge references missing goal node %q", edge.To)
	}
	if target.Kind != NodeGoal {
		return fmt.Errorf("proves edge target %q is a %s node, not a goal", edge.To, target.Kind)
	}
	return b.validateEvidenceNode(source)
}

// goalHasValidProof reports whether goalID is the target of at least one proves
// edge that passes the evidence invariant.
func (b *Board) goalHasValidProof(goalID string) bool {
	for _, edge := range b.Edges {
		if edge.Rel == EdgeProves && edge.To == goalID && b.validateProvesEdge(edge) == nil {
			return true
		}
	}
	return false
}

func (b *Board) addNode(node Node) error {
	if err := ValidateNode(node); err != nil {
		return err
	}
	if node.RunID != b.RunID {
		return fmt.Errorf("node %q run_id %q does not match board %q", node.ID, node.RunID, b.RunID)
	}
	if _, _, ok := b.findNode(node.ID); ok {
		return fmt.Errorf("duplicate node id %q", node.ID)
	}
	b.Nodes = append(b.Nodes, node)
	b.Revision++
	return nil
}

func (b *Board) updateNodeState(p NodeStateChangedRecord) error {
	i, node, ok := b.findNode(p.NodeID)
	if !ok {
		return fmt.Errorf("node %q not found", p.NodeID)
	}
	if node.State != p.From {
		return fmt.Errorf("node %q is %s, not %s", node.ID, node.State, p.From)
	}
	if err := ValidateNodeTransition(node.Kind, p.From, p.To); err != nil {
		return err
	}
	node.State = p.To
	node.UpdatedAt = p.At.UTC()
	if p.Reason != "" {
		node.Reason = p.Reason
	}
	b.Nodes[i] = node
	b.Revision++
	return nil
}

// addEdge inserts a graph edge. Duplicate edges are idempotent: a planner may
// re-derive the same relation across rounds without failing the run.
func (b *Board) addEdge(edge Edge) error {
	if err := ValidateEdge(edge); err != nil {
		return err
	}
	if edge.RunID != b.RunID {
		return fmt.Errorf("edge run_id %q does not match board %q", edge.RunID, b.RunID)
	}
	if edge.Rel == EdgeProves {
		if err := b.validateProvesEdge(edge); err != nil {
			return err
		}
	}
	for _, existing := range b.Edges {
		if existing.From == edge.From && existing.Rel == edge.Rel && existing.To == edge.To {
			return nil
		}
	}
	b.Edges = append(b.Edges, edge)
	b.Revision++
	return nil
}

// FindNode returns the slice index and value of one graph node.
func (b *Board) FindNode(id string) (int, Node, bool) {
	return b.findNode(id)
}

// FindClaim returns the slice index and value of one claim.
func (b *Board) FindClaim(id string) (int, Claim, bool) {
	return b.findClaim(id)
}

// findNode returns the index and value of one graph node.
func (b *Board) findNode(id string) (int, Node, bool) {
	for i, node := range b.Nodes {
		if node.ID == id {
			return i, node, true
		}
	}
	return -1, Node{}, false
}

// normalizeResume applies run.resumed normalizations deterministically so a
// replay reconstructs exactly the board the resumed process adopted.
func (b *Board) normalizeResume(normalizations []string, at time.Time) error {
	changed := false
	for _, normalization := range normalizations {
		switch normalization {
		case NormalizeAttemptsInterrupted:
			for i := range b.Attempts {
				if b.Attempts[i].Phase != IntentAttemptRunning {
					continue
				}
				b.Attempts[i].Phase = IntentAttemptInterrupted
				if b.Attempts[i].Error == "" {
					b.Attempts[i].Error = "interrupted by resume"
				}
				b.Attempts[i].FinishedAt = at.UTC()
				changed = true
			}
		case NormalizeIntentsReopened:
			for i := range b.Intents {
				if b.Intents[i].State != IntentClaimed {
					continue
				}
				b.Intents[i].State = IntentOpen
				b.Intents[i].ExecutorID = ""
				b.Intents[i].ClaimedAt = nil
				// The graph mirror must reopen too. It is updated inside this
				// branch rather than through updateNodeState so the whole resume
				// normalization still costs exactly one board revision.
				if nodeIndex := indexOfNode(b.Nodes, b.Intents[i].ID); nodeIndex >= 0 &&
					b.Nodes[nodeIndex].Kind == NodeIntent && b.Nodes[nodeIndex].State == NodeRunning {
					b.Nodes[nodeIndex].State = NodeOpen
					b.Nodes[nodeIndex].UpdatedAt = at.UTC()
				}
				changed = true
			}
		default:
			return fmt.Errorf("unknown resume normalization %q", normalization)
		}
	}
	if changed {
		b.Revision++
	}
	return nil
}

// Validate checks identity, lifecycle and evidence references.
func (b *Board) Validate() error {
	if b == nil {
		return errors.New("board is required")
	}
	if strings.TrimSpace(b.RunID) == "" {
		return errors.New("board run_id is required")
	}
	claims := map[string]Claim{}
	for _, claim := range b.Claims {
		if err := ValidateClaim(claim); err != nil {
			return err
		}
		if claim.RunID != b.RunID {
			return fmt.Errorf("claim %q run_id %q does not match board %q", claim.ID, claim.RunID, b.RunID)
		}
		if _, ok := claims[claim.ID]; ok {
			return fmt.Errorf("duplicate claim id %q", claim.ID)
		}
		claims[claim.ID] = claim
	}
	intents := map[string]Intent{}
	for _, intent := range b.Intents {
		if err := ValidateIntent(intent); err != nil {
			return err
		}
		if intent.RunID != b.RunID {
			return fmt.Errorf("intent %q run_id %q does not match board %q", intent.ID, intent.RunID, b.RunID)
		}
		if _, ok := intents[intent.ID]; ok {
			return fmt.Errorf("duplicate intent id %q", intent.ID)
		}
		for _, claimID := range intent.FromClaimIDs {
			if _, ok := claims[claimID]; !ok {
				return fmt.Errorf("intent %q references missing claim %q", intent.ID, claimID)
			}
		}
		if intent.State == IntentClaimed || intent.State == IntentConcluded {
			if strings.TrimSpace(intent.ExecutorID) == "" {
				return fmt.Errorf("intent %q has no executor", intent.ID)
			}
			if intent.ClaimedAt == nil {
				return fmt.Errorf("intent %q has no claimed_at", intent.ID)
			}
		}
		if intent.State == IntentConcluded {
			if intent.ConcludedAt == nil {
				return fmt.Errorf("intent %q has no concluded_at", intent.ID)
			}
			if _, ok := claims[intent.ResultClaimID]; !ok {
				return fmt.Errorf("intent %q references missing result claim %q", intent.ID, intent.ResultClaimID)
			}
		}
		intents[intent.ID] = intent
	}
	attempts := map[string]IntentAttempt{}
	for _, attempt := range b.Attempts {
		if err := validateAttempt(attempt); err != nil {
			return err
		}
		if attempt.RunID != b.RunID {
			return fmt.Errorf("attempt %q run_id %q does not match board %q", attempt.ID, attempt.RunID, b.RunID)
		}
		if _, ok := attempts[attempt.ID]; ok {
			return fmt.Errorf("duplicate attempt id %q", attempt.ID)
		}
		if _, ok := intents[attempt.IntentID]; !ok {
			return fmt.Errorf("attempt %q references missing intent %q", attempt.ID, attempt.IntentID)
		}
		if attempt.Phase == IntentAttemptRunning {
			if !attempt.FinishedAt.IsZero() {
				return fmt.Errorf("running attempt %q has finished_at", attempt.ID)
			}
		} else if attempt.FinishedAt.IsZero() {
			return fmt.Errorf("finished attempt %q has no finished_at", attempt.ID)
		}
		attempts[attempt.ID] = attempt
	}
	observations := map[string]Observation{}
	for _, observation := range b.Observations {
		if err := validateObservation(observation); err != nil {
			return err
		}
		if observation.RunID != b.RunID {
			return fmt.Errorf("observation %q run_id %q does not match board %q", observation.ID, observation.RunID, b.RunID)
		}
		if _, ok := observations[observation.ID]; ok {
			return fmt.Errorf("duplicate observation id %q", observation.ID)
		}
		if _, ok := intents[observation.IntentID]; !ok {
			return fmt.Errorf("observation %q references missing intent %q", observation.ID, observation.IntentID)
		}
		if attempt, ok := attempts[observation.AttemptID]; !ok {
			return fmt.Errorf("observation %q references missing attempt %q", observation.ID, observation.AttemptID)
		} else if attempt.IntentID != observation.IntentID {
			return fmt.Errorf("observation %q intent %q does not match attempt intent %q", observation.ID, observation.IntentID, attempt.IntentID)
		}
		observations[observation.ID] = observation
	}
	artifacts := map[string]Artifact{}
	artifactKeys := map[string]bool{}
	for _, artifact := range b.Artifacts {
		if err := validateArtifact(artifact); err != nil {
			return err
		}
		if artifact.RunID != b.RunID {
			return fmt.Errorf("artifact %q run_id %q does not match board %q", artifact.ID, artifact.RunID, b.RunID)
		}
		key := artifact.ID + "\x00" + artifact.AttemptID + "\x00" + artifact.Name
		if artifactKeys[key] {
			return fmt.Errorf("duplicate artifact %q for attempt %q", artifact.Name, artifact.AttemptID)
		}
		artifactKeys[key] = true
		artifacts[artifact.ID] = artifact
	}
	for _, claim := range b.Claims {
		if claim.SourceIntentID != "" {
			if _, ok := intents[claim.SourceIntentID]; !ok {
				return fmt.Errorf("claim %q references missing source intent %q", claim.ID, claim.SourceIntentID)
			}
		}
		for _, observationID := range claim.ObservationIDs {
			if _, ok := observations[observationID]; !ok {
				return fmt.Errorf("claim %q references missing observation %q", claim.ID, observationID)
			}
		}
		for _, artifactID := range claim.ArtifactIDs {
			if _, ok := artifacts[artifactID]; !ok {
				return fmt.Errorf("claim %q references missing artifact %q", claim.ID, artifactID)
			}
		}
	}
	for _, observation := range b.Observations {
		for _, artifact := range observation.Evidence {
			if !b.hasArtifact(artifact.ID, observation.AttemptID) {
				return fmt.Errorf("observation %q references missing artifact %q for attempt %q", observation.ID, artifact.ID, observation.AttemptID)
			}
		}
	}
	nodes := map[string]Node{}
	for _, node := range b.Nodes {
		if err := ValidateNode(node); err != nil {
			return err
		}
		if node.RunID != b.RunID {
			return fmt.Errorf("node %q run_id %q does not match board %q", node.ID, node.RunID, b.RunID)
		}
		if _, ok := nodes[node.ID]; ok {
			return fmt.Errorf("duplicate node id %q", node.ID)
		}
		nodes[node.ID] = node
	}
	edges := map[string]bool{}
	for _, edge := range b.Edges {
		if err := ValidateEdge(edge); err != nil {
			return err
		}
		if edge.RunID != b.RunID {
			return fmt.Errorf("edge run_id %q does not match board %q", edge.RunID, b.RunID)
		}
		if _, ok := nodes[edge.From]; !ok {
			return fmt.Errorf("edge references missing node %q", edge.From)
		}
		if _, ok := nodes[edge.To]; !ok {
			return fmt.Errorf("edge references missing node %q", edge.To)
		}
		key := edge.From + "\x00" + string(edge.Rel) + "\x00" + edge.To
		if edges[key] {
			return fmt.Errorf("duplicate edge %q -%s-> %q", edge.From, edge.Rel, edge.To)
		}
		if edge.Rel == EdgeProves {
			if err := b.validateProvesEdge(edge); err != nil {
				return err
			}
		}
		edges[key] = true
	}
	return nil
}

func (b *Board) hasArtifact(id, attemptID string) bool {
	for _, artifact := range b.Artifacts {
		if artifact.ID == id && artifact.AttemptID == attemptID {
			return true
		}
	}
	return false
}

func (b *Board) findClaim(id string) (int, Claim, bool) {
	for i, claim := range b.Claims {
		if claim.ID == id {
			return i, claim, true
		}
	}
	return 0, Claim{}, false
}

func (b *Board) findIntent(id string) (int, Intent, bool) {
	for i, intent := range b.Intents {
		if intent.ID == id {
			return i, intent, true
		}
	}
	return 0, Intent{}, false
}

func (b *Board) findAttempt(id string) (int, IntentAttempt, bool) {
	for i, attempt := range b.Attempts {
		if attempt.ID == id {
			return i, attempt, true
		}
	}
	return 0, IntentAttempt{}, false
}

func (b *Board) findObservation(id string) (int, Observation, bool) {
	for i, observation := range b.Observations {
		if observation.ID == id {
			return i, observation, true
		}
	}
	return 0, Observation{}, false
}

func validateAttempt(attempt IntentAttempt) error {
	if strings.TrimSpace(attempt.ID) == "" || strings.TrimSpace(attempt.RunID) == "" ||
		strings.TrimSpace(attempt.IntentID) == "" || strings.TrimSpace(attempt.SessionID) == "" {
		return errors.New("attempt id, run_id, intent_id and session_id are required")
	}
	switch attempt.Phase {
	case IntentAttemptRunning, IntentAttemptConcluded, IntentAttemptFailed, IntentAttemptCancelled, IntentAttemptTimedOut, IntentAttemptInterrupted:
		return nil
	default:
		return fmt.Errorf("unknown attempt phase %q", attempt.Phase)
	}
}

func validateObservation(observation Observation) error {
	if strings.TrimSpace(observation.ID) == "" || strings.TrimSpace(observation.RunID) == "" ||
		strings.TrimSpace(observation.IntentID) == "" || strings.TrimSpace(observation.AttemptID) == "" ||
		strings.TrimSpace(observation.Kind) == "" || strings.TrimSpace(observation.Target) == "" {
		return errors.New("observation id, run_id, intent_id, attempt_id, kind and target are required")
	}
	if len(observation.Evidence) == 0 {
		return fmt.Errorf("observation %q requires evidence", observation.ID)
	}
	return nil
}

func validateArtifact(artifact Artifact) error {
	if strings.TrimSpace(artifact.ID) == "" || strings.TrimSpace(artifact.RunID) == "" ||
		strings.TrimSpace(artifact.AttemptID) == "" || strings.TrimSpace(artifact.Name) == "" {
		return errors.New("artifact id, run_id, attempt_id and name are required")
	}
	if len(artifact.SHA256) != 64 {
		return fmt.Errorf("artifact %q sha256 must be 64 hex characters", artifact.ID)
	}
	if artifact.ID != artifact.SHA256 {
		return fmt.Errorf("artifact %q id does not match content hash %q", artifact.ID, artifact.SHA256)
	}
	if artifact.Size < 0 {
		return fmt.Errorf("artifact %q size must not be negative", artifact.ID)
	}
	return nil
}
