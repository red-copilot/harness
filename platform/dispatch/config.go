package dispatch

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/red-copilot/harness/platform/domain"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

// Worker binds one authenticated worker identity to its execution contract.
// Client must carry worker-role credentials; Admin performs graph mutations and
// cannot claim or conclude leases.
type Worker struct {
	ID           string
	Capabilities []string
	Client       Client
	Worker       workercontract.Worker
}

// Config configures one single-node dispatcher.
type Config struct {
	Admin Client
	// Planner is optional but required when a worker returns intent proposals.
	// It must carry planner-role credentials so proposals are attributed to the
	// planner principal rather than to the admin that mutates the graph.
	Planner      Client
	Packs        *domain.Registry
	Workers      []Worker
	ProjectIDs   []string
	ProjectLimit int

	PollInterval          time.Duration
	LeaseTTL              time.Duration
	HeartbeatInterval     time.Duration
	StagnationWindow      time.Duration
	MaxProjectConcurrency int
	MaxWorkerConcurrency  int
	Limits                workercontract.Limits

	Now          func() time.Time
	NewCommandID func(string) string
	OnError      func(error)
}

func defaultConfig() Config {
	return Config{
		ProjectLimit:          1_000,
		PollInterval:          500 * time.Millisecond,
		LeaseTTL:              30 * time.Second,
		HeartbeatInterval:     5 * time.Second,
		StagnationWindow:      30 * time.Second,
		MaxProjectConcurrency: 4,
		MaxWorkerConcurrency:  1,
		Limits:                workercontract.DefaultLimits(),
		Now:                   time.Now,
	}
}

func (c Config) validate() error {
	if c.Admin == nil {
		return errors.New("dispatcher admin client is required")
	}
	if c.Packs == nil {
		return errors.New("dispatcher domain pack registry is required")
	}
	if c.PollInterval <= 0 {
		return errors.New("dispatcher poll interval must be positive")
	}
	if c.LeaseTTL < time.Second {
		return errors.New("dispatcher lease TTL must be at least one second")
	}
	if c.HeartbeatInterval <= 0 {
		return errors.New("dispatcher heartbeat interval must be positive")
	}
	if c.HeartbeatInterval >= c.LeaseTTL {
		return errors.New("dispatcher heartbeat interval must be shorter than lease TTL")
	}
	if c.StagnationWindow <= 0 {
		return errors.New("dispatcher stagnation window must be positive")
	}
	if c.MaxProjectConcurrency <= 0 {
		return errors.New("dispatcher max project concurrency must be positive")
	}
	if c.MaxWorkerConcurrency <= 0 {
		return errors.New("dispatcher max worker concurrency must be positive")
	}
	if c.ProjectLimit <= 0 {
		return errors.New("dispatcher project limit must be positive")
	}
	if err := c.Limits.Validate(); err != nil {
		return fmt.Errorf("dispatcher limits: %w", err)
	}
	if c.Now == nil {
		return errors.New("dispatcher clock is nil")
	}
	seenWorkers := make(map[string]struct{}, len(c.Workers))
	for i, worker := range c.Workers {
		if strings.TrimSpace(worker.ID) == "" {
			return fmt.Errorf("workers[%d].id is required", i)
		}
		if _, ok := seenWorkers[worker.ID]; ok {
			return fmt.Errorf("worker %q is duplicated", worker.ID)
		}
		seenWorkers[worker.ID] = struct{}{}
		if worker.Client == nil {
			return fmt.Errorf("worker %q has no client", worker.ID)
		}
		if worker.Worker == nil {
			return fmt.Errorf("worker %q has no executor", worker.ID)
		}
		seenCapabilities := make(map[string]struct{}, len(worker.Capabilities))
		for _, capability := range worker.Capabilities {
			if strings.TrimSpace(capability) == "" {
				return fmt.Errorf("worker %q has an empty capability", worker.ID)
			}
			if _, ok := seenCapabilities[capability]; ok {
				return fmt.Errorf("worker %q repeats capability %q", worker.ID, capability)
			}
			seenCapabilities[capability] = struct{}{}
		}
	}
	return nil
}

type commandIDGenerator struct {
	seed    string
	counter atomic.Uint64
}

func (g *commandIDGenerator) Next(prefix string) string {
	if g == nil {
		return ""
	}
	if strings.TrimSpace(prefix) == "" {
		prefix = "dispatch"
	}
	return fmt.Sprintf("%s-%s-%d", prefix, g.seed, g.counter.Add(1))
}
