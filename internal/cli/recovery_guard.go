package cli

import (
	"errors"
	"fmt"

	"github.com/red-copilot/harness/internal/lease"
)

// recoveryGuard returns a guard that holds an exclusive, cross-platform lease
// next to the database for the lifetime of the returned release function.
// Marking interrupted runs is refused while another live process holds the
// lease, so a second CLI process cannot clobber a live runner's runs. The lease
// is released by the OS if the holder crashes, so no heartbeat is needed.
func recoveryGuard(dbPath string) (func() error, error) {
	lockPath := dbPath + ".lock"
	handle, err := lease.Acquire(lockPath)
	if err != nil {
		if errors.Is(err, lease.ErrHeld) {
			return nil, fmt.Errorf("another harness process holds %s; refusing to touch its runs: %w", lockPath, err)
		}
		return nil, fmt.Errorf("acquire lock %s: %w", lockPath, err)
	}
	return handle.Release, nil
}
