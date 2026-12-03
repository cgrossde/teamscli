package filelock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLock_ContendedUntilReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "x.lock")

	unlock, err := Lock(context.Background(), path, nil)
	if err != nil {
		t.Fatalf("first Lock: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	waits := 0
	if _, err := Lock(ctx, path, func() { waits++ }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended Lock: got %v, want context.DeadlineExceeded", err)
	}
	if waits != 1 {
		t.Errorf("onWait called %d times, want 1", waits)
	}

	unlock()
	unlock2, err := Lock(context.Background(), path, func() { t.Error("onWait called for a free lock") })
	if err != nil {
		t.Fatalf("Lock after release: %v", err)
	}
	unlock2()
}
