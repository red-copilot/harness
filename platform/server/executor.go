package server

import (
	"context"
	"errors"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

// Executor is the transport-neutral server command surface. The HTTP server and
// the shared conformance suite execute through the same methods.
type Executor struct {
	store platformstore.Store
}

// NewExecutor creates a command executor over a real persistence store.
func NewExecutor(store platformstore.Store) (*Executor, error) {
	if store == nil {
		return nil, errors.New("server store is nil")
	}
	return &Executor{store: store}, nil
}

// Execute delegates to the single-writer store after the HTTP/auth layer has
// attached the authenticated principal to the context.
func (e *Executor) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	if e == nil || e.store == nil {
		return protocol.WriteResult{}, protocol.Error{Code: protocol.ErrorInternal, Message: "server is not open"}
	}
	return e.store.Execute(ctx, envelope)
}

// Projection returns the online project projection.
func (e *Executor) Projection(ctx context.Context, projectID string) (domain.Projection, error) {
	return e.store.Projection(ctx, projectID)
}

// Events returns project journal events after a sequence.
func (e *Executor) Events(ctx context.Context, projectID string, after uint64) ([]domain.Event, error) {
	return e.store.Events(ctx, projectID, after)
}

// Event returns one project event.
func (e *Executor) Event(ctx context.Context, projectID string, seq uint64) (domain.Event, error) {
	return e.store.Event(ctx, projectID, seq)
}

// ListProjects lists project projections.
func (e *Executor) ListProjects(ctx context.Context, limit int) ([]domain.Project, error) {
	return e.store.ListProjects(ctx, limit)
}

// Verify checks the journal chain and online projection.
func (e *Executor) Verify(ctx context.Context, projectID string) error {
	return e.store.Verify(ctx, projectID)
}

// Reap requeues expired claims for one Project.
func (e *Executor) Reap(ctx context.Context, projectID, reason string) (int, error) {
	return e.store.Reap(ctx, projectID, reason)
}

// Recover requeues claims left behind by a previous server process.
func (e *Executor) Recover(ctx context.Context, reason string) (int, error) {
	return e.store.Recover(ctx, reason)
}

// Close closes the underlying store.
func (e *Executor) Close() error {
	if e == nil || e.store == nil {
		return nil
	}
	return e.store.Close()
}

var _ platformstore.Backend = (*Executor)(nil)
