package server

import (
	"context"
	"errors"
	"net/http"
	"sort"

	"github.com/red-copilot/harness/platform/protocol"
)

// PackLister supplies the process-local domain pack catalog exposed by
// GET /v1/packs. Implementations must be safe for concurrent reads.
type PackLister interface {
	ListPacks(context.Context) ([]protocol.PackCatalogEntry, error)
}

// PackListerFunc adapts a function to PackLister.
type PackListerFunc func(context.Context) ([]protocol.PackCatalogEntry, error)

// ListPacks implements PackLister.
func (f PackListerFunc) ListPacks(ctx context.Context) ([]protocol.PackCatalogEntry, error) {
	return f(ctx)
}

// WithPackLister installs the read-only pack catalog source. A server without
// a lister returns an explicit empty catalog rather than inventing pack data.
func WithPackLister(lister PackLister) Option {
	return func(server *Server) error {
		if lister == nil {
			return errors.New("pack lister is nil")
		}
		server.packs = lister
		return nil
	}
}

func (s *Server) handlePacks(w http.ResponseWriter, r *http.Request) {
	entries := make([]protocol.PackCatalogEntry, 0)
	if s.packs != nil {
		loaded, err := s.packs.ListPacks(r.Context())
		if err != nil {
			writeProtocolError(w, err)
			return
		}
		entries = append(entries, loaded...)
	}
	normalized := make([]protocol.PackCatalogEntry, 0, len(entries))
	for _, entry := range entries {
		actions := make([]protocol.PackActionView, 0, len(entry.Actions))
		for _, action := range entry.Actions {
			capabilities := append([]string{}, action.RequiredCapabilities...)
			actions = append(actions, protocol.PackActionView{
				Name: action.Name, RequiredCapabilities: capabilities,
			})
		}
		normalized = append(normalized, protocol.PackCatalogEntry{
			ID: entry.ID, Version: entry.Version, Actions: actions,
		})
	}
	entries = normalized
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].ID != entries[j].ID {
			return entries[i].ID < entries[j].ID
		}
		return entries[i].Version < entries[j].Version
	})
	writeJSON(w, http.StatusOK, protocol.PackCatalog{Packs: entries})
}
