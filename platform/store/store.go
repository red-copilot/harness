// Package store defines the transport-neutral persistence contract used by the
// v6 platform server and its adapters.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

// Principal is the authenticated deployment identity supplied by the HTTP
// layer. Storage enforces the same role checks defensively so no direct caller
// can bypass the server's role boundary.
type Principal struct {
	Actor string        `json:"actor"`
	Role  protocol.Role `json:"role"`
}

// Validate checks the authenticated identity.
func (p Principal) Validate() error {
	if strings.TrimSpace(p.Actor) == "" {
		return errors.New("principal actor is required")
	}
	if !p.Role.Valid() {
		return fmt.Errorf("unknown principal role %q", p.Role)
	}
	return nil
}

type principalContextKey struct{}

// WithPrincipal attaches an authenticated identity to a command context.
func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

// PrincipalFromContext returns the authenticated identity, if present.
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	return principal, ok
}

// GoalRule is the pure graph predicate evaluated before projects.complete.
// N2 supplies a permissive implementation; concrete packs can reject citations
// without gaining a write path.
type GoalRule interface {
	Accept(domain.Projection, []domain.Fact) error
}

// GoalRuleFunc adapts a function to GoalRule.
type GoalRuleFunc func(domain.Projection, []domain.Fact) error

// Accept implements GoalRule.
func (f GoalRuleFunc) Accept(projection domain.Projection, facts []domain.Fact) error {
	return f(projection, facts)
}

// PackResolver validates that a Project's immutable PackRef is known to the
// process before any Project event or projection row is written. A nil resolver
// preserves the store's embedding/testing behavior and performs only PackRef
// shape validation.
type PackResolver interface {
	ResolvePack(domain.PackRef) error
}

// IntentPolicy validates a direction against the Project's fixed domain pack.
// The single writer calls it inside the command transaction so pack rules cannot
// be bypassed by a client that talks to the store directly instead of the
// dispatcher.
type IntentPolicy interface {
	CheckIntent(domain.PackRef, domain.Intent) error
	// CheckConclusion applies the pack's evidence policy to worker-submitted
	// Facts. It runs inside the conclude transaction so a worker talking to the
	// store directly cannot skip it.
	CheckConclusion(domain.PackRef, []domain.Fact) error
}

// PackResolverFunc adapts a function to PackResolver.
type PackResolverFunc func(domain.PackRef) error

// ResolvePack implements PackResolver.
func (f PackResolverFunc) ResolvePack(ref domain.PackRef) error {
	return f(ref)
}

// Store is the complete N2 persistence surface. Journal mutation is only
// exposed through Execute and internal recovery/reaping operations; callers
// cannot append arbitrary events or update projection rows.
type Store interface {
	Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error)
	Projection(context.Context, string) (domain.Projection, error)
	Events(context.Context, string, uint64) ([]domain.Event, error)
	Event(context.Context, string, uint64) (domain.Event, error)
	ListProjects(context.Context, int) ([]domain.Project, error)
	Verify(context.Context, string) error
	Reap(context.Context, string, string) (int, error)
	Recover(context.Context, string) (int, error)
	Close() error
}

// Backend is the minimum shared conformance surface.
type Backend interface {
	Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error)
	Projection(context.Context, string) (domain.Projection, error)
	Events(context.Context, string, uint64) ([]domain.Event, error)
	Verify(context.Context, string) error
}

// DefaultGoalRule accepts any existing cited Fact set. Referential validation
// is performed by the store before this rule runs.
var DefaultGoalRule GoalRule = GoalRuleFunc(func(domain.Projection, []domain.Fact) error { return nil })

// Clock supplies server-authoritative time.
type Clock func() time.Time
