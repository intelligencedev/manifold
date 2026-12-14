package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eachLocalStore runs fn against every store the desktop app can select, so a
// contract cannot hold for one of them only.
func eachLocalStore(t *testing.T, fn func(t *testing.T, store Store)) {
	t.Helper()
	eachReopenableStore(t, func(t *testing.T, store Store, _ func() Store) { fn(t, store) })
}

// eachReopenableStore is eachLocalStore for tests that also check what a
// restart keeps. reopen closes the SQLite database and opens the same file
// again; the memory store has no second process to hand its state to, so its
// reopen returns the same store.
func eachReopenableStore(t *testing.T, fn func(t *testing.T, store Store, reopen func() Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		t.Parallel()
		store := NewMemoryStore()
		fn(t, store, func() Store { return store })
	})
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "durable.db")
		store, db := newSQLiteDurableStore(t, path)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		fn(t, store, func() Store {
			require.NoError(t, db.Close())
			store, db = newSQLiteDurableStore(t, path)
			return store
		})
	})
}

// eachConcurrentStore adds a SQLite store with several connections, so that
// concurrent clients meet SQLite's own locking and not only the single
// connection the app opens by default.
func eachConcurrentStore(t *testing.T, fn func(t *testing.T, store Store)) {
	t.Helper()
	eachLocalStore(t, fn)
	t.Run("sqlite-pool", func(t *testing.T) {
		t.Parallel()
		store, db := newSQLiteDurableStoreWithConns(t, filepath.Join(t.TempDir(), "durable.db"), 8)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		fn(t, store)
	})
}

// eachLocalStoreInBubble runs fn for every store inside a synctest bubble.
// There time only moves when the test sleeps, which is how these tests let a
// lease run out without waiting for it.
func eachLocalStoreInBubble(t *testing.T, fn func(t *testing.T, store Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) { fn(t, NewMemoryStore()) })
	})
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "durable.db")
		synctest.Test(t, func(t *testing.T) {
			store, db := newSQLiteDurableStore(t, path)
			// The bubble must not end with the database's goroutines alive.
			defer func() { require.NoError(t, db.Close()) }()
			fn(t, store)
		})
	})
}

// claimDefault claims the only runnable task on the default queue.
func claimDefault(t *testing.T, store Store, workerID string) (Task, Run) {
	t.Helper()
	task, run, ok, err := store.ClaimNext(t.Context(), []string{DefaultQueue}, workerID, time.Minute)
	require.NoError(t, err)
	require.True(t, ok, "expected a runnable task for %s", workerID)
	return task, run
}

// reclaimAfterSuspension moves the lease into the past, as a laptop sleeping
// past it would, and has a second worker claim the task.
func reclaimAfterSuspension(t *testing.T, store Store, taskID, runID, workerID, nextWorkerID string) (Task, Run) {
	t.Helper()
	require.NoError(t, store.Heartbeat(t.Context(), taskID, runID, workerID, time.Now().Add(-time.Minute)))
	task, run := claimDefault(t, store, nextWorkerID)
	require.Equal(t, taskID, task.ID)
	require.NotEqual(t, runID, run.ID)
	return task, run
}

func TestCompleteTaskRejectsReclaimedAttempt(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		_, _, err := store.SpawnTask(ctx, SpawnRequest{Name: "probe", UserID: 7})
		require.NoError(t, err)
		task, first := claimDefault(t, store, "a")
		_, second := reclaimAfterSuspension(t, store, task.ID, first.ID, "a", "b")

		require.ErrorIs(t, store.CompleteTask(ctx, task.ID, first.ID, []byte(`{"source":"old"}`)), ErrStaleRun)

		events, status, found, err := store.ListTaskEvents(ctx, 7, task.ID, 0)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, TaskStatusRunning, status)
		assert.Empty(t, events, "a rejected completion must not publish an event")
		current, _, err := store.GetTask(ctx, 7, task.ID)
		require.NoError(t, err)
		assert.Empty(t, current.Result)
		assert.Nil(t, current.CompletedAt)

		require.NoError(t, store.CompleteTask(ctx, task.ID, second.ID, []byte(`{"source":"new"}`)))
		require.ErrorIs(t, store.CompleteTask(ctx, task.ID, second.ID, []byte(`{"source":"again"}`)), ErrStaleRun)
		current, _, err = store.GetTask(ctx, 7, task.ID)
		require.NoError(t, err)
		assert.Equal(t, TaskStatusCompleted, current.Status)
		assert.JSONEq(t, `{"source":"new"}`, string(current.Result))
	})
}

func TestCompleteTaskRejectsInvalidOwnership(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		prepare func(t *testing.T, store Store, task Task, run Run) (taskID, runID string)
		want    error
	}{
		{
			name: "unknown task",
			prepare: func(_ *testing.T, _ Store, _ Task, run Run) (string, string) {
				return "missing", run.ID
			},
			want: ErrTaskNotFound,
		},
		{
			name: "unknown run",
			prepare: func(_ *testing.T, _ Store, task Task, _ Run) (string, string) {
				return task.ID, "missing"
			},
			want: ErrStaleRun,
		},
		{
			name: "run of another task",
			prepare: func(t *testing.T, store Store, task Task, _ Run) (string, string) {
				_, _, err := store.SpawnTask(t.Context(), SpawnRequest{Name: "other", UserID: 7})
				require.NoError(t, err)
				_, other := claimDefault(t, store, "b")
				return task.ID, other.ID
			},
			want: ErrStaleRun,
		},
		{
			name: "parked task",
			prepare: func(t *testing.T, store Store, task Task, run Run) (string, string) {
				require.NoError(t, store.MarkTaskWaiting(t.Context(), task.ID, run.ID))
				return task.ID, run.ID
			},
			want: ErrStaleRun,
		},
		{
			name: "cancelled task",
			prepare: func(t *testing.T, store Store, task Task, run Run) (string, string) {
				require.NoError(t, store.CancelTask(t.Context(), 7, task.ID))
				return task.ID, run.ID
			},
			want: ErrCancelled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			eachLocalStore(t, func(t *testing.T, store Store) {
				_, _, err := store.SpawnTask(t.Context(), SpawnRequest{Name: "probe", UserID: 7})
				require.NoError(t, err)
				task, run := claimDefault(t, store, "a")
				taskID, runID := tt.prepare(t, store, task, run)
				before, _, err := store.GetTask(t.Context(), 7, task.ID)
				require.NoError(t, err)

				require.ErrorIs(t, store.CompleteTask(t.Context(), taskID, runID, []byte(`{"late":true}`)), tt.want)

				after, _, err := store.GetTask(t.Context(), 7, task.ID)
				require.NoError(t, err)
				assert.Equal(t, before, after, "a rejected completion must leave the task unchanged")
			})
		})
	}
}

// A worker that slept past its lease must neither publish its old result nor
// wake the parent that is waiting for the task.
func TestWorkerStaleCompletionDoesNotWakeParent(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})

		var previous, successor Run
		registry := NewRegistry()
		registry.Register(DefaultQueue, "child", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			tc, _ := FromContext(ctx)
			previous = tc.Run
			_, successor = reclaimAfterSuspension(t, store, tc.Task.ID, tc.Run.ID, "a", "b")
			return map[string]any{"source": "old"}, nil
		})
		stale := NewWorker(store, NewClient(store), registry, WorkerOptions{WorkerID: "a", Lease: time.Minute})
		require.ErrorIs(t, stale.RunOnce(ctx), ErrStaleRun)

		// A process restart cannot reinstate the old writer or lose the wait.
		store = reopen()
		require.ErrorIs(t, store.CompleteTask(ctx, child.ID, previous.ID, nil), ErrStaleRun)
		require.Empty(t, taskEvents(t, store, contractUser, child.ID))
		require.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
		result := []byte(`{"source":"new"}`)
		require.NoError(t, store.CompleteTask(ctx, child.ID, successor.ID, result))

		store = reopen()
		require.ErrorIs(t, store.CompleteTask(ctx, child.ID, successor.ID, result), ErrStaleRun)
		require.JSONEq(t, string(result), string(mustGetTask(t, store, contractUser, child.ID).Result))
		require.Equal(t, []string{"task_completed"}, eventNames(taskEvents(t, store, contractUser, child.ID)))
		woken, _ := claimQueue(t, store, "parents", "parent-worker")
		require.Equal(t, parent.ID, woken.ID)
		_, _, found, err := store.ClaimNext(ctx, []string{"parents"}, "duplicate", time.Minute)
		require.NoError(t, err)
		require.False(t, found, "one completion must wake the parent only once")
	})
}

func TestConcurrentCompletionsAcceptOnlyCurrentAttempt(t *testing.T) {
	t.Parallel()
	const attempts = 8
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		_, _, err := store.SpawnTask(ctx, SpawnRequest{Name: "probe", UserID: 7})
		require.NoError(t, err)
		task, run := claimDefault(t, store, "worker-0")
		runs := []Run{run}
		for i := 1; i < attempts; i++ {
			_, run = reclaimAfterSuspension(t, store, task.ID, run.ID, run.WorkerID, fmt.Sprintf("worker-%d", i))
			runs = append(runs, run)
		}

		errs := make([]error, attempts)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, run := range runs {
			wg.Go(func() {
				<-start
				result, _ := json.Marshal(map[string]int{"attempt": i})
				errs[i] = store.CompleteTask(ctx, task.ID, run.ID, result)
			})
		}
		close(start)
		wg.Wait()

		for i, err := range errs[:attempts-1] {
			require.ErrorIs(t, err, ErrStaleRun, "attempt %d", i)
		}
		require.NoError(t, errs[attempts-1])
		done, _, err := store.GetTask(ctx, 7, task.ID)
		require.NoError(t, err)
		assert.JSONEq(t, fmt.Sprintf(`{"attempt":%d}`, attempts-1), string(done.Result))
	})
}
