package dispatch

import (
	"context"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
)

// Client is the protocol surface required by the dispatcher. Implementations
// may be backed by the in-process store or by HTTP/SSE.
type Client interface {
	Execute(context.Context, protocol.CommandEnvelope) (protocol.WriteResult, error)
	Projection(context.Context, string) (core.Projection, error)
	Events(context.Context, string, uint64) ([]core.Event, error)
}

// ProjectLister is an optional Client extension used to discover Projects. A
// dispatcher without a lister must be configured with explicit ProjectIDs.
type ProjectLister interface {
	ListProjects(context.Context, int) ([]core.Project, error)
}
