package engine

import (
	"fmt"
	"strings"
)

type defaultReasonStrategy struct{}

// DefaultReasonStrategy returns the protocol-compliant Reason strategy.
func DefaultReasonStrategy() ReasonStrategy { return defaultReasonStrategy{} }

func (defaultReasonStrategy) Prompt(req ReasonRequest) (string, error) {
	return reasonPrompt(req), nil
}

func (defaultReasonStrategy) Parse(req ReasonRequest, turn TurnResult) (ReasonReport, error) {
	var report ReasonReport
	if err := decodeReport(turn.Report, &report); err != nil {
		return ReasonReport{}, fmt.Errorf("parse reason report: %w", err)
	}
	// The board revision is the kernel's own fact, not a model judgement. The
	// report is parsed against the exact request it answers, so its revision is
	// authoritative: a model that omits it, echoes an example value or
	// misremembers it must not have a correct plan rejected as stale.
	report.BoardRevision = req.BoardRevision
	if err := ValidateReasonReport(report, req.CanCreateIntent, req.FreeSlots); err != nil {
		return ReasonReport{}, err
	}
	return report, nil
}

func reasonPrompt(req ReasonRequest) string {
	var out strings.Builder
	out.WriteString("You are the Reason task for an authorized security run.\n")
	out.WriteString("Read the Claim/Intent graph and choose the next exploration Intent.\n")
	fmt.Fprintf(&out, "Objective: %s\nTarget: id=%s addresses=%s\n", req.Task.Objective, req.Target.TargetID, strings.Join(req.Target.Addresses, ","))
	fmt.Fprintf(&out, "Board revision: %d\n", req.BoardRevision)
	if req.FreeSlots <= 0 || !req.CanCreateIntent {
		out.WriteString("No Executor slot is free. Do not create an Intent.\n")
	} else {
		fmt.Fprintf(&out, "%d Executor slot(s) are free. Propose at most %d independent Intents this round.\n", req.FreeSlots, req.FreeSlots)
	}
	if req.Progress.Total > 0 {
		fmt.Fprintf(&out, "Authoritative progress: %d/%d\n", req.Progress.Progress, req.Progress.Total)
	}
	if len(req.Goals) > 0 {
		out.WriteString("Goals:\n")
		for _, goal := range req.Goals {
			fmt.Fprintf(&out, "- id=%s state=%s\n", goal.ID, goal.State)
		}
	}
	out.WriteString("Findings and facts (evidence node ids):\n")
	for _, claim := range req.Claims {
		if claim.Kind == ClaimFinding || claim.Kind == ClaimOrigin {
			fmt.Fprintf(&out, "- id=%s kind=%s description=%s\n", claim.ID, claim.Kind, truncateUTF8(claim.Description, 512))
		}
	}
	out.WriteString("Claims:\n")
	for _, claim := range req.Claims {
		fmt.Fprintf(&out, "- id=%s kind=%s description=%s\n", claim.ID, claim.Kind, truncateUTF8(claim.Description, 1024))
	}
	out.WriteString("Open or claimed Intents:\n")
	for _, intent := range req.Intents {
		fmt.Fprintf(&out, "- id=%s state=%s executor=%s description=%s\n", intent.ID, intent.State, intent.ExecutorID, truncateUTF8(intent.Description, 512))
	}
	// `from` is a claim lineage reference, not a work reference. Intents were
	// listed immediately above the claims, so models cited an intent id there and
	// the report was rejected for naming a source claim that does not exist.
	out.WriteString("Note: \"from\" lists claim ids only (see the claim list above). An Intent id is not a claim id and cannot be used as a source.\n")
	if graph := renderGraphContext(req.Nodes, req.Edges); graph != "" {
		out.WriteByte('\n')
		out.WriteString(graph)
		out.WriteByte('\n')
	}
	out.WriteString(reportProtocolInstruction)
	// board_revision is the board's identity, not a model judgement. Older
	// examples hard-coded 1 and a smaller model copied it verbatim, so every
	// round was rejected as a stale revision and the Run never planned.
	fmt.Fprintf(&out, "Echo \"board_revision\":%d exactly; it identifies the board you were shown.\n", req.BoardRevision)
	// The schema is described, not demonstrated with sample prose. A concrete
	// sample direction was copied verbatim by smaller models as the Intent text,
	// so every Intent read "<the example wording>" instead of a real action.
	out.WriteString(`Return exactly one JSON object and nothing else, with this shape:
  {"board_revision":<echoed above>,"intents":[{"from":["<a claim id from the list above>"],"description":"<the exact concrete action to take>"}]}
To mark an achieved goal, return proofs instead of intents:
  {"board_revision":<echoed above>,"proofs":[{"goal_id":"<goal id>","evidence_id":"<claim id that proves it>","reason":"<why it proves the goal>"}]}
To ask for external verification without proving, return a goal_candidate:
  {"board_revision":<echoed above>,"goal_candidate":{"from":["<claim id>"],"description":"<why the evidence may satisfy the goal>"}}
Write your own description in every field; the bracketed text above is a placeholder, never literal content.
Prove goals one at a time with "proofs"; when the last open goal is proven the Run closes. Non-quantitative goals may be proven directly from a finding; quantitative goals must be checked against measured evidence first and never proven early.
Prefer independent directions that can run in parallel; do not repeat an existing open Intent. Never propose more Intents than the free-slot count above.`)
	// A quiet round needs a shape of its own. Without one, a planner told "no
	// slot is free, do not create an Intent" had no compliant output that meant
	// "nothing to do", so it reached for goal_candidate -- which means "the goal
	// is achieved, verify it" -- and closed a Run that still had attempts in
	// flight. On the bench that ended a challenge with zero claims archived.
	out.WriteString(`

When there is genuinely nothing to do this round -- every slot is busy, or the evidence already answers everything you can act on -- return exactly {"board_revision":<echoed above>}. That is a quiet round, not a failed one: waiting is correct while attempts run, and work resumes when their findings arrive.
Only use goal_candidate when your evidence would satisfy the objective and you want it verified. Never use it to mean "I am out of ideas" or "I am waiting".`)
	return out.String()
}
