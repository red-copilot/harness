package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

type claimedJob struct {
	worker Worker
	intent core.Intent
	task   workercontract.Task
	pack   domain.DomainPack
}

func (d *Dispatcher) dispatchOpen(ctx context.Context, projection core.Projection, pack domain.DomainPack) error {
	claimed := claimedByWorker(projection)
	if totalClaimed := countClaimed(projection); totalClaimed >= d.config.MaxProjectConcurrency {
		return nil
	}
	events, err := d.config.Admin.Events(ctx, projection.Project.ID, 0)
	if err != nil {
		return fmt.Errorf("read events for claim ordering: %w", err)
	}
	created := intentCreationOrder(events)
	open := make([]core.Intent, 0)
	for _, intent := range projection.Intents {
		if intent.State == core.IntentOpen {
			open = append(open, intent)
		}
	}
	sort.Slice(open, func(i, j int) bool {
		if open[i].Priority != open[j].Priority {
			return open[i].Priority > open[j].Priority
		}
		left, right := created[open[i].ID], created[open[j].ID]
		if left == right {
			return open[i].ID < open[j].ID
		}
		return left < right
	})

	jobs := make([]claimedJob, 0)
	projectLoad := countClaimed(projection)
	for _, intent := range open {
		if projectLoad >= d.config.MaxProjectConcurrency {
			break
		}
		action, ok := domain.FindAction(pack, intent.Action)
		if !ok {
			continue
		}
		worker, ok := d.selectWorker(action, claimed)
		if !ok {
			continue
		}
		prompt, err := pack.RenderPrompt(intent.Action, domain.PromptContext{
			Project: projection.Project,
			Intent:  intent,
			Facts:   sortedFacts(projection),
			Intents: sortedIntents(projection),
			Hints:   sortedHints(projection),
		})
		if err != nil {
			return fmt.Errorf("render prompt for intent %s: %w", intent.ID, err)
		}
		if policy := pack.RedactionPolicy(); policy != nil {
			prompt = policy.Redact(prompt)
		}
		claimID := d.nextCommandID("claim")
		request := claimEnvelope(claimID, projection.Project.ID, intent.ID, worker.ID, leaseTTLSeconds(d.config.LeaseTTL))
		if _, err := worker.Client.Execute(ctx, request); err != nil {
			if isCode(err, protocol.ErrorConflict) || isCode(err, protocol.ErrorStaleFence) || isCode(err, protocol.ErrorNotFound) {
				continue
			}
			return fmt.Errorf("claim intent %s with worker %s: %w", intent.ID, worker.ID, err)
		}
		claimedProjection, err := worker.Client.Projection(ctx, projection.Project.ID)
		if err != nil {
			return fmt.Errorf("reload claimed intent %s: %w", intent.ID, err)
		}
		claimedIntent, ok := claimedProjection.Intents[intent.ID]
		if !ok || claimedIntent.State != core.IntentClaimed || claimedIntent.ClaimedBy != worker.ID {
			return fmt.Errorf("claimed intent %s is not projected for worker %s", intent.ID, worker.ID)
		}
		projection = claimedProjection
		task := workercontract.Task{
			SchemaVersion: workercontract.SchemaVersion,
			TaskID:        fmt.Sprintf("%s:%d", claimedIntent.ID, claimedIntent.Fence),
			ProjectID:     claimedProjection.Project.ID,
			IntentID:      claimedIntent.ID,
			PackID:        claimedProjection.Project.Pack.ID,
			PackVersion:   claimedProjection.Project.Pack.Version,
			Action:        claimedIntent.Action,
			Prompt:        prompt,
			Payload:       intentPayload(claimedIntent),
			Limits:        d.config.Limits,
		}
		if err := task.Validate(); err != nil {
			_ = d.release(context.WithoutCancel(ctx), worker, claimedIntent, core.IntentReleased, "dispatcher rejected task envelope: "+err.Error())
			return fmt.Errorf("build task for intent %s: %w", intent.ID, err)
		}
		jobs = append(jobs, claimedJob{worker: worker, intent: claimedIntent, task: task, pack: pack})
		projectLoad++
		claimed[worker.ID]++
	}
	if len(jobs) == 0 {
		return nil
	}
	var wait sync.WaitGroup
	errs := make([]error, len(jobs))
	for i := range jobs {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			errs[index] = d.executeJob(ctx, jobs[index])
		}(i)
	}
	wait.Wait()
	return errors.Join(errs...)
}

func (d *Dispatcher) selectWorker(action domain.Action, loads map[string]int) (Worker, bool) {
	candidates := make([]Worker, 0)
	for _, worker := range d.config.Workers {
		if loads[worker.ID] >= d.config.MaxWorkerConcurrency {
			continue
		}
		if hasCapabilities(worker.Capabilities, action.RequiredCapabilities) {
			candidates = append(candidates, worker)
		}
	}
	if len(candidates) == 0 {
		return Worker{}, false
	}
	sort.Slice(candidates, func(i, j int) bool {
		if loads[candidates[i].ID] == loads[candidates[j].ID] {
			return candidates[i].ID < candidates[j].ID
		}
		return loads[candidates[i].ID] < loads[candidates[j].ID]
	})
	return candidates[0], true
}

func (d *Dispatcher) executeJob(ctx context.Context, job claimedJob) error {
	timeout := time.Duration(job.task.Limits.TimeoutSeconds) * time.Second
	workerCtx, cancelWorker := context.WithTimeout(ctx, timeout)
	defer cancelWorker()

	heartbeatResult := make(chan error, 1)
	heartbeatStop := make(chan struct{})
	go d.heartbeatLoop(workerCtx, job, heartbeatResult, heartbeatStop, cancelWorker)

	result, executeErr := job.worker.Worker.Execute(workerCtx, job.task)
	close(heartbeatStop)
	heartbeatErr := <-heartbeatResult
	cancelWorker()

	if heartbeatErr != nil {
		if isCode(heartbeatErr, protocol.ErrorStaleFence) {
			return nil
		}
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, core.IntentOpen, "heartbeat failed: "+heartbeatErr.Error())
		return fmt.Errorf("heartbeat intent %s: %w", job.intent.ID, heartbeatErr)
	}
	if executeErr != nil {
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, core.IntentOpen, "worker execution failed: "+executeErr.Error())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}
	if err := result.ValidateFor(job.task); err != nil {
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, core.IntentReleased, "worker result rejected: "+err.Error())
		return fmt.Errorf("validate result for intent %s: %w", job.intent.ID, err)
	}
	if result.Error != nil {
		target := core.IntentReleased
		if result.Error.Retryable {
			target = core.IntentOpen
		}
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, target, result.Error.Message)
		return nil
	}
	if err := validateResultEvidence(job.pack, result); err != nil {
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, core.IntentReleased, "worker evidence rejected: "+err.Error())
		return fmt.Errorf("validate evidence for intent %s: %w", job.intent.ID, err)
	}
	facts := resultFacts(job.pack, result)
	if len(facts) == 0 {
		_ = d.release(context.WithoutCancel(ctx), job.worker, job.intent, core.IntentReleased, "worker produced no conclusion facts")
		return errors.New("worker result produced no conclusion facts")
	}
	reason := strings.TrimSpace(result.Reason)
	if reason == "" {
		reason = "worker completed " + job.intent.Action
	}
	request := concludeEnvelope(d.nextCommandID("conclude"), job.intent.ProjectID, job.intent, facts, reason)
	if _, err := job.worker.Client.Execute(ctx, request); err != nil {
		if isCode(err, protocol.ErrorStaleFence) {
			return nil
		}
		return fmt.Errorf("conclude intent %s: %w", job.intent.ID, err)
	}
	return nil
}

func (d *Dispatcher) heartbeatLoop(ctx context.Context, job claimedJob, result chan<- error, stop <-chan struct{}, cancel context.CancelFunc) {
	ticker := time.NewTicker(d.config.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			result <- nil
			return
		case <-ctx.Done():
			if ctx.Err() != context.DeadlineExceeded {
				result <- nil
			} else {
				result <- ctx.Err()
			}
			return
		case <-ticker.C:
			request := heartbeatEnvelope(d.nextCommandID("heartbeat"), job.intent, leaseTTLSeconds(d.config.LeaseTTL))
			if _, err := job.worker.Client.Execute(ctx, request); err != nil {
				cancel()
				result <- err
				return
			}
		}
	}
}

func (d *Dispatcher) release(ctx context.Context, worker Worker, intent core.Intent, target core.IntentState, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "dispatcher released claim"
	}
	releaseCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request := releaseEnvelope(d.nextCommandID("release"), intent, target, reason)
	_, err := worker.Client.Execute(releaseCtx, request)
	if isCode(err, protocol.ErrorStaleFence) {
		return nil
	}
	return err
}

func validateResultEvidence(pack domain.DomainPack, result workercontract.Result) error {
	if pack == nil {
		return errors.New("dispatcher pack is nil")
	}
	policy := pack.EvidencePolicy()
	if policy == nil {
		return nil
	}
	for i, fact := range result.ConclusionFacts {
		if err := policy.Validate(fact.Kind, fact.EvidenceRefs); err != nil {
			return fmt.Errorf("conclusion_facts[%d]: %w", i, err)
		}
	}
	if result.GoalCandidate != nil {
		if err := policy.Validate(workercontract.GoalCandidateFactKind, result.GoalCandidate.EvidenceRefs); err != nil {
			return fmt.Errorf("goal_candidate: %w", err)
		}
	}
	return nil
}

func resultFacts(pack domain.DomainPack, result workercontract.Result) []protocol.FactProposal {
	facts := make([]protocol.FactProposal, 0, len(result.ConclusionFacts)+1)
	redact := func(value string) string {
		if pack == nil {
			return value
		}
		if policy := pack.RedactionPolicy(); policy != nil {
			return policy.Redact(value)
		}
		return value
	}
	for _, fact := range result.ConclusionFacts {
		refs := make([]string, len(fact.EvidenceRefs))
		for i, ref := range fact.EvidenceRefs {
			refs[i] = redact(ref)
		}
		facts = append(facts, protocol.FactProposal{
			Kind:         fact.Kind,
			Description:  redact(fact.Description),
			Payload:      append([]byte(nil), fact.Payload...),
			EvidenceRefs: refs,
		})
	}
	if result.GoalCandidate != nil {
		refs := make([]string, len(result.GoalCandidate.EvidenceRefs))
		for i, ref := range result.GoalCandidate.EvidenceRefs {
			refs[i] = redact(ref)
		}
		facts = append(facts, protocol.FactProposal{
			Kind:         workercontract.GoalCandidateFactKind,
			Description:  redact(result.GoalCandidate.Description),
			Payload:      append([]byte(nil), result.GoalCandidate.Payload...),
			EvidenceRefs: refs,
		})
	}
	return facts
}

func claimEnvelope(commandID, projectID, intentID, workerID string, ttlSeconds int) protocol.CommandEnvelope {
	request := protocol.IntentClaimRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID,
		WorkerID:        workerID,
		TTLSeconds:      ttlSeconds,
	}
	return commandEnvelope(protocol.CommandIntentClaim, commandID, projectID, request)
}

func heartbeatEnvelope(commandID string, intent core.Intent, ttlSeconds int) protocol.CommandEnvelope {
	request := protocol.IntentHeartbeatRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intent.ID,
		WorkerID:        intent.ClaimedBy,
		LeaseToken:      intent.LeaseToken,
		Fence:           intent.Fence,
		TTLSeconds:      ttlSeconds,
	}
	return commandEnvelope(protocol.CommandIntentHeartbeat, commandID, intent.ProjectID, request)
}

func concludeEnvelope(commandID, projectID string, intent core.Intent, facts []protocol.FactProposal, reason string) protocol.CommandEnvelope {
	request := protocol.IntentConcludeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intent.ID,
		WorkerID:        intent.ClaimedBy,
		LeaseToken:      intent.LeaseToken,
		Fence:           intent.Fence,
		Facts:           facts,
		Reason:          reason,
	}
	return commandEnvelope(protocol.CommandIntentConclude, commandID, projectID, request)
}

func releaseEnvelope(commandID string, intent core.Intent, target core.IntentState, reason string) protocol.CommandEnvelope {
	request := protocol.IntentReleaseRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intent.ID,
		WorkerID:        intent.ClaimedBy,
		LeaseToken:      intent.LeaseToken,
		Fence:           intent.Fence,
		Target:          target,
		Reason:          reason,
	}
	return commandEnvelope(protocol.CommandIntentRelease, commandID, intent.ProjectID, request)
}

func leaseTTLSeconds(ttl time.Duration) int {
	seconds := int(ttl / time.Second)
	if time.Duration(seconds)*time.Second < ttl {
		seconds++
	}
	if seconds < 1 {
		return 1
	}
	return seconds
}

func intentPayload(intent core.Intent) []byte {
	if intent.Payload == nil {
		return nil
	}
	return intent.Payload.Bytes()
}

func claimedByWorker(projection core.Projection) map[string]int {
	loads := make(map[string]int)
	for _, intent := range projection.Intents {
		if intent.State == core.IntentClaimed && intent.ClaimedBy != "" {
			loads[intent.ClaimedBy]++
		}
	}
	return loads
}

func countClaimed(projection core.Projection) int {
	count := 0
	for _, intent := range projection.Intents {
		if intent.State == core.IntentClaimed {
			count++
		}
	}
	return count
}

func hasCapabilities(have, required []string) bool {
	set := make(map[string]struct{}, len(have))
	for _, capability := range have {
		set[capability] = struct{}{}
	}
	for _, capability := range required {
		if _, ok := set[capability]; !ok {
			return false
		}
	}
	return true
}

func intentCreationOrder(events []core.Event) map[string]uint64 {
	order := make(map[string]uint64)
	for _, event := range events {
		if event.Type != core.EventIntentCreated {
			continue
		}
		var payload core.IntentCreatedPayload
		if err := jsonUnmarshal(event.Payload, &payload); err == nil {
			order[payload.Intent.ID] = event.Seq
		}
	}
	return order
}

func jsonUnmarshal(data []byte, value any) error {
	return json.Unmarshal(data, value)
}
