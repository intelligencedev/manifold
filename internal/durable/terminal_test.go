package durable

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestStoreFinalFailurePublishesOnce(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "fatal", UserID: contractUser})
		require.NoError(t, store.FailTask(t.Context(), task.ID, run.ID, []byte(`{"error":"boom"}`), "boom", time.Time{}))

		require.Equal(t, TaskStatusFailed, mustGetTask(t, store, contractUser, task.ID).Status)
		require.ErrorIs(t, store.FailTask(t.Context(), task.ID, run.ID, nil, "duplicate", time.Time{}), ErrStaleRun)
		events := taskEvents(t, store, contractUser, task.ID)
		require.Equal(t, []string{"task_failed"}, eventNames(events))
		assert.Equal(t, map[string]any{"status": "failed"}, events[0].Payload)
	})
}

func TestStoreCompletionWakesTheParent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
		_, childRun := claimDefault(t, store, "worker")

		require.NoError(t, store.CompleteTask(t.Context(), child.ID, childRun.ID, []byte(`{}`)))

		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
	})
}

func TestWorkerFailedChildWakesItsParent(t *testing.T) {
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

		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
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

func TestStoreChildFinishingBeforeTheWaitWakesItsParent(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parent, parentRun := spawnClaimed(t, store, SpawnRequest{Queue: "parents", Name: "parent", UserID: contractUser})
		child, childRun := spawnClaimed(t, store, SpawnRequest{Name: "child", UserID: contractUser, ParentTaskID: parent.ID})
		racing := finishChildBeforeWait{Store: store, finish: func() {
			require.NoError(t, store.CompleteTask(ctx, child.ID, childRun.ID, []byte(`{}`)))
		}}
		parentCtx := WithTaskContext(ctx, TaskContext{Task: parent, Run: parentRun, Store: racing, Client: NewClient(store)})

		_, err := AwaitChild(parentCtx, child.ID)
		require.ErrorIs(t, err, ErrSuspended)
		require.NoError(t, store.MarkTaskWaiting(ctx, parent.ID, parentRun.ID))

		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
	})
}

func TestStoreWakeOfARunningTask(t *testing.T) {
	t.Parallel()
	wakeAt := time.Now().UTC().Add(-time.Minute)
	tests := []struct {
		name string
		wait Wait
		wake func(ctx context.Context, store Store) error
	}{
		{
			name: "event",
			wait: Wait{Kind: WaitKindEvent, EventName: "go"},
			wake: func(ctx context.Context, store Store) error {
				_, err := store.EmitEvent(ctx, contractUser, DefaultQueue, "go", nil)
				return err
			},
		},
		{
			name: "timer",
			wait: Wait{Kind: WaitKindTimer, WakeAt: &wakeAt},
			wake: func(ctx context.Context, store Store) error {
				_, err := store.FireDueTimers(ctx, time.Now(), 10)
				return err
			},
		},
		{
			name: "child",
			wait: Wait{Kind: WaitKindChild, ChildTaskID: "child"},
			wake: func(ctx context.Context, store Store) error { return store.WakeChildWaits(ctx, "child") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			eachLocalStore(t, func(t *testing.T, store Store) {
				ctx := t.Context()
				task, run := spawnClaimed(t, store, SpawnRequest{Name: "waiter", UserID: contractUser})
				wait := tt.wait
				wait.ID, wait.TaskID, wait.RunID = "wait-1", task.ID, run.ID
				_, err := store.CreateWait(ctx, wait)
				require.NoError(t, err)

				require.NoError(t, tt.wake(ctx, store))

				assert.Equal(t, "fired", mustGetWait(t, store, "wait-1").Status)
				assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)
				_, _, claimedAgain, err := store.ClaimNext(ctx, []string{DefaultQueue}, "second", time.Minute)
				require.NoError(t, err)
				assert.False(t, claimedAgain, "a wake cannot supersede a live attempt")
				require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID))
				assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, task.ID).Status)
			})
		})
	}
}

func TestStoreTerminalEvents(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		completed, run := spawnClaimed(t, store, SpawnRequest{Queue: "completed", Name: "job", UserID: contractUser})
		require.NoError(t, store.CompleteTask(ctx, completed.ID, run.ID, []byte(`{"answer":42}`)))
		events := taskEvents(t, store, contractUser, completed.ID)
		require.Equal(t, []string{"task_completed"}, eventNames(events))
		assert.Equal(t, map[string]any{"result": map[string]any{"answer": float64(42)}}, events[0].Payload)

		cancelled := mustSpawn(t, store, SpawnRequest{Queue: "cancelled", Name: "job", UserID: contractUser})
		require.NoError(t, store.CancelTask(ctx, contractUser, cancelled.ID))
		events = taskEvents(t, store, contractUser, cancelled.ID)
		require.Equal(t, []string{"task_cancelled"}, eventNames(events))
		assert.Equal(t, map[string]any{"status": "cancelled"}, events[0].Payload)

		again, err := store.CancelTaskTree(ctx, contractUser, cancelled.ID)
		require.NoError(t, err)
		assert.Empty(t, again)
		assert.Equal(t, []string{"task_cancelled"}, eventNames(taskEvents(t, store, contractUser, cancelled.ID)))
	})
}

func TestStoreRejectedFailureNeverPublishes(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		require.ErrorIs(t, store.FailTask(ctx, "missing", run.ID, nil, "boom", time.Time{}), ErrTaskNotFound)
		_, second := reclaimAfterSuspension(t, store, task.ID, run.ID, run.WorkerID, "second")
		require.ErrorIs(t, store.FailTask(ctx, task.ID, run.ID, nil, "old", time.Time{}), ErrStaleRun)
		assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)
		assert.Empty(t, taskEvents(t, store, contractUser, task.ID))

		require.NoError(t, store.CancelTask(ctx, contractUser, task.ID))
		require.ErrorIs(t, store.FailTask(ctx, task.ID, second.ID, nil, "late", time.Now()), ErrCancelled)
		assert.Equal(t, TaskStatusCancelled, mustGetTask(t, store, contractUser, task.ID).Status)
		assert.Equal(t, []string{"task_cancelled"}, eventNames(taskEvents(t, store, contractUser, task.ID)))
	})
}

func TestStoreChildRetryAndResume(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
		_, first := claimDefault(t, store, "worker")
		require.NoError(t, store.FailTask(ctx, child.ID, first.ID, nil, "retry", time.Now()))
		assert.Empty(t, taskEvents(t, store, contractUser, child.ID))
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
		_, second := claimDefault(t, store, "worker")
		require.NoError(t, store.FailTask(ctx, child.ID, second.ID, nil, "stop", time.Time{}))

		// The user retries before the parent observes the failure. Its fired
		// wait must be rearmed for this new generation of the same child.
		_, err := store.RetryTask(ctx, contractUser, child.ID, false)
		require.NoError(t, err)
		parent, run := claimQueue(t, store, parent.Queue, "parent")
		_, err = AwaitChild(WithTaskContext(ctx, TaskContext{Task: parent, Run: run, Store: store, Client: NewClient(store)}), child.ID)
		require.ErrorIs(t, err, ErrSuspended)
		require.NoError(t, store.MarkTaskWaiting(ctx, parent.ID, run.ID))
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
		_, third := claimDefault(t, store, "worker")
		require.NoError(t, store.CompleteTask(ctx, child.ID, third.ID, []byte(`{"answer":42}`)))

		store = reopen()
		require.ErrorIs(t, store.CompleteTask(ctx, child.ID, third.ID, nil), ErrStaleRun)
		assert.Equal(t, []string{"task_failed", "task_retried", "task_completed"}, eventNames(taskEvents(t, store, contractUser, child.ID)))
		parent, run = claimQueue(t, store, parent.Queue, "resume")
		result, err := AwaitChild(WithTaskContext(ctx, TaskContext{Task: parent, Run: run, Store: store, Client: NewClient(store)}), child.ID)
		require.NoError(t, err)
		assert.JSONEq(t, `{"answer":42}`, string(result.Result))
	})
}

func TestSQLiteTerminalPublicationRollsBackAndResumes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, trigger string }{
		{"event", "BEFORE INSERT ON durable_events WHEN NEW.name = 'task_completed'"},
		{"outbox", "BEFORE INSERT ON durable_outbox WHEN NEW.topic = 'task_completed'"},
		{"wake", "BEFORE UPDATE ON durable_waits WHEN NEW.status = 'fired'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			path := t.TempDir() + "/durable.db"
			store, db := newSQLiteDurableStore(t, path)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
			_, err := db.ExecContext(ctx, "CREATE TEMP TRIGGER interrupt "+tc.trigger+" BEGIN SELECT RAISE(ABORT, 'injected'); END")
			require.NoError(t, err)
			calls := 0
			registry := NewRegistry()
			registry.Register(DefaultQueue, "child", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
				return Step(ctx, "action", func(context.Context) (map[string]any, error) {
					calls++
					return map[string]any{"answer": 42}, nil
				})
			})
			run := func() error {
				return NewWorker(store, NewClient(store), registry, WorkerOptions{Lease: time.Minute}).RunOnce(ctx)
			}
			require.ErrorContains(t, run(), "injected")
			require.NoError(t, db.Close())
			store, db = newSQLiteDurableStore(t, path)
			require.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, child.ID).Status)
			require.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
			assert.Empty(t, taskEvents(t, store, contractUser, child.ID))
			_, err = db.ExecContext(ctx, "UPDATE durable_runs SET lease_until = ? WHERE task_id = ?", time.Now().Add(-time.Minute), child.ID)
			require.NoError(t, err)
			require.NoError(t, run())
			require.NoError(t, run())
			assert.Equal(t, 1, calls)
			assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
			assert.Equal(t, []string{"task_completed"}, eventNames(taskEvents(t, store, contractUser, child.ID)))
			var count int
			require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM durable_outbox WHERE task_id = ?", child.ID).Scan(&count))
			assert.Equal(t, 1, count)
		})
	}
}

func TestSQLiteFailureAndCancellationRollback(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"task_failed", "task_cancelled"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
			_, run := claimDefault(t, store, "worker")
			_, err := db.ExecContext(ctx, `
CREATE TEMP TRIGGER interrupt BEFORE INSERT ON durable_outbox
BEGIN SELECT RAISE(ABORT, 'injected'); END`)
			require.NoError(t, err)
			finish := func() error {
				if name == "task_cancelled" {
					return store.CancelTask(ctx, contractUser, child.ID)
				}
				return store.FailTask(ctx, child.ID, run.ID, nil, "boom", time.Time{})
			}
			require.ErrorContains(t, finish(), "injected")
			assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
			assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, child.ID).Status)
			assert.Empty(t, taskEvents(t, store, contractUser, child.ID))
			_, err = db.ExecContext(ctx, "DROP TRIGGER interrupt")
			require.NoError(t, err)
			require.NoError(t, finish())
			assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
			assert.Equal(t, []string{name}, eventNames(taskEvents(t, store, contractUser, child.ID)))
		})
	}
}

func TestStoreChildWakeBelongsToTheWaitingAttempt(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parent, run := spawnClaimed(t, store, SpawnRequest{Queue: "parents", Name: "parent", UserID: contractUser})
		child, childRun := spawnClaimed(t, store, SpawnRequest{Name: "child", UserID: contractUser})
		_, err := store.CreateWait(ctx, Wait{ID: "child", TaskID: parent.ID, RunID: run.ID, Kind: WaitKindChild, ChildTaskID: child.ID})
		require.NoError(t, err)
		// A fractional timestamp sorts before an exact second in RFC3339.
		time.Sleep(time.Millisecond)
		require.NoError(t, store.CompleteTask(ctx, child.ID, childRun.ID, nil))
		require.NoError(t, store.MarkTaskWaiting(ctx, parent.ID, run.ID))
		_, next := claimQueue(t, store, parent.Queue, "resume")
		// The next run starts at precisely the same instant as the wake.
		park(t, store, parent, next, Wait{ID: "approval", Kind: WaitKindEvent, EventName: "approve"})
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)
	})
}

func TestStoreConcurrentTerminalWritesPublishOnlyTheWinner(t *testing.T) {
	t.Parallel()
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parent, child := spawnParentAwaitingChild(t, store, SpawnRequest{Name: "child"})
		_, run := claimDefault(t, store, "worker")
		// A queue signal with the same name is independent of a task event.
		_, err := store.EmitEvent(ctx, contractUser, child.Queue, "task_completed", nil)
		require.NoError(t, err)
		assert.Empty(t, taskEvents(t, store, contractUser, child.ID))
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, parent.ID).Status)

		start := make(chan struct{})
		completion, failure := make(chan error, 1), make(chan error, 1)
		go func() {
			<-start
			completion <- store.CompleteTask(ctx, child.ID, run.ID, nil)
		}()
		go func() {
			<-start
			failure <- store.FailTask(ctx, child.ID, run.ID, nil, "boom", time.Time{})
		}()
		close(start)
		completeErr, failErr := <-completion, <-failure
		status := mustGetTask(t, store, contractUser, child.ID).Status
		if status == TaskStatusCompleted {
			require.NoError(t, completeErr)
			require.ErrorIs(t, failErr, ErrStaleRun)
		} else {
			require.Equal(t, TaskStatusFailed, status)
			require.NoError(t, failErr)
			require.ErrorIs(t, completeErr, ErrStaleRun)
		}
		assert.Equal(t, []string{"task_" + string(status)}, eventNames(taskEvents(t, store, contractUser, child.ID)))
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
	})
}
