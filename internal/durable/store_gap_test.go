package durable

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file pin defects that the memory store and SQLite share,
// so that the task which closes one has to change its test in the same commit.
// README.md lists them with the task that owns each. A test here asserts the
// wrong behavior on purpose and says so in its last assertion.

// D02C: remaining writes after a reclaim.
func TestStoreKnownGapStaleAttemptWritesAfterReclaim(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		write func(ctx context.Context, store Store, stale TaskContext) error
		check func(t *testing.T, store Store, task Task)
	}{
		{
			name: "suspension",
			write: func(ctx context.Context, store Store, stale TaskContext) error {
				return store.MarkTaskWaiting(ctx, stale.Task.ID, stale.Run.ID)
			},
			check: func(t *testing.T, store Store, task Task) {
				assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, task.ID).Status, "gap: the stale attempt parked the task under its new owner")
			},
		},
		{
			name: "renewal",
			write: func(ctx context.Context, _ Store, stale TaskContext) error {
				return Heartbeat(WithTaskContext(ctx, stale), time.Minute)
			},
			check: func(*testing.T, Store, Task) {},
		},
		{
			name: "event",
			write: func(ctx context.Context, _ Store, stale TaskContext) error {
				_, err := RecordEventOnce(WithTaskContext(ctx, stale), "key", "progress", map[string]any{"from": "old"})
				return err
			},
			check: func(t *testing.T, store Store, task Task) {
				assert.Len(t, taskEvents(t, store, contractUser, task.ID), 1, "gap: the stale attempt wrote into the log of the new one")
			},
		},
		{
			name: "checkpoint",
			write: func(ctx context.Context, _ Store, stale TaskContext) error {
				_, err := Step(WithTaskContext(ctx, stale), "step", func(context.Context) (string, error) { return "old", nil })
				return err
			},
			check: func(t *testing.T, store Store, task Task) {
				raw, found, err := store.GetCheckpoint(t.Context(), task.ID, "step")
				require.NoError(t, err)
				require.True(t, found, "gap: the stale attempt decided the step for the new one")
				assert.JSONEq(t, `"old"`, string(raw))
			},
		},
		{
			name: "wait",
			write: func(ctx context.Context, _ Store, stale TaskContext) error {
				_, err := AwaitEvent[map[string]any](WithTaskContext(ctx, stale), "answer", 0)
				if errors.Is(err, ErrSuspended) {
					return nil
				}
				return err
			},
			check: func(t *testing.T, store Store, task Task) {
				assert.Equal(t, "waiting", mustGetWait(t, store, waitID(task.ID, WaitKindEvent, "answer")).Status, "gap: the stale attempt registered a wait")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
				mustSpawn(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
				task, first := claimDefault(t, store, "a")
				time.Sleep(2 * time.Minute)
				reclaimed, second := claimDefault(t, store, "b")
				require.Equal(t, task.ID, reclaimed.ID)
				require.NotEqual(t, first.ID, second.ID)

				err := tt.write(t.Context(), store, TaskContext{Task: task, Run: first, Store: store, Client: NewClient(store)})

				require.NoError(t, err, "gap: the stale write is accepted")
				tt.check(t, store, task)
			})
		})
	}
}

// D02C: an attempt whose lease ran out can still renew it as long as nobody
// claimed the task in between, and so comes back to life.
func TestStoreKnownGapRenewalRevivesAnExpiredLease(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		mustSpawn(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		task, run := claimDefault(t, store, "a")
		time.Sleep(2 * time.Minute)

		require.NoError(t, store.Heartbeat(ctx, task.ID, run.ID, "a", time.Now().Add(time.Minute)), "gap: a renewal a minute too late is accepted")

		_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Minute)
		require.NoError(t, err)
		assert.False(t, ok, "gap: the expired attempt owns the task again")
	})
}

// D02C: the worker never renews a lease. Work that outlasts it is handed to a
// second claimant while the first handler is still running.
func TestWorkerKnownGapLongWorkOutlivesItsLease(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		mustSpawn(t, store, SpawnRequest{Name: "long", UserID: contractUser})
		registry := NewRegistry()
		registry.Register(DefaultQueue, "long", func(context.Context, map[string]any) (map[string]any, error) {
			time.Sleep(3 * time.Minute)
			return map[string]any{"ok": true}, nil
		})
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{WorkerID: "a", Lease: time.Minute, PollInterval: time.Second})
		result := make(chan error, 1)
		go func() { result <- worker.RunOnce(ctx) }()

		time.Sleep(2 * time.Minute)
		_, _, reclaimed, err := store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Hour)
		require.NoError(t, err)

		assert.True(t, reclaimed, "gap: a second worker runs the task next to the first")
		require.ErrorIs(t, <-result, ErrStaleRun)
	})
}
