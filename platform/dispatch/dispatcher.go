package dispatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

// Dispatcher owns one polling scheduler process. Run is the long-lived entry
// point; RunOnce is exported for embedding and deterministic tests.
type Dispatcher struct {
	config  Config
	ids     *commandIDGenerator
	running atomic.Bool

	windows map[string]stagnationWindow
}

type stagnationWindow struct {
	revision uint64
	since    time.Time
}

// New constructs a dispatcher with defaults applied.
func New(config Config) (*Dispatcher, error) {
	defaults := defaultConfig()
	if config.ProjectLimit == 0 {
		config.ProjectLimit = defaults.ProjectLimit
	}
	if config.PollInterval == 0 {
		config.PollInterval = defaults.PollInterval
	}
	if config.LeaseTTL == 0 {
		config.LeaseTTL = defaults.LeaseTTL
	}
	if config.HeartbeatInterval == 0 {
		config.HeartbeatInterval = defaults.HeartbeatInterval
	}
	if config.StagnationWindow == 0 {
		config.StagnationWindow = defaults.StagnationWindow
	}
	if config.MaxProjectConcurrency == 0 {
		config.MaxProjectConcurrency = defaults.MaxProjectConcurrency
	}
	if config.MaxWorkerConcurrency == 0 {
		config.MaxWorkerConcurrency = defaults.MaxWorkerConcurrency
	}
	if config.Limits == (workercontract.Limits{}) {
		config.Limits = defaults.Limits
	}
	if config.Now == nil {
		config.Now = defaults.Now
	}
	if err := config.validate(); err != nil {
		return nil, err
	}
	seed := make([]byte, 8)
	if _, err := rand.Read(seed); err != nil {
		return nil, fmt.Errorf("create dispatcher command id seed: %w", err)
	}
	generator := &commandIDGenerator{seed: hex.EncodeToString(seed)}
	return &Dispatcher{
		config:  config,
		ids:     generator,
		windows: make(map[string]stagnationWindow),
	}, nil
}

// Run polls for new information and schedules work until ctx is done. Runtime
// scheduling errors are reported through Config.OnError and do not stop the
// loop; context cancellation is a clean shutdown.
func (d *Dispatcher) Run(ctx context.Context) error {
	if d == nil {
		return errors.New("dispatcher is nil")
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		if err := d.RunOnce(ctx); err != nil && ctx.Err() == nil {
			d.reportError(err)
		}
		timer.Reset(d.config.PollInterval)
	}
}

// RunOnce performs one complete scheduling pass and waits for all workers it
// launched in that pass.
func (d *Dispatcher) RunOnce(ctx context.Context) error {
	if d == nil {
		return errors.New("dispatcher is nil")
	}
	if !d.running.CompareAndSwap(false, true) {
		return errors.New("dispatcher is already running")
	}
	defer d.running.Store(false)

	projectIDs, err := d.projectIDs(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, projectID := range projectIDs {
		if err := d.scheduleProject(ctx, projectID); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", projectID, err))
		}
	}
	return errors.Join(errs...)
}

func (d *Dispatcher) projectIDs(ctx context.Context) ([]string, error) {
	if len(d.config.ProjectIDs) > 0 {
		ids := append([]string(nil), d.config.ProjectIDs...)
		sort.Strings(ids)
		return ids, nil
	}
	lister, ok := d.config.Admin.(ProjectLister)
	if !ok {
		return nil, errors.New("admin client cannot list projects and no project ids are configured")
	}
	projects, err := lister.ListProjects(ctx, d.config.ProjectLimit)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	ids := make([]string, 0, len(projects))
	for _, project := range projects {
		ids = append(ids, project.ID)
	}
	sort.Strings(ids)
	return ids, nil
}

func (d *Dispatcher) scheduleProject(ctx context.Context, projectID string) error {
	projection, err := d.config.Admin.Projection(ctx, projectID)
	if err != nil {
		return fmt.Errorf("load projection: %w", err)
	}
	if !projection.HasProject || projection.Project.Status != core.ProjectActive {
		return nil
	}
	if hasExpiredClaim(projection, d.now()) {
		projection, err = d.reap(ctx, projectID)
		if err != nil {
			return err
		}
	}
	pack, err := d.config.Packs.Resolve(projection.Project.Pack)
	if err != nil {
		return err
	}
	if policy := pack.TargetPolicy(); policy != nil {
		if err := policy.Validate(projection.Project.Target); err != nil {
			return fmt.Errorf("target policy rejected project target: %w", err)
		}
	}
	if projection, err = d.ensureBootstrap(ctx, projection, pack); err != nil {
		return err
	}
	if projection, err = d.ensureReason(ctx, projection, pack); err != nil {
		return err
	}
	if projection, err = d.maybeStagnate(ctx, projection, pack); err != nil {
		return err
	}
	return d.dispatchOpen(ctx, projection, pack)
}

func (d *Dispatcher) reap(ctx context.Context, projectID string) (core.Projection, error) {
	request := protocolIntentReap(d.nextCommandID("reap"), projectID, "expired worker lease")
	result, err := d.config.Admin.Execute(ctx, request)
	if err != nil {
		if isCode(err, protocol.ErrorStaleRevision) {
			return d.config.Admin.Projection(ctx, projectID)
		}
		return core.Projection{}, fmt.Errorf("reap expired claims: %w", err)
	}
	_ = result
	return d.config.Admin.Projection(ctx, projectID)
}

func (d *Dispatcher) ensureBootstrap(ctx context.Context, projection core.Projection, pack domain.DomainPack) (core.Projection, error) {
	for _, intent := range projection.Intents {
		if intent.Kind == core.IntentBootstrap {
			return projection, nil
		}
	}
	if !emptyGraph(projection) {
		return projection, nil
	}
	action, ok := domain.FindAction(pack, domain.ActionBootstrap)
	if !ok {
		return projection, errors.New("domain pack does not declare the bootstrap action")
	}
	_ = action
	from := []string{projection.Project.OriginFactID, projection.Project.GoalFactID}
	request := protocolIntentCreate(
		d.nextCommandID("bootstrap"),
		projection.Project.ID,
		from,
		core.IntentBootstrap,
		domain.ActionBootstrap,
		nil,
	)
	request = withExpectedRevision(request, projection.HeadSeq)
	if _, err := d.config.Admin.Execute(ctx, request); err != nil {
		if isCode(err, protocol.ErrorStaleRevision) {
			return d.config.Admin.Projection(ctx, projection.Project.ID)
		}
		return projection, fmt.Errorf("create bootstrap intent: %w", err)
	}
	return d.config.Admin.Projection(ctx, projection.Project.ID)
}

func (d *Dispatcher) ensureReason(ctx context.Context, projection core.Projection, pack domain.DomainPack) (core.Projection, error) {
	for _, intent := range projection.Intents {
		if intent.State == core.IntentOpen || intent.State == core.IntentClaimed {
			if intent.Kind == core.IntentReason {
				return projection, nil
			}
			if intent.Kind == core.IntentBootstrap {
				return projection, nil
			}
		}
	}
	events, err := d.config.Admin.Events(ctx, projection.Project.ID, 0)
	if err != nil {
		return projection, fmt.Errorf("read events for reason scheduling: %w", err)
	}
	latestInfo, latestReason, err := reasonTrigger(events)
	if err != nil {
		return projection, err
	}
	if latestInfo <= latestReason {
		return projection, nil
	}
	if _, ok := domain.FindAction(pack, domain.ActionReason); !ok {
		return projection, errors.New("domain pack does not declare the reason action")
	}
	from := planningSources(projection)
	request := protocolIntentCreate(
		d.nextCommandID("reason"),
		projection.Project.ID,
		from,
		core.IntentReason,
		domain.ActionReason,
		nil,
	)
	request = withExpectedRevision(request, projection.HeadSeq)
	if _, err := d.config.Admin.Execute(ctx, request); err != nil {
		if isCode(err, protocol.ErrorStaleRevision) {
			return d.config.Admin.Projection(ctx, projection.Project.ID)
		}
		return projection, fmt.Errorf("create reason intent: %w", err)
	}
	return d.config.Admin.Projection(ctx, projection.Project.ID)
}

func (d *Dispatcher) maybeStagnate(ctx context.Context, projection core.Projection, pack domain.DomainPack) (core.Projection, error) {
	if hasOpenOrClaimed(projection) {
		delete(d.windows, projection.Project.ID)
		return projection, nil
	}
	now := d.now()
	window, ok := d.windows[projection.Project.ID]
	if !ok || window.revision != projection.HeadSeq {
		d.windows[projection.Project.ID] = stagnationWindow{revision: projection.HeadSeq, since: now}
		return projection, nil
	}
	if now.Sub(window.since) < d.config.StagnationWindow {
		return projection, nil
	}
	if _, ok := domain.FindAction(pack, domain.ActionReason); !ok {
		return projection, errors.New("domain pack does not declare the reason action")
	}
	request := protocolProjectStagnate(
		d.nextCommandID("stagnate"),
		projection.Project.ID,
		planningSources(projection),
		domain.ActionReason,
		"no graph revision change within the stagnation window and no open work",
	)
	request = withExpectedRevision(request, projection.HeadSeq)
	if _, err := d.config.Admin.Execute(ctx, request); err != nil {
		if isCode(err, protocol.ErrorStaleRevision) {
			delete(d.windows, projection.Project.ID)
			return d.config.Admin.Projection(ctx, projection.Project.ID)
		}
		return projection, fmt.Errorf("record stagnation: %w", err)
	}
	delete(d.windows, projection.Project.ID)
	return d.config.Admin.Projection(ctx, projection.Project.ID)
}

func (d *Dispatcher) now() time.Time {
	return d.config.Now().UTC().Round(0)
}

func (d *Dispatcher) nextCommandID(prefix string) string {
	if d.config.NewCommandID != nil {
		return d.config.NewCommandID(prefix)
	}
	return d.ids.Next(prefix)
}

func (d *Dispatcher) reportError(err error) {
	if err == nil {
		return
	}
	if d.config.OnError != nil {
		d.config.OnError(err)
	}
}

func emptyGraph(projection core.Projection) bool {
	if len(projection.Intents) != 0 {
		return false
	}
	if len(projection.Facts) != 2 {
		return false
	}
	_, hasOrigin := projection.Facts[projection.Project.OriginFactID]
	_, hasGoal := projection.Facts[projection.Project.GoalFactID]
	return hasOrigin && hasGoal
}

func hasOpenOrClaimed(projection core.Projection) bool {
	for _, intent := range projection.Intents {
		if intent.State == core.IntentOpen || intent.State == core.IntentClaimed {
			return true
		}
	}
	return false
}

func hasExpiredClaim(projection core.Projection, now time.Time) bool {
	for _, intent := range projection.Intents {
		if intent.State == core.IntentClaimed && intent.ExpiresAt != nil && !intent.ExpiresAt.After(now) {
			return true
		}
	}
	return false
}

// planningSources picks the Fact ids a server-authored planning Intent may cite.
// It keeps origin and goal, then fills with the newest authoritative facts up to
// the source cap: a refuted or self-reported fact must never become a premise, and
// the source set must fit the prompt budget without silent truncation.
func planningSources(projection core.Projection) []string {
	sources := make([]string, 0, core.MaxIntentSources)
	sources = append(sources, projection.Project.OriginFactID, projection.Project.GoalFactID)
	used := map[string]struct{}{projection.Project.OriginFactID: {}, projection.Project.GoalFactID: {}}
	rest := make([]core.Fact, 0, len(projection.Facts))
	for _, fact := range projection.Facts {
		if _, ok := used[fact.ID]; ok {
			continue
		}
		switch fact.Kind {
		case core.FactNegative, core.FactGoalCandidate, core.FactPlan:
			// A plan records a decision, not an observed premise; a refuted or
			// self-reported fact is equally non-authoritative. None may anchor
			// a new direction.
			continue
		}
		rest = append(rest, fact)
	}
	sort.Slice(rest, func(i, j int) bool {
		if !rest[i].CreatedAt.Equal(rest[j].CreatedAt) {
			return rest[i].CreatedAt.After(rest[j].CreatedAt)
		}
		return rest[i].ID < rest[j].ID
	})
	for _, fact := range rest {
		if len(sources) >= core.MaxIntentSources {
			break
		}
		sources = append(sources, fact.ID)
	}
	return sources
}

func sortedFacts(projection core.Projection) []core.Fact {
	ids := projection.FactIDs()
	facts := make([]core.Fact, 0, len(ids))
	for _, id := range ids {
		facts = append(facts, projection.Facts[id])
	}
	return facts
}

func sortedIntents(projection core.Projection) []core.Intent {
	ids := projection.IntentIDs()
	intents := make([]core.Intent, 0, len(ids))
	for _, id := range ids {
		intents = append(intents, projection.Intents[id])
	}
	return intents
}

func sortedHints(projection core.Projection) []core.Hint {
	ids := projection.HintIDs()
	hints := make([]core.Hint, 0, len(ids))
	for _, id := range ids {
		hints = append(hints, projection.Hints[id])
	}
	return hints
}
