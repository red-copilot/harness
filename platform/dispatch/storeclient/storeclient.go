// Package storeclient adapts the transport-neutral v6 command surface to the
// dispatcher Client interface. It is the in-process store-backed client used by
// tests and embedding; production deployment may substitute an HTTP/SSE client.
package storeclient

import (
	"context"
	"errors"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

// Backend is the store/server command-read surface required by Client.
type Backend interface {
	Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error)
	Projection(context.Context, string) (core.Projection, error)
	Events(context.Context, string, uint64) ([]core.Event, error)
}

// Client binds one authenticated principal to a store/server backend.
type Client struct {
	backend   Backend
	principal platformstore.Principal
}

// New constructs a client bound to principal. Role separation is preserved by
// the backend: lease commands require RoleWorker and stagnation requires
// RoleAdmin.
func New(backend Backend, principal platformstore.Principal) (*Client, error) {
	if backend == nil {
		return nil, errors.New("store client backend is nil")
	}
	if err := principal.Validate(); err != nil {
		return nil, err
	}
	return &Client{backend: backend, principal: principal}, nil
}

// Execute attaches the bound principal and executes one command.
func (c *Client) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	if c == nil || c.backend == nil {
		return protocol.WriteResult{}, protocol.Error{Code: protocol.ErrorInternal, Message: "store client is not open"}
	}
	return c.backend.Execute(platformstore.WithPrincipal(ctx, c.principal), envelope)
}

// Projection reads the online Project projection.
func (c *Client) Projection(ctx context.Context, projectID string) (core.Projection, error) {
	if c == nil || c.backend == nil {
		return core.Projection{}, protocol.Error{Code: protocol.ErrorInternal, Message: "store client is not open"}
	}
	return c.backend.Projection(ctx, projectID)
}

// Events reads Project events after a sequence.
func (c *Client) Events(ctx context.Context, projectID string, after uint64) ([]core.Event, error) {
	if c == nil || c.backend == nil {
		return nil, protocol.Error{Code: protocol.ErrorInternal, Message: "store client is not open"}
	}
	return c.backend.Events(ctx, projectID, after)
}

// ListProjects exposes the optional Project discovery extension used when a
// dispatcher is not configured with explicit Project IDs.
func (c *Client) ListProjects(ctx context.Context, limit int) ([]core.Project, error) {
	if c == nil || c.backend == nil {
		return nil, protocol.Error{Code: protocol.ErrorInternal, Message: "store client is not open"}
	}
	lister, ok := c.backend.(interface {
		ListProjects(context.Context, int) ([]core.Project, error)
	})
	if !ok {
		return nil, errors.New("store client backend does not list projects")
	}
	return lister.ListProjects(ctx, limit)
}
