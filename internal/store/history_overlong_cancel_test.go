package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// A line longer than maxHistoryLine is skipped without holding up a
// cancelled scan until its end.
func TestScanCancellationWithinAnOverlongLine(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	// 8 MiB without a line break: 128 reads, more than the 100 checks
	// after which cancelWindowContext cancels.
	if err := os.WriteFile(h.fileFor(at), bytes.Repeat([]byte{0}, 8<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watched := &cancelWindowContext{Context: ctx, cancel: cancel}
	err := h.Scan(watched, at.Add(-time.Hour), at.Add(time.Hour), func(Record) error { return nil })
	if !errors.Is(err, context.Canceled) || watched.checks > 102 {
		t.Fatalf("err = %v after %d checks", err, watched.checks)
	}
}
