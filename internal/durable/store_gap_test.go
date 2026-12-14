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

// spawnParentAwaitingChild parks a parent on a child that is still queued.
func spawnParentAwaitingChild(t *testing.T, store Store, child SpawnRequest) (parent Task, childTask Task) {
	t.Helper()
	client := NewClient(store)
	parent, parentRun := spawnClaimed(t, store, SpawnRequest{Queue: "parents", Name: "parent", UserID: contractUser})
	child.UserID, child.ParentTaskID = contractUser, parent.ID
	childTask = mustSpawn(t, store, child)
	parentCtx := WithTaskContext(t.Context(), TaskContext{Task: parent, Run: parentRun, Store: store, Client: client})
	_, err := AwaitChild(parentCtx, childTask.ID)
	require.ErrorIs(t, err, ErrSuspended)
	require.NoError(t, store.MarkTaskWaiting(t.Context(), parent.ID, parentRun.ID))
	return parent, childTask
}

// D02B: a final failure is a terminal transition without a terminal event.
func TestStoreKnownGapFinalFailureHasNoEvent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "fatal", UserID: contractUser})
		require.NoError(t, store.FailTask(t.Context(), task.ID, run.ID, []byte(`{"error":"boom"}`), "boom", time.Time{}))

		require.Equal(t, TaskStatusFailed, mustGetTask(t, store, contractUser, task.ID).Status)
		assert.Empty(t, taskEvents(t, store, contractUser, task.ID), "gap: nothing tells a reader of the log that the task failed")
	})
}

// D02B: SQLite commits a completion and appends its event afterwards. If the
// append fails, or the process dies in between, the task is completed for good
// and the event is never written.
func TestSQLiteStoreKnownGapCompletionCommitsBeforeItsEvent(t *testing.T) {
	t.Parallel()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx := t.Context()
	task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
	_, err := db.ExecContext(ctx, `
CREATE TRIGGER fail_completion_event BEFORE INSERT ON durable_events
WHEN NEW.name = 'task_completed'
BEGIN SELECT RAISE(ABORT, 'injected: event not published'); END`)
	require.NoError(t, err)

	err = store.CompleteTask(ctx, task.ID, run.ID, []byte(`{"answer":42}`))

	require.ErrorContains(t, err, "injected")
	assert.Equal(t, TaskStatusCompleted, mustGetTask(t, store, contractUser, task.ID).Status, "gap: the caller saw an error, yet the completion is committed")
	assert.Empty(t, taskEvents(t, store, contractUser, task.ID), "gap: and its event is lost")
}

// D02B: completing a child does not wake its parent. The worker does that in a
// second call, so a crash between the two leaves the parent parked.
func TestStoreKnownGapCompletionDoesNotWakeTheParent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
		_, childRun := claimDefault(t, store, "worker")

		require.NoError(t, store.CompleteTask(t.Context(), child.ID, childRun.ID, []byte(`{}`)))

		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status, "gap: the parent waits for a second call that may never come")
	})
}

// D02B: the worker wakes parents after a completion only. A child that fails
// for good leaves its parent parked.
func TestWorkerKnownGapFailedChildStrandsItsParent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parent, _ := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child", RetryPolicy: RetryPolicy{MaxAttempts: 1}})
		registry := NewRegistry()
		registry.Register(DefaultQueue, "child", func(context.Context, map[string]any) (map[string]any, error) {
			return nil, errors.New("boom")
		})
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{WorkerID: "worker", Lease: time.Minute})

		require.NoError(t, worker.RunOnce(ctx))

		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status, "gap: nobody tells the parent that its child failed")
	})
}

// finishChildBeforeWait finishes a child at the moment its parent registers the
// wait for it, the window between AwaitChild's look at the child and its
// CreateWait.
type finishChildBeforeWait struct {
	Store
	finish func()
}

func (s finishChildBeforeWait) CreateWait(ctx context.Context, wait Wait) (Wait, error) {
	s.finish()
	return s.Store.CreateWait(ctx, wait)
}

// D02B: a child that finishes after its parent looked at it and before the
// parent registered its wait is never noticed.
func TestStoreKnownGapChildFinishingBeforeTheWaitStrandsItsParent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parent, parentRun := spawnClaimed(t, store, SpawnRequest{Queue: "parents", Name: "parent", UserID: contractUser})
		child, childRun := spawnClaimed(t, store, SpawnRequest{Name: "child", UserID: contractUser, ParentTaskID: parent.ID})
		racing := finishChildBeforeWait{Store: store, finish: func() {
			require.NoError(t, store.CompleteTask(ctx, child.ID, childRun.ID, []byte(`{}`)))
			require.NoError(t, store.WakeChildWaits(ctx, child.ID))
		}}
		parentCtx := WithTaskContext(ctx, TaskContext{Task: parent, Run: parentRun, Store: racing, Client: NewClient(store)})

		_, err := AwaitChild(parentCtx, child.ID)
		require.ErrorIs(t, err, ErrSuspended)
		require.NoError(t, store.MarkTaskWaiting(ctx, parent.ID, parentRun.ID))

		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status, "gap: the parent waits for a child that already finished")
	})
}

// D02C: only CompleteTask checks which attempt is writing. Every other worker
// write of an attempt that lost its task to another worker is still applied.
func TestStoreKnownGapStaleAttemptWritesAfterReclaim(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		write func(ctx context.Context, store Store, stale TaskContext) error
		check func(t *testing.T, store Store, task Task)
	}{
		{
			name: "final failure",
			write: func(ctx context.Context, store Store, stale TaskContext) error {
				return store.FailTask(ctx, stale.Task.ID, stale.Run.ID, []byte(`{"error":"old"}`), "old", time.Time{})
			},
			check: func(t *testing.T, store Store, task Task) {
				assert.Equal(t, TaskStatusFailed, mustGetTask(t, store, contractUser, task.ID).Status, "gap: the stale attempt failed the task under its new owner")
			},
		},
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

// D02C: a failure reported for a cancelled task replaces the cancellation, and
// with attempts left even makes the task runnable again.
func TestStoreKnownGapFailureOverwritesCancellation(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		require.NoError(t, store.CancelTask(ctx, contractUser, task.ID))

		require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{"error":"late"}`), "late", time.Now()))

		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, task.ID).Status, "gap: the cancelled task will run again")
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
