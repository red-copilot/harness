package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/red-copilot/harness/internal/lease"
)

func TestRecoveryGuardExcludesSecondProcess(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "harness.db")
	release, err := recoveryGuard(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// While one holder owns the lock, every further acquisition is refused.
	if _, err := recoveryGuard(dbPath); err == nil {
		t.Fatal("second acquisition while lock is held accepted")
	} else if !errors.Is(err, lease.ErrHeld) || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v, want a held-lease refusal naming the lock", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	// A released lock can be re-acquired.
	release, err = recoveryGuard(dbPath)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryGuardUsesDatabaseLockPath(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "harness.db")
	release, err := recoveryGuard(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if handle, err := lease.Acquire(dbPath + ".lock"); err == nil {
		_ = handle.Release()
		t.Fatal("the database lock path was not the one held by the guard")
	} else if !errors.Is(err, lease.ErrHeld) {
		t.Fatalf("probe err = %v, want lease held", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	handle, err := lease.Acquire(dbPath + ".lock")
	if err != nil {
		t.Fatalf("re-acquire after guard release: %v", err)
	}
	if err := handle.Release(); err != nil {
		t.Fatal(err)
	}
}
