package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/red-copilot/harness/core"
)

func logRecordForTest() core.LogRecord {
	return core.LogRecord{RunID: "run-ro", Stream: "stdout", Time: time.Unix(1_700_000_000, 0).UTC(), Text: "hello"}
}

func TestOpenReadOnlyReadsAndRejectsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.db")
	writer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.AppendLog(context.Background(), logRecordForTest()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	reader, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	logs, err := reader.ListLogs(context.Background(), "run-ro", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("logs = %d, want 1", len(logs))
	}
	if _, err := reader.AppendLog(context.Background(), logRecordForTest()); err == nil {
		t.Fatal("write through a read-only handle should fail")
	}
}

func TestOpenReadOnlyRejectsMissingDatabase(t *testing.T) {
	if _, err := OpenReadOnly(filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("opening a missing database read-only should fail")
	}
}
