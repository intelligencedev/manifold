package durable

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExpiredAttemptCannotWrite(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		stale := WithTaskContext(ctx, TaskContext{Task: task, Run: run, Store: store, Client: NewClient(store)})
		check := func() {
			require.ErrorIs(t, store.CompleteTask(ctx, task.ID, run.ID, nil), ErrStaleRun)
			require.ErrorIs(t, store.FailTask(ctx, task.ID, run.ID, nil, "late", time.Time{}), ErrStaleRun)
			require.ErrorIs(t, store.MarkTaskWaiting(ctx, task.ID, run.ID), ErrStaleRun)
			require.ErrorIs(t, Heartbeat(stale, time.Minute), ErrStaleRun)
			_, err := RecordEvent(stale, "progress", nil)
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = RecordEventOnce(stale, "key", "progress", nil)
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = Step(stale, "step", func(context.Context) (string, error) { t.Fatal("stale attempt ran external work"); return "", nil })
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = store.SaveCheckpoint(stale, task.ID, "step", []byte(`"old"`))
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = AwaitEvent[map[string]any](stale, "answer", 0)
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = store.CreateWait(ctx, Wait{ID: "late", Kind: WaitKindTimer, TaskID: task.ID, RunID: run.ID})
			require.ErrorIs(t, err, ErrStaleRun)
			_, err = SpawnChild(stale, "child", SpawnRequest{Name: "child"})
			require.ErrorIs(t, err, ErrStaleRun)
			require.ErrorIs(t, store.CancelTask(stale, contractUser, task.ID), ErrStaleRun)
			assert.Empty(t, taskEvents(t, store, contractUser, task.ID))
			_, found, err := store.GetCheckpoint(ctx, task.ID, "step")
			require.NoError(t, err)
			assert.False(t, found)
			_, found, err = store.GetWait(ctx, waitID(task.ID, WaitKindEvent, "answer"))
			require.NoError(t, err)
			assert.False(t, found)
			tasks, err := store.ListTasks(ctx, contractUser, TaskListFilter{})
			require.NoError(t, err)
			assert.Len(t, tasks, 1)
			assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)
		}
		time.Sleep(time.Minute)
		check()
		time.Sleep(time.Millisecond)
		_, second := claimDefault(t, store, run.WorkerID)
		check()
		current := WithTaskContext(ctx, TaskContext{Task: task, Run: second, Store: store})
		_, err := RecordEventOnce(current, "key", "progress", nil)
		require.NoError(t, err)
		require.NoError(t, store.CompleteTask(ctx, task.ID, second.ID, nil))
	})
}

func TestAttemptIdentityAndCancellation(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		require.ErrorIs(t, store.Heartbeat(ctx, task.ID, "missing-run", run.WorkerID, time.Now().Add(time.Minute)), ErrStaleRun)
		require.ErrorIs(t, store.Heartbeat(ctx, task.ID, run.ID, "other", time.Now().Add(time.Minute)), ErrStaleRun)
		require.ErrorIs(t, store.MarkTaskWaiting(ctx, "missing", "missing-run"), ErrTaskNotFound)
		_, found, err := store.GetTask(ctx, 0, "missing")
		require.NoError(t, err)
		assert.False(t, found)
		_, found = runRecord(t, store, "missing-run")
		assert.False(t, found)
		_, err = store.SaveCheckpoint(ctx, "missing", "step", []byte(`{}`))
		require.ErrorIs(t, err, ErrTaskNotFound)
		stale := WithTaskContext(ctx, TaskContext{Task: task, Run: run, Store: store})
		require.NoError(t, store.CancelTask(ctx, contractUser, task.ID))
		_, err = RecordEvent(stale, "progress", nil)
		require.ErrorIs(t, err, ErrCancelled)
		require.ErrorIs(t, Heartbeat(stale, time.Minute), ErrCancelled)
		_, err = store.AppendTaskEventOnce(ctx, task.ID, "controller", "approval_closed", nil)
		require.NoError(t, err)
		assert.Equal(t, []string{"task_cancelled", "approval_closed"}, eventNames(taskEvents(t, store, contractUser, task.ID)))
	})
}

func TestWorkerRenewsLongWork(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "long", UserID: contractUser})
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
		assert.False(t, reclaimed)
		require.NoError(t, <-result)
		assert.Equal(t, TaskStatusCompleted, mustGetTask(t, store, contractUser, task.ID).Status)
	})
}

type blockedRenewal struct {
	Store
	started chan struct{}
	stopped chan struct{}
}

func (s blockedRenewal) Heartbeat(ctx context.Context, taskID, runID, workerID string, until time.Time) error {
	close(s.started)
	<-ctx.Done()
	close(s.stopped)
	return ctx.Err()
}

func TestWorkerJoinsRenewalOnShutdown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		store := blockedRenewal{NewMemoryStore(), make(chan struct{}), make(chan struct{})}
		task := mustSpawn(t, store, SpawnRequest{Name: "long", UserID: contractUser})
		registry := NewRegistry()
		registry.Register(DefaultQueue, "long", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{Lease: time.Minute})
		worker.Start(t.Context())
		time.Sleep(45 * time.Second)
		require.NoError(t, worker.Close())
		select {
		case <-store.started:
		default:
			t.Fatal("renewal never started")
		}
		select {
		case <-store.stopped:
		default:
			t.Fatal("shutdown left a watcher running")
		}
		assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)
	})
}

type delayedRenewal struct {
	Store
	release chan struct{}
}

func (s delayedRenewal) Heartbeat(ctx context.Context, taskID, runID, workerID string, until time.Time) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.release:
		return s.Store.Heartbeat(ctx, taskID, runID, workerID, until)
	}
}

func TestWorkerSuspendedRenewalCannotTakeBackAClaim(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "suspend", UserID: contractUser})
		registry := NewRegistry()
		registry.Register(DefaultQueue, "suspend", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		delayed := delayedRenewal{Store: store, release: make(chan struct{})}
		worker := NewWorker(delayed, NewClient(delayed), registry, WorkerOptions{WorkerID: "a", Lease: time.Minute, PollInterval: time.Hour})
		result := make(chan error, 1)
		go func() { result <- worker.RunOnce(ctx) }()
		time.Sleep(70 * time.Second)
		_, next := claimDefault(t, store, "b")
		close(delayed.release)
		require.ErrorIs(t, <-result, ErrStaleRun)
		require.NoError(t, store.CompleteTask(ctx, task.ID, next.ID, nil))
		require.Equal(t, []string{"task_completed"}, eventNames(taskEvents(t, store, contractUser, task.ID)))
	})
}

func TestCheckAttempt(t *testing.T) {
	t.Parallel()
	require.NoError(t, CheckAttempt(t.Context()))
	require.ErrorIs(t, CheckAttempt(WithTaskContext(t.Context(), TaskContext{})), ErrInvalidState)
	eachLocalStore(t, func(t *testing.T, store Store) {
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "check", UserID: contractUser})
		ctx := WithTaskContext(t.Context(), TaskContext{Task: task, Run: run, Store: store})
		require.NoError(t, CheckAttempt(ctx))
		forged := run
		forged.WorkerID = "wrong"
		wrong := WithTaskContext(ctx, TaskContext{Task: task, Run: forged, Store: store})
		require.ErrorIs(t, CheckAttempt(wrong), ErrStaleRun)
		_, err := RecordEvent(wrong, "wrong", nil)
		require.ErrorIs(t, err, ErrStaleRun)
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		require.ErrorIs(t, CheckAttempt(stopped), context.Canceled)
		require.ErrorIs(t, store.CompleteTask(stopped, task.ID, run.ID, nil), context.Canceled)
		assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)
		require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID))
		require.ErrorIs(t, CheckAttempt(ctx), ErrStaleRun)
	})
}

// A sole-owner worker restarting after a quit resumes the run the old process
// left running right away; a shared worker still waits out the lease.
func TestSoleOwnerWorkerResumesStaleRunsAtStart(t *testing.T) {
	t.Parallel()
	for _, soleOwner := range []bool{true, false} {
		t.Run(map[bool]string{true: "sole", false: "shared"}[soleOwner], func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store := NewMemoryStore()
			client := NewClient(store)
			registry := NewRegistry()
			ran := make(chan int, 1)
			registry.Register(DefaultQueue, "probe", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
				tc, _ := FromContext(ctx)
				ran <- tc.Run.Attempt
				return nil, nil
			})
			spawned, err := client.Spawn(ctx, SpawnRequest{Name: "probe"})
			require.NoError(t, err)
			_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "agentd-old", time.Hour)
			require.NoError(t, err)
			require.True(t, ok)

			worker := NewWorker(store, client, registry, WorkerOptions{WorkerID: "agentd-new", Lease: time.Hour, PollInterval: 5 * time.Millisecond, SoleOwner: soleOwner})
			worker.Start(ctx)
			t.Cleanup(func() { require.NoError(t, worker.Close()) })

			if !soleOwner {
				select {
				case <-ran:
					t.Fatal("a shared worker took over a run whose lease is still valid")
				case <-time.After(100 * time.Millisecond):
				}
				assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, 0, spawned.TaskID).Status)
				return
			}
			select {
			case attempt := <-ran:
				assert.Equal(t, 2, attempt)
			case <-time.After(5 * time.Second):
				t.Fatal("the stale run was not resumed")
			}
		})
	}
}
