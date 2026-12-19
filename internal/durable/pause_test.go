package durable

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplaceCheckpointOverwritesForTheOwner(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		replacer := store.(CheckpointReplacer)
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		owner := WithTaskContext(ctx, TaskContext{Task: task, Run: run, Store: store})
		require.NoError(t, replacer.ReplaceCheckpoint(owner, task.ID, "ledger", []byte(`{"n":1}`)))
		require.NoError(t, replacer.ReplaceCheckpoint(owner, task.ID, "ledger", []byte(`{"n":2}`)))
		raw, found, err := store.GetCheckpoint(ctx, task.ID, "ledger")
		require.NoError(t, err)
		require.True(t, found)
		assert.JSONEq(t, `{"n":2}`, string(raw))
		require.ErrorIs(t, replacer.ReplaceCheckpoint(ctx, "missing", "ledger", []byte(`1`)), ErrTaskNotFound)

		// A run that slept past its lease must not rewrite the ledger of the
		// run that replaced it, but a manual control write still can.
		time.Sleep(2 * time.Minute)
		require.ErrorIs(t, replacer.ReplaceCheckpoint(owner, task.ID, "ledger", []byte(`{"n":3}`)), ErrStaleRun)
		require.NoError(t, replacer.ReplaceCheckpoint(WithoutTaskContext(owner), task.ID, "epoch", []byte(`{"n":1}`)))
		raw, _, err = store.GetCheckpoint(ctx, task.ID, "ledger")
		require.NoError(t, err)
		assert.JSONEq(t, `{"n":2}`, string(raw))
	})
}

func TestReleaseRunQueuesWithoutFailing(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser, RetryPolicy: RetryPolicy{MaxAttempts: 1}})
		require.NoError(t, store.(runReleaser).ReleaseRun(ctx, task.ID, run.ID, RunErrorPaused))
		queued := mustGetTask(t, store, contractUser, task.ID)
		assert.Equal(t, TaskStatusQueued, queued.Status)
		assert.Empty(t, queued.Error)
		assert.Empty(t, eventsNamed(taskEvents(t, store, contractUser, task.ID), "task_failed"))
		require.ErrorIs(t, store.(runReleaser).ReleaseRun(ctx, task.ID, run.ID, RunErrorPaused), ErrStaleRun)

		next, _ := claimDefault(t, store, "worker")
		assert.Equal(t, 2, next.Attempt)
		reason, err := store.(priorRunReader).PriorRunError(ctx, task.ID, next.Attempt)
		require.NoError(t, err)
		assert.Equal(t, RunErrorPaused, reason)
	})
}

// A sleeping computer must stop the handler, keep finished steps, start no
// new work until it wakes, and never run a finished step twice.
func TestWorkerPauseSuspendsAndResumesFromCheckpoints(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		registry := NewRegistry()
		var sideEffects, inferences atomic.Int32
		entered := make(chan struct{}, 4)
		var interrupts []string
		var mu sync.Mutex
		registry.Register(DefaultQueue, "chat", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			if _, err := Step(ctx, "tool", func(context.Context) (string, error) {
				sideEffects.Add(1)
				return "done", nil
			}); err != nil {
				return nil, err
			}
			if inferences.Add(1) == 1 {
				entered <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return map[string]any{"ok": true}, nil
		})
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{
			PollInterval: time.Millisecond, Lease: time.Minute,
			OnInterrupt: func(_ context.Context, _ Task, reason string) {
				mu.Lock()
				interrupts = append(interrupts, reason)
				mu.Unlock()
			},
		})
		task := mustSpawn(t, store, SpawnRequest{Name: "chat", UserID: contractUser, RetryPolicy: RetryPolicy{MaxAttempts: 1}})
		worker.Start(ctx)
		defer func() { require.NoError(t, worker.Close()) }()

		<-entered
		worker.Pause()
		require.Eventually(t, func() bool {
			return mustGetTask(t, store, contractUser, task.ID).Status == TaskStatusQueued
		}, 5*time.Second, time.Millisecond)

		// Dark wakes run the process for a few seconds. Nothing is claimed.
		time.Sleep(30 * time.Millisecond)
		paused := mustGetTask(t, store, contractUser, task.ID)
		assert.Equal(t, TaskStatusQueued, paused.Status)
		assert.Equal(t, 1, paused.Attempt)
		assert.EqualValues(t, 1, inferences.Load())

		worker.Resume()
		require.Eventually(t, func() bool {
			return mustGetTask(t, store, contractUser, task.ID).Status == TaskStatusCompleted
		}, 5*time.Second, time.Millisecond)
		assert.EqualValues(t, 1, sideEffects.Load(), "a checkpointed step ran again")
		assert.EqualValues(t, 2, inferences.Load())
		mu.Lock()
		assert.Equal(t, []string{RunErrorPaused}, interrupts)
		mu.Unlock()
		assert.Empty(t, eventsNamed(taskEvents(t, store, contractUser, task.ID), "task_failed"))
	})
}

func TestWorkerReportsAReclaimAfterLeaseExpiry(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		registry := NewRegistry()
		registry.Register(DefaultQueue, "chat", func(context.Context, map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		})
		var reasons []string
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{OnInterrupt: func(_ context.Context, _ Task, reason string) {
			reasons = append(reasons, reason)
		}})
		mustSpawn(t, store, SpawnRequest{Name: "chat", UserID: contractUser})
		task, lost := claimDefault(t, store, "gone")
		require.NoError(t, store.Heartbeat(ctx, task.ID, lost.ID, "gone", time.Now().Add(-time.Minute)))
		require.NoError(t, worker.RunOnce(ctx))
		assert.Equal(t, []string{RunErrorLeaseExpired}, reasons)
		assert.Equal(t, TaskStatusCompleted, mustGetTask(t, store, contractUser, task.ID).Status)
	})
}

func TestWorkerPauseDoesNotOverrideCancellation(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		registry := NewRegistry()
		entered := make(chan struct{}, 1)
		registry.Register(DefaultQueue, "chat", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		})
		worker := NewWorker(store, NewClient(store), registry, WorkerOptions{PollInterval: time.Millisecond})
		task := mustSpawn(t, store, SpawnRequest{Name: "chat", UserID: contractUser})
		worker.Start(ctx)
		defer func() { require.NoError(t, worker.Close()) }()
		<-entered
		require.NoError(t, worker.CancelTask(ctx, contractUser, task.ID))
		worker.Pause()
		worker.Resume()
		time.Sleep(20 * time.Millisecond)
		assert.Equal(t, TaskStatusCancelled, mustGetTask(t, store, contractUser, task.ID).Status)
	})
}
