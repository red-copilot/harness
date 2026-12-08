package kernel

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/red-copilot/harness/core"
)

// checkObjective asks the verifier how much of the objective is done. It runs
// when the graph has proven a goal and every attempt has settled.
//
// Returns done=true when the Run should end (complete, unjudgeable, refused, or
// out of rounds) and done=false when the verdict was partial and the planner
// should keep working.
func (r *activeRun) checkObjective() (bool, error) {
	if r.spec.Verifier == nil {
		// No verifier means the graph is the only authority; keep the old path.
		r.objective.complete = true
		return true, nil
	}
	if r.objective.rounds >= defaultMaxPartialRounds {
		r.objective.complete = true
		return true, nil
	}
	board := r.writer.boardSnapshot()
	if r.objective.checked && board.Revision <= r.objective.sinceRev {
		// Nothing new since the last partial verdict. Keep the Run open so the
		// planner can propose the next step, but do not re-submit the same
		// evidence to the arena.
		r.goalCandidate = false
		return false, nil
	}
	ok, verdict, _, err := r.runOptionalVerifier()
	if err != nil {
		return true, err
	}
	if verdict == nil || !ok || !verdict.Success {
		r.objective.complete = true
		return true, nil
	}
	accepted, total, complete := verdictProgress(verdict)
	r.objective.accepted, r.objective.total = accepted, total
	if complete {
		r.objective.complete = true
		r.cachedVerdict = verdict
		return true, nil
	}
	r.objective.checked = true
	r.objective.rounds++
	r.objective.sinceRev = board.Revision
	r.goalCandidate = false
	if _, err := r.writer.append(r.ctx, r.now(), entry{core.RecordObjectivePartial, core.ObjectivePartialRecord{
		Accepted: accepted, Total: total, Rounds: r.objective.rounds, At: r.now(),
	}}); err != nil {
		return true, err
	}
	return false, nil
}

// objectiveProgress reads "accepted/total" from the verdict. A partial verdict
// without a progress string is treated as one of two: the Run continues, but
// the report never claims a number the verifier did not give.
func objectiveProgress(verdict *core.Verdict) (int, int) {
	progress := strings.TrimSpace(verdict.Progress)
	if progress != "" {
		if left, right, found := strings.Cut(progress, "/"); found {
			accepted, leftErr := strconv.Atoi(strings.TrimSpace(left))
			total, rightErr := strconv.Atoi(strings.TrimSpace(right))
			if leftErr == nil && rightErr == nil && total > 0 {
				return accepted, total
			}
		}
	}
	return 1, 2
}

// verdictProgress reads the accepted/total counts and decides whether the
// objective is complete. A verdict without a total is complete: the verifier
// already said so, and the fallback count never overrides that.
func verdictProgress(verdict *core.Verdict) (accepted, total int, complete bool) {
	accepted, total = objectiveProgress(verdict)
	complete = verdict.Complete == nil || *verdict.Complete || total == 0 || accepted >= total
	return accepted, total, complete
}

func (r *activeRun) objectiveStatus() *core.ObjectiveStatus {
	if !r.objective.checked && !r.objective.complete {
		return nil
	}
	accepted, total := r.objective.accepted, r.objective.total
	if total == 0 {
		if r.objective.complete {
			return &core.ObjectiveStatus{Accepted: 1, Total: 1, Complete: true}
		}
		return nil
	}
	return &core.ObjectiveStatus{Accepted: accepted, Total: total, Complete: r.objective.complete}
}

// judgeOnTimeout gives the verifier one last look after the wall clock expired.
// It reports judged=false when there is nothing to judge, so the caller keeps
// the plain timeout outcome.
func (r *activeRun) judgeOnTimeout() (core.Outcome, *core.Verdict, string, bool) {
	if r.spec.Verifier == nil || r.cachedVerdict != nil {
		return core.OutcomeTimedOut, nil, "", false
	}
	board := r.writer.boardSnapshot()
	if len(board.Artifacts) == 0 {
		return core.OutcomeTimedOut, nil, "", false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), r.runner.finalizeWait)
	defer cancel()
	ok, verdict, _, err := r.runOptionalVerifierCtx(ctx)
	if err != nil || verdict == nil || !ok || !verdict.Success {
		return core.OutcomeTimedOut, nil, "", false
	}
	r.cachedVerdict = verdict
	accepted, total, complete := verdictProgress(verdict)
	r.objective.accepted, r.objective.total = accepted, total
	if complete {
		r.objective.complete = true
		return core.OutcomeSucceeded, verdict, "", true
	}
	r.objective.checked = true
	return core.OutcomeFailed, verdict,
		fmt.Sprintf("partial %d/%d: run wall time exceeded", accepted, total), true
}
