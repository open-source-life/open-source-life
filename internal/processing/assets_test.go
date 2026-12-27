package processing

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBlockedWorkerIsKilledAfterCancellation(t *testing.T) {
	p := &Process{Directory: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := p.Command(ctx, "/bin/sh", []string{"-c", "trap '' TERM; exec sleep 60"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation = %v", err)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("worker outlived service shutdown grace period")
	}
}
