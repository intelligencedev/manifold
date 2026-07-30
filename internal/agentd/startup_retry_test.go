package agentd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRetryStartupCheck(t *testing.T) {
	t.Parallel()

	t.Run("succeeds after a transient failure", func(t *testing.T) {
		t.Parallel()
		attempts := 0
		err := retryStartupCheck(context.Background(), "embedding", 3, 0, func(context.Context) error {
			attempts++
			if attempts < 3 {
				return errors.New("not ready")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("retryStartupCheck() error = %v", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("returns the final failure after exhausting attempts", func(t *testing.T) {
		t.Parallel()
		attempts := 0
		err := retryStartupCheck(context.Background(), "reranker", 3, 0, func(context.Context) error {
			attempts++
			return errors.New("unavailable")
		})
		if err == nil || !strings.Contains(err.Error(), "after 3 attempts") {
			t.Fatalf("retryStartupCheck() error = %v, want exhausted-attempts error", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("stops waiting when the context is cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		attempts := 0
		err := retryStartupCheck(ctx, "embedding", 3, time.Hour, func(context.Context) error {
			attempts++
			cancel()
			return errors.New("unavailable")
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("retryStartupCheck() error = %v, want context cancellation", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})
}
