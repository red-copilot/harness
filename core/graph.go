package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// NodeKind is the role an exploration-graph node plays. The kinds mirror the
// ARTEX exploration graph so a run reads as a reasoning trail rather than a
// flat claim list: goals are what must be proven, intents are bounded
// directions, facts and findings are what workers write back, hints are
// operator nudges.
type NodeKind string

const (
	NodeGoal    NodeKind = "goal"
	NodeIntent  NodeKind = "intent"
	NodeFact    NodeKind = "fact"
	NodeFinding NodeKind = "finding"
	NodeHint    NodeKind = "hint"
)

// NodeState is the lifecycle of one graph node. States are scoped by kind:
// a goal moves open->met, an intent moves open->running->done, a fact moves
// candidate->confirmed. ValidateNodeTransition enforces the pairing.
type NodeState string

const (
	NodeOpen      NodeState = "open"
	NodeRunning   NodeState = "running"
	NodeDone      NodeState = "done"
	NodeMet       NodeState = "met"
	NodeAbandoned NodeState = "abandoned"
	NodeCandidate NodeState = "candidate"
	NodeConfirmed NodeState = "confirmed"
	NodeDismissed NodeState = "dismissed"
	NodeActive    NodeState = "active"
	NodeConsumed  NodeState = "consumed"
)

// EdgeRel is the relation between two graph nodes.
type EdgeRel string

const (
	// EdgeSpawns links a goal to an intent that serves it.
	EdgeSpawns EdgeRel = "spawns"
	// EdgeDerivedFrom links a child node to the parent it was reasoned from.
	EdgeDerivedFrom EdgeRel = "derived_from"
	// EdgeYields links an intent to the fact or finding it produced.
	EdgeYields EdgeRel = "yields"
	// EdgeProves links evidence to the goal it satisfies.
	EdgeProves EdgeRel = "proves"
)

// Node is one exploration-graph node. Payload carries kind-specific structured
// data (a goal's acceptance criteria, a finding's POC); it is stored verbatim
// and never interpreted by the kernel.
type Node struct {
	ID        string          `json:"id"`
	RunID     string          `json:"run_id"`
	Kind      NodeKind        `json:"kind"`
	State     NodeState       `json:"state"`
	Priority  int             `json:"priority,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	// SourceIntentID binds a fact or finding to the intent that produced it.
	SourceIntentID string `json:"source_intent_id,omitempty"`
	// Reason records why the node left its previous state (goal met,
	// intent abandoned, hint consumed).
	Reason string `json:"reason,omitempty"`
}

// Edge is one directed, labelled relation between two nodes.
type Edge struct {
	RunID     string    `json:"run_id"`
	From      string    `json:"from"`
	Rel       EdgeRel   `json:"rel"`
	To        string    `json:"to"`
	CreatedAt time.Time `json:"created_at"`
}

// GoalProof returns the goal and evidence linked by a proves edge.
func (e Edge) GoalProof() (GoalProof, bool) {
	if e.Rel != EdgeProves {
		return GoalProof{}, false
	}
	return GoalProof{GoalID: e.To, EvidenceID: e.From}, true
}

// ValidateNodeKind rejects unknown node kinds.
func ValidateNodeKind(kind NodeKind) error {
	switch kind {
	case NodeGoal, NodeIntent, NodeFact, NodeFinding, NodeHint:
		return nil
	default:
		return fmt.Errorf("unknown node kind %q", kind)
	}
}

// ValidateEdgeRel rejects unknown edge relations.
func ValidateEdgeRel(rel EdgeRel) error {
	switch rel {
	case EdgeSpawns, EdgeDerivedFrom, EdgeYields, EdgeProves:
		return nil
	default:
		return fmt.Errorf("unknown edge relation %q", rel)
	}
}

// nodeStatesFor returns the states a node kind may occupy.
func nodeStatesFor(kind NodeKind) []NodeState {
	switch kind {
	case NodeGoal:
		return []NodeState{NodeOpen, NodeMet, NodeAbandoned}
	case NodeIntent:
		return []NodeState{NodeOpen, NodeRunning, NodeDone, NodeAbandoned}
	case NodeFact, NodeFinding:
		return []NodeState{NodeCandidate, NodeConfirmed, NodeDismissed}
	case NodeHint:
		return []NodeState{NodeActive, NodeConsumed}
	default:
		return nil
	}
}

// nodeStateAllowed reports whether state is one of kind's legal states.
func nodeStateAllowed(kind NodeKind, state NodeState) bool {
	for _, candidate := range nodeStatesFor(kind) {
		if candidate == state {
			return true
		}
	}
	return false
}

// ValidateNodeTransition checks that a node may move from one state to another
// for its kind. An empty from-state means the node is being created.
func ValidateNodeTransition(kind NodeKind, from, to NodeState) error {
	if err := ValidateNodeKind(kind); err != nil {
		return err
	}
	if !nodeStateAllowed(kind, to) {
		return fmt.Errorf("node kind %q cannot be %q", kind, to)
	}
	if from == "" {
		return nil
	}
	if !nodeStateAllowed(kind, from) {
		return fmt.Errorf("node kind %q cannot be %q", kind, from)
	}
	switch kind {
	case NodeGoal:
		if from == NodeMet || from == NodeAbandoned {
			return fmt.Errorf("goal %q is terminal and cannot become %q", from, to)
		}
	case NodeIntent:
		if from == NodeDone || from == NodeAbandoned {
			return fmt.Errorf("intent %q is terminal and cannot become %q", from, to)
		}
	case NodeFact, NodeFinding:
		if from == NodeDismissed {
			return fmt.Errorf("node %q is dismissed and cannot become %q", from, to)
		}
	case NodeHint:
		if from == NodeConsumed {
			return fmt.Errorf("hint %q is consumed and cannot become %q", from, to)
		}
	}
	return nil
}

// ValidateNode enforces node shape and kind/state pairing.
func ValidateNode(node Node) error {
	if strings.TrimSpace(node.ID) == "" {
		return errors.New("node id is required")
	}
	if strings.TrimSpace(node.RunID) == "" {
		return errors.New("node run_id is required")
	}
	if err := ValidateNodeKind(node.Kind); err != nil {
		return err
	}
	if !nodeStateAllowed(node.Kind, node.State) {
		return fmt.Errorf("node %q kind %q cannot be %q", node.ID, node.Kind, node.State)
	}
	if len(node.Payload) > 0 && !json.Valid(node.Payload) {
		return fmt.Errorf("node %q payload is not valid JSON", node.ID)
	}
	if node.CreatedAt.IsZero() {
		return fmt.Errorf("node %q has no created_at", node.ID)
	}
	return nil
}

// ValidateEdge enforces edge shape.
func ValidateEdge(edge Edge) error {
	if strings.TrimSpace(edge.RunID) == "" {
		return errors.New("edge run_id is required")
	}
	if strings.TrimSpace(edge.From) == "" || strings.TrimSpace(edge.To) == "" {
		return errors.New("edge endpoints are required")
	}
	if edge.From == edge.To {
		return fmt.Errorf("edge %q cannot point at itself", edge.From)
	}
	if err := ValidateEdgeRel(edge.Rel); err != nil {
		return err
	}
	if edge.CreatedAt.IsZero() {
		return errors.New("edge has no created_at")
	}
	return nil
}
