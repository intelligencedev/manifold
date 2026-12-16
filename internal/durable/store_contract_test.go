package durable

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file hold for the memory store and for SQLite alike. Where
// the two stores disagree today, store_difference_test.go pins each side.

const contractUser = int64(7)

func mustSpawn(t *testing.T, store Store, req SpawnRequest) Task {
	t.Helper()
	task, created, err := store.SpawnTask(t.Context(), req)
	require.NoError(t, err)
	require.True(t, created, "expected a new task for %+v", req)
	return task
}

func mustGetTask(t *testing.T, store Store, userID int64, taskID string) Task {
	t.Helper()
	task, found, err := store.GetTask(t.Context(), userID, taskID)
	require.NoError(t, err)
	require.True(t, found, "task %s not found", taskID)
	return task
}

func mustGetWait(t *testing.T, store Store, waitID string) Wait {
	t.Helper()
	wait, found, err := store.GetWait(t.Context(), waitID)
	require.NoError(t, err)
	require.True(t, found, "wait %s not found", waitID)
	return wait
}

// claimQueue claims the next runnable task of one queue.
func claimQueue(t *testing.T, store Store, queue, workerID string) (Task, Run) {
	t.Helper()
	task, run, ok, err := store.ClaimNext(t.Context(), []string{queue}, workerID, time.Minute)
	require.NoError(t, err)
	require.True(t, ok, "expected a runnable task on %q", queue)
	return task, run
}

// spawnClaimed spawns a task on its own queue and claims it. Giving every task
// a queue keeps the claim independent of the order in which a store hands out
// tasks of one queue.
func spawnClaimed(t *testing.T, store Store, req SpawnRequest) (Task, Run) {
	t.Helper()
	spawned := mustSpawn(t, store, req)
	task, run := claimQueue(t, store, spawned.Queue, "worker")
	require.Equal(t, spawned.ID, task.ID)
	return task, run
}

// park suspends a claimed task on wait, as a handler returning ErrSuspended
// would.
func park(t *testing.T, store Store, task Task, run Run, wait Wait) Wait {
	t.Helper()
	wait.TaskID = task.ID
	wait.RunID = run.ID
	created, err := store.CreateWait(t.Context(), wait)
	require.NoError(t, err)
	require.NoError(t, store.MarkTaskWaiting(t.Context(), task.ID, run.ID))
	return created
}

// runRecord reads an attempt, which the Store interface does not expose.
func runRecord(t *testing.T, store Store, runID string) (Run, bool) {
	t.Helper()
	switch s := store.(type) {
	case *MemoryStore:
		s.mu.Lock()
		defer s.mu.Unlock()
		run, ok := s.runs[runID]
		return run, ok
	case *SQLiteStore:
		var run Run
		var status string
		err := s.db.QueryRowContext(t.Context(), `SELECT id, task_id, attempt, status, worker_id, error FROM durable_runs WHERE id = ?`, runID).
			Scan(&run.ID, &run.TaskID, &run.Attempt, &status, &run.WorkerID, &run.Error)
		if err == sql.ErrNoRows {
			return Run{}, false
		}
		require.NoError(t, err)
		run.Status = RunStatus(status)
		return run, true
	default:
		t.Fatalf("unsupported store %T", store)
		return Run{}, false
	}
}

func eventNames(events []Event) []string {
	names := make([]string, 0, len(events))
	for _, event := range events {
		names = append(names, event.Name)
	}
	return names
}

func taskEvents(t *testing.T, store Store, userID int64, taskID string) []Event {
	t.Helper()
	events, _, found, err := store.ListTaskEvents(t.Context(), userID, taskID, 0)
	require.NoError(t, err)
	require.True(t, found, "task %s not found", taskID)
	return events
}

func eventsNamed(events []Event, name string) []Event {
	out := []Event{}
	for _, event := range events {
		if event.Name == name {
			out = append(out, event)
		}
	}
	return out
}

func TestStoreContractSpawnDefaults(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		before := time.Now().UTC()
		task := mustSpawn(t, store, SpawnRequest{Queue: "  ", Name: "  job  ", UserID: contractUser})

		assert.NotEmpty(t, task.ID)
		assert.Equal(t, DefaultQueue, task.Queue)
		assert.Equal(t, "job", task.Name)
		assert.Equal(t, TaskStatusQueued, task.Status)
		assert.Equal(t, 0, task.Attempt)
		assert.Equal(t, 3, task.RetryPolicy.MaxAttempts, "an unset retry policy allows three attempts")
		assert.False(t, task.AvailableAt.Before(before), "a task without a start time is available at once")
		assert.Nil(t, task.CompletedAt)
		assert.Equal(t, task, mustGetTask(t, store, contractUser, task.ID))

		_, _, err := store.SpawnTask(t.Context(), SpawnRequest{Name: "   ", UserID: contractUser})
		require.Error(t, err, "a task needs a name")
		_, found, err := store.GetTask(t.Context(), contractUser+1, task.ID)
		require.NoError(t, err)
		assert.False(t, found, "a task is visible to its owner only")
	})
}

func TestStoreContractSpawnIdempotencyIsPerOwnerAndQueue(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		req := SpawnRequest{Queue: "mail", Name: "send", UserID: contractUser, IdempotencyKey: "k", Params: map[string]any{"n": float64(1)}}
		first := mustSpawn(t, store, req)

		repeat := req
		repeat.Name = "other"
		repeat.Params = map[string]any{"n": float64(2)}
		again, created, err := store.SpawnTask(ctx, repeat)
		require.NoError(t, err)
		assert.False(t, created)
		assert.Equal(t, first, again, "a repeated key returns the first task unchanged")

		otherOwner := req
		otherOwner.UserID = contractUser + 1
		assert.NotEqual(t, first.ID, mustSpawn(t, store, otherOwner).ID, "the key is scoped to its owner")
		otherQueue := req
		otherQueue.Queue = "sms"
		assert.NotEqual(t, first.ID, mustSpawn(t, store, otherQueue).ID, "the key is scoped to its queue")

		noKey := req
		noKey.IdempotencyKey = ""
		assert.NotEqual(t, mustSpawn(t, store, noKey).ID, mustSpawn(t, store, noKey).ID, "tasks without a key are never merged")

		store = reopen()
		again, created, err = store.SpawnTask(ctx, req)
		require.NoError(t, err)
		assert.False(t, created, "the key survives a restart")
		assert.Equal(t, first.ID, again.ID)

		_, run := claimQueue(t, store, "mail", "worker")
		require.NoError(t, store.CompleteTask(ctx, first.ID, run.ID, []byte(`{"sent":true}`)))
		again, created, err = store.SpawnTask(ctx, req)
		require.NoError(t, err)
		assert.False(t, created, "a finished task still owns its key")
		assert.Equal(t, TaskStatusCompleted, again.Status)
	})
}

func TestStoreContractConcurrentSpawnsWithOneKeyCreateOneTask(t *testing.T) {
	t.Parallel()
	const clients = 16
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		ids := make([]string, clients)
		created := make([]bool, clients)
		errs := make([]error, clients)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range clients {
			wg.Go(func() {
				<-start
				var task Task
				task, created[i], errs[i] = store.SpawnTask(ctx, SpawnRequest{Name: "once", UserID: contractUser, IdempotencyKey: "same"})
				ids[i] = task.ID
			})
		}
		close(start)
		wg.Wait()

		creations := 0
		for i := range clients {
			require.NoError(t, errs[i], "client %d", i)
			assert.Equal(t, ids[0], ids[i], "client %d", i)
			if created[i] {
				creations++
			}
		}
		assert.Equal(t, 1, creations)
	})
}

func TestStoreContractClaimHandsOutEachTaskOnce(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		_, _, ok, err := store.ClaimNext(ctx, []string{"mail"}, "a", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "an empty queue has nothing to claim")

		later := mustSpawn(t, store, SpawnRequest{Queue: "mail", Name: "later", UserID: contractUser, AvailableAt: time.Now().Add(time.Hour)})
		_, _, ok, err = store.ClaimNext(ctx, []string{"mail"}, "a", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "a task is not runnable before its start time")

		ready := mustSpawn(t, store, SpawnRequest{Queue: "mail", Name: "ready", UserID: contractUser})
		_, _, ok, err = store.ClaimNext(ctx, []string{"sms"}, "a", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "a claim only sees the queues it names")
		_, _, ok, err = store.ClaimNext(ctx, nil, "a", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "a claim without queues sees nothing")

		before := time.Now().UTC()
		task, run, ok, err := store.ClaimNext(ctx, []string{"sms", "mail"}, "a", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, ready.ID, task.ID)
		assert.Equal(t, TaskStatusRunning, task.Status)
		assert.Equal(t, 1, task.Attempt)
		assert.Equal(t, Run{ID: run.ID, TaskID: task.ID, Attempt: 1, Status: RunStatusRunning, WorkerID: "a", LeaseUntil: run.StartedAt.Add(time.Minute), StartedAt: run.StartedAt}, run)
		assert.NotEmpty(t, run.ID)
		assert.False(t, run.StartedAt.Before(before))
		assert.Equal(t, TaskStatusRunning, mustGetTask(t, store, contractUser, task.ID).Status)

		_, _, ok, err = store.ClaimNext(ctx, []string{"mail"}, "b", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "a leased task is not handed out again")
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, later.ID).Status)
	})
}

func TestStoreContractClaimLeavesQueuesUnchanged(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		want := mustSpawn(t, store, SpawnRequest{Name: "delivery", Queue: "mail", UserID: contractUser})
		queues := []string{" mail ", ""}
		task, _, ok, err := store.ClaimNext(t.Context(), queues, "worker", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, want.ID, task.ID)
		require.Equal(t, []string{" mail ", ""}, queues)
	})
}

func TestStoreContractConcurrentClaimsAreUnique(t *testing.T) {
	t.Parallel()
	const tasks, workers = 25, 8
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		for range tasks {
			mustSpawn(t, store, SpawnRequest{Name: "parallel", UserID: contractUser})
		}
		queues := []string{""}
		claims := make([][]string, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for worker := range workers {
			wg.Go(func() {
				for {
					task, run, ok, err := store.ClaimNext(ctx, queues, fmt.Sprintf("worker-%d", worker), time.Minute)
					if err != nil || !ok {
						errs[worker] = err
						return
					}
					claims[worker] = append(claims[worker], task.ID)
					if err := store.CompleteTask(ctx, task.ID, run.ID, []byte(`{"ok":true}`)); err != nil {
						errs[worker] = err
						return
					}
				}
			})
		}
		wg.Wait()

		seen := map[string]int{}
		for worker := range workers {
			require.NoError(t, errs[worker], "worker %d", worker)
			for _, id := range claims[worker] {
				seen[id]++
			}
		}
		assert.Len(t, seen, tasks)
		for id, count := range seen {
			assert.Equal(t, 1, count, "task %s", id)
		}
		stats, err := store.QueueStats(ctx)
		require.NoError(t, err)
		assert.Equal(t, []QueueStats{{Queue: DefaultQueue, Completed: tasks}}, stats)
	})
}

// ClaimNext is also where an expired lease is noticed: the attempt is closed
// and the task goes to the next claimant.
func TestStoreContractExpiredLeaseIsReclaimed(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		spawned := mustSpawn(t, store, SpawnRequest{Name: "probe", UserID: contractUser, RetryPolicy: RetryPolicy{MaxAttempts: 1}})
		_, first := claimDefault(t, store, "a")

		time.Sleep(time.Minute - time.Second)
		_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "the lease still has a second to run")

		time.Sleep(time.Second)
		task, second, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Minute)
		require.NoError(t, err)
		require.True(t, ok, "a lease ends at its deadline")
		assert.Equal(t, spawned.ID, task.ID)
		assert.NotEqual(t, first.ID, second.ID)
		// The retry policy does not limit reclaims: this is attempt two of one.
		assert.Equal(t, 2, task.Attempt)
		assert.Equal(t, 2, second.Attempt)

		expired, found := runRecord(t, store, first.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusFailed, expired.Status)
		assert.Equal(t, "lease expired", expired.Error)
	})
}

// A sole worker starting after a quit releases what the old process still
// held, long before the lease would end, and leaves its own runs alone.
func TestStoreContractReleaseRunsNotHeldBy(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		stale := mustSpawn(t, store, SpawnRequest{Name: "stale", UserID: contractUser})
		_, staleRun := claimDefault(t, store, "old-process")
		mustSpawn(t, store, SpawnRequest{Name: "own", UserID: contractUser})
		own, ownRun := claimDefault(t, store, "new-process")

		released, err := store.ReleaseRunsNotHeldBy(ctx, "new-process")
		require.NoError(t, err)
		assert.Equal(t, int64(1), released)

		task, found, err := store.GetTask(ctx, contractUser, stale.ID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, TaskStatusQueued, task.Status)
		run, found := runRecord(t, store, staleRun.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusFailed, run.Status)
		assert.Equal(t, "worker stopped", run.Error)

		task, found, err = store.GetTask(ctx, contractUser, own.ID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, TaskStatusRunning, task.Status)
		run, found = runRecord(t, store, ownRun.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusRunning, run.Status)

		// The released task is claimable at once and starts its next attempt.
		reclaimed, _ := claimDefault(t, store, "new-process")
		assert.Equal(t, stale.ID, reclaimed.ID)
		assert.Equal(t, 2, reclaimed.Attempt)

		released, err = store.ReleaseRunsNotHeldBy(ctx, "new-process")
		require.NoError(t, err)
		assert.Zero(t, released)
	})
}

func TestStoreContractHeartbeatExtendsLease(t *testing.T) {
	t.Parallel()
	eachLocalStoreInBubble(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		mustSpawn(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		task, run := claimDefault(t, store, "a")

		time.Sleep(50 * time.Second)
		require.NoError(t, store.Heartbeat(ctx, task.ID, run.ID, "a", time.Now().Add(time.Minute)))
		time.Sleep(50 * time.Second)
		_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Minute)
		require.NoError(t, err)
		require.False(t, ok, "the renewed lease runs until second 110")

		time.Sleep(10 * time.Second)
		_, _, ok, err = store.ClaimNext(ctx, []string{DefaultQueue}, "b", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
	})
}

func TestStoreContractFailTaskRetriesUntilAttemptsRunOut(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		spawned := mustSpawn(t, store, SpawnRequest{Name: "flaky", UserID: contractUser, RetryPolicy: RetryPolicy{MaxAttempts: 2}})
		_, first := claimDefault(t, store, "a")

		retryAt := time.Now().UTC().Add(-time.Second)
		require.NoError(t, store.FailTask(ctx, spawned.ID, first.ID, []byte(`{"error":"one"}`), "one", retryAt))
		queued := mustGetTask(t, store, contractUser, spawned.ID)
		assert.Equal(t, TaskStatusQueued, queued.Status)
		assert.True(t, retryAt.Equal(queued.AvailableAt), "the task waits for its next attempt: %s", queued.AvailableAt)
		assert.Equal(t, 1, queued.Attempt)
		assert.Nil(t, queued.CompletedAt)
		failedRun, found := runRecord(t, store, first.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusFailed, failedRun.Status)
		assert.Equal(t, "one", failedRun.Error)
		require.ErrorIs(t, store.CompleteTask(ctx, spawned.ID, first.ID, []byte(`{}`)), ErrStaleRun)

		task, second := claimDefault(t, store, "a")
		assert.Equal(t, 2, task.Attempt)
		require.NoError(t, store.FailTask(ctx, spawned.ID, second.ID, []byte(`{"error":"two"}`), "two", time.Now()))
		failed := mustGetTask(t, store, contractUser, spawned.ID)
		assert.Equal(t, TaskStatusFailed, failed.Status, "the second of two attempts is the last")
		assert.JSONEq(t, `{"error":"two"}`, string(failed.Failure))
		assert.Equal(t, "two", failed.Error)
		assert.NotNil(t, failed.CompletedAt)
		_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "a", time.Minute)
		require.NoError(t, err)
		assert.False(t, ok)
	})
}

func TestStoreContractFailTaskWithoutRetryTimeIsFinal(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		spawned := mustSpawn(t, store, SpawnRequest{Name: "fatal", UserID: contractUser, RetryPolicy: RetryPolicy{MaxAttempts: 5}})
		_, run := claimDefault(t, store, "a")

		require.NoError(t, store.FailTask(t.Context(), spawned.ID, run.ID, []byte(`{"error":"fatal"}`), "fatal", time.Time{}))

		failed := mustGetTask(t, store, contractUser, spawned.ID)
		assert.Equal(t, TaskStatusFailed, failed.Status)
		assert.Equal(t, 1, failed.Attempt)
		assert.NotNil(t, failed.CompletedAt)
	})
}

func TestStoreContractRetryTaskRequeuesFailedAndCancelledTasks(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "retry", UserID: contractUser})
		_, err := store.SaveCheckpoint(ctx, task.ID, "step", []byte(`{"kept":true}`))
		require.NoError(t, err)
		wait, err := store.CreateWait(ctx, Wait{ID: "wait-retry", TaskID: task.ID, RunID: run.ID, Kind: WaitKindEvent, EventName: "go"})
		require.NoError(t, err)

		_, err = store.RetryTask(ctx, contractUser, task.ID, false)
		require.ErrorIs(t, err, ErrInvalidState, "a running task cannot be retried")
		require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{"error":"boom"}`), "boom", time.Time{}))
		_, err = store.RetryTask(ctx, contractUser+1, task.ID, false)
		require.ErrorIs(t, err, ErrTaskNotFound, "only the owner can retry")
		_, err = store.RetryTask(ctx, contractUser, "missing", false)
		require.ErrorIs(t, err, ErrTaskNotFound)

		retried, err := store.RetryTask(ctx, contractUser, task.ID, false)
		require.NoError(t, err)
		assert.Equal(t, TaskStatusQueued, retried.Status)
		assert.Equal(t, 0, retried.Attempt, "a manual retry starts the attempt count again")
		assert.Empty(t, retried.Failure)
		assert.Empty(t, retried.Error)
		assert.Nil(t, retried.CompletedAt)
		assert.Equal(t, retried, mustGetTask(t, store, contractUser, task.ID))
		assert.Equal(t, "cancelled", mustGetWait(t, store, wait.ID).Status, "a retry drops the waits of the old attempt")
		raw, found, err := store.GetCheckpoint(ctx, task.ID, "step")
		require.NoError(t, err)
		require.True(t, found, "a retry keeps checkpoints unless asked to reset them")
		assert.JSONEq(t, `{"kept":true}`, string(raw))
		_, err = store.RetryTask(ctx, contractUser, task.ID, false)
		require.ErrorIs(t, err, ErrInvalidState, "a queued task cannot be retried")

		reclaimed, _ := claimQueue(t, store, task.Queue, "worker")
		assert.Equal(t, 1, reclaimed.Attempt)
		require.NoError(t, store.CancelTask(ctx, contractUser, task.ID))
		_, err = store.RetryTask(ctx, contractUser, task.ID, true)
		require.NoError(t, err)
		_, found, err = store.GetCheckpoint(ctx, task.ID, "step")
		require.NoError(t, err)
		assert.False(t, found, "a reset retry forgets checkpoints")

		retries := eventsNamed(taskEvents(t, store, contractUser, task.ID), "task_retried")
		require.Len(t, retries, 2)
		assert.Equal(t, map[string]any{"reset_checkpoints": false}, retries[0].Payload)
		assert.Equal(t, map[string]any{"reset_checkpoints": true}, retries[1].Payload)
		assert.Less(t, retries[0].Sequence, retries[1].Sequence)

		_, run = claimQueue(t, store, task.Queue, "worker")
		require.NoError(t, store.CompleteTask(ctx, task.ID, run.ID, []byte(`{}`)))
		_, err = store.RetryTask(ctx, contractUser, task.ID, false)
		require.ErrorIs(t, err, ErrInvalidState, "a completed task cannot be retried")
	})
}

func TestStoreContractCreateWaitKeepsLiveWaitsAndRearmsCancelledOnes(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "waiter", UserID: contractUser})
		_, found, err := store.GetWait(ctx, "wait-1")
		require.NoError(t, err)
		require.False(t, found)

		wakeAt := time.Now().UTC().Add(time.Hour)
		created, err := store.CreateWait(ctx, Wait{ID: "wait-1", TaskID: task.ID, RunID: run.ID, Kind: WaitKindEvent, EventName: "go", WakeAt: &wakeAt})
		require.NoError(t, err)
		assert.Equal(t, "waiting", created.Status)
		assert.Equal(t, run.ID, created.RunID)
		assert.False(t, created.CreatedAt.IsZero())
		assert.Nil(t, created.FiredAt)
		require.NotNil(t, created.WakeAt)
		assert.True(t, wakeAt.Equal(*created.WakeAt))
		assert.Equal(t, created, mustGetWait(t, store, "wait-1"))

		again, err := store.CreateWait(ctx, Wait{ID: "wait-1", TaskID: task.ID, RunID: run.ID, Kind: WaitKindEvent, EventName: "go"})
		require.NoError(t, err)
		assert.Equal(t, created, again, "a waiting wait is returned as it is")

		require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID))
		_, err = store.EmitEvent(ctx, contractUser, task.Queue, "go", map[string]any{"ok": true})
		require.NoError(t, err)
		fired := mustGetWait(t, store, "wait-1")
		assert.Equal(t, "fired", fired.Status)
		assert.NotNil(t, fired.FiredAt)
		_, second := claimQueue(t, store, task.Queue, "worker")
		again, err = store.CreateWait(ctx, Wait{ID: "wait-1", TaskID: task.ID, RunID: second.ID, Kind: WaitKindEvent, EventName: "go"})
		require.NoError(t, err)
		assert.Equal(t, fired, again, "a fired wait stays fired, so a timeout remains visible")

		_, err = store.CreateWait(ctx, Wait{ID: "wait-2", TaskID: task.ID, RunID: second.ID, Kind: WaitKindEvent, EventName: "more"})
		require.NoError(t, err)
		require.NoError(t, store.CancelTask(ctx, contractUser, task.ID))
		assert.Equal(t, "cancelled", mustGetWait(t, store, "wait-2").Status)
		_, err = store.RetryTask(ctx, contractUser, task.ID, false)
		require.NoError(t, err)
		_, third := claimQueue(t, store, task.Queue, "worker")
		rearmed, err := store.CreateWait(ctx, Wait{ID: "wait-2", TaskID: task.ID, RunID: third.ID, Kind: WaitKindEvent, EventName: "more", WakeAt: &wakeAt})
		require.NoError(t, err)
		assert.Equal(t, "waiting", rearmed.Status, "a wait cancelled with its attempt is armed again")
		assert.Equal(t, third.ID, rearmed.RunID)
		assert.Nil(t, rearmed.FiredAt)
		require.NotNil(t, rearmed.WakeAt)
		assert.True(t, wakeAt.Equal(*rearmed.WakeAt))
	})
}

func TestStoreContractCancelTaskTree(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		root, rootRun := spawnClaimed(t, store, SpawnRequest{Queue: "root", Name: "root", UserID: contractUser})
		rootWait := park(t, store, root, rootRun, Wait{ID: "wait-root", Kind: WaitKindEvent, EventName: "input"})
		running, runningRun := spawnClaimed(t, store, SpawnRequest{Queue: "running", Name: "running", UserID: contractUser, ParentTaskID: root.ID})
		queued := mustSpawn(t, store, SpawnRequest{Queue: "queued", Name: "grandchild", UserID: contractUser, ParentTaskID: running.ID})
		done, doneRun := spawnClaimed(t, store, SpawnRequest{Queue: "done", Name: "done", UserID: contractUser, ParentTaskID: root.ID})
		require.NoError(t, store.CompleteTask(ctx, done.ID, doneRun.ID, []byte(`{"ok":true}`)))
		foreign := mustSpawn(t, store, SpawnRequest{Queue: "foreign", Name: "foreign", UserID: contractUser + 1, ParentTaskID: root.ID})
		watcher, watcherRun := spawnClaimed(t, store, SpawnRequest{Queue: "watcher", Name: "watcher", UserID: contractUser})
		watcherWait := park(t, store, watcher, watcherRun, Wait{ID: "wait-watcher", Kind: WaitKindChild, ChildTaskID: running.ID})

		_, err := store.CancelTaskTree(ctx, contractUser+1, root.ID)
		require.ErrorIs(t, err, ErrTaskNotFound, "only the owner can cancel")
		_, err = store.CancelTaskTree(ctx, contractUser, "missing")
		require.ErrorIs(t, err, ErrTaskNotFound)

		cancelled, err := store.CancelTaskTree(ctx, contractUser, root.ID)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{root.ID, running.ID, queued.ID}, cancelled)
		for _, id := range cancelled {
			task := mustGetTask(t, store, contractUser, id)
			assert.Equal(t, TaskStatusCancelled, task.Status, "task %s", task.Name)
			assert.Equal(t, "cancelled", task.Error, "task %s", task.Name)
			assert.NotNil(t, task.CompletedAt, "task %s", task.Name)
		}
		assert.Equal(t, TaskStatusCompleted, mustGetTask(t, store, contractUser, done.ID).Status, "finished work stays finished")
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser+1, foreign.ID).Status, "another owner's task is not part of the tree")
		assert.Equal(t, "cancelled", mustGetWait(t, store, rootWait.ID).Status)
		assert.Equal(t, "fired", mustGetWait(t, store, watcherWait.ID).Status, "a task outside the tree learns that its child is gone")
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, watcher.ID).Status)

		attempt, found := runRecord(t, store, runningRun.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusCancelled, attempt.Status)
		require.ErrorIs(t, store.CompleteTask(ctx, running.ID, runningRun.ID, []byte(`{"late":true}`)), ErrCancelled)

		none, err := store.CancelTaskTree(ctx, contractUser, done.ID)
		require.NoError(t, err)
		assert.Empty(t, none)
		assert.Equal(t, TaskStatusCompleted, mustGetTask(t, store, contractUser, done.ID).Status)
		require.NoError(t, store.CancelTask(ctx, contractUser, queued.ID), "CancelTask cancels a tree of one")
	})
}

func TestStoreContractCheckpointsKeepTheFirstValue(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "steps", UserID: contractUser})
		other, _ := spawnClaimed(t, store, SpawnRequest{Queue: "other", Name: "steps", UserID: contractUser})
		_, found, err := store.GetCheckpoint(ctx, task.ID, "step")
		require.NoError(t, err)
		require.False(t, found)

		saved, err := store.SaveCheckpoint(ctx, task.ID, "step", []byte(`{"v":1}`))
		require.NoError(t, err)
		assert.JSONEq(t, `{"v":1}`, string(saved))
		saved, err = store.SaveCheckpoint(ctx, task.ID, "step", []byte(`{"v":2}`))
		require.NoError(t, err)
		assert.JSONEq(t, `{"v":1}`, string(saved), "a step that ran twice keeps its first result")
		_, err = store.SaveCheckpoint(ctx, task.ID, "next", []byte(`[1,2]`))
		require.NoError(t, err)
		_, found, err = store.GetCheckpoint(ctx, other.ID, "step")
		require.NoError(t, err)
		assert.False(t, found, "checkpoints belong to one task")

		require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{"error":"boom"}`), "boom", time.Time{}))
		store = reopen()
		for key, want := range map[string]string{"step": `{"v":1}`, "next": `[1,2]`} {
			raw, found, err := store.GetCheckpoint(ctx, task.ID, key)
			require.NoError(t, err)
			require.True(t, found, "checkpoint %q outlives failure and restart", key)
			assert.JSONEq(t, want, string(raw))
		}
	})
}

func TestStoreContractListTasksPage(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		all := map[string]bool{}
		for _, name := range []string{"a", "a", "b", "b", "b"} {
			all[mustSpawn(t, store, SpawnRequest{Queue: "ops", Name: name, UserID: contractUser}).ID] = true
		}
		mustSpawn(t, store, SpawnRequest{Queue: "mail", Name: "a", UserID: contractUser})
		foreign := mustSpawn(t, store, SpawnRequest{Queue: "ops", Name: "a", UserID: contractUser + 1})

		seen := map[string]bool{}
		var newest time.Time
		for offset := 0; offset < 6; offset += 2 {
			page, err := store.ListTasksPage(ctx, contractUser, TaskListFilter{Queue: " ops ", Limit: 2, Offset: offset})
			require.NoError(t, err)
			assert.Equal(t, int64(5), page.Total)
			assert.Equal(t, 2, page.Limit)
			assert.Equal(t, offset, page.Offset)
			assert.Equal(t, offset+2 < 5, page.HasMore, "offset %d", offset)
			assert.Len(t, page.Tasks, min(2, 5-offset))
			for _, task := range page.Tasks {
				assert.False(t, seen[task.ID], "task %s is on two pages", task.ID)
				seen[task.ID] = true
				if !newest.IsZero() {
					assert.False(t, task.UpdatedAt.After(newest), "tasks are listed newest first")
				}
				newest = task.UpdatedAt
			}
		}
		assert.Equal(t, all, seen)

		beyond, err := store.ListTasksPage(ctx, contractUser, TaskListFilter{Queue: "ops", Limit: 2, Offset: 9})
		require.NoError(t, err)
		assert.NotNil(t, beyond.Tasks)
		assert.Empty(t, beyond.Tasks)
		assert.Equal(t, int64(5), beyond.Total)
		assert.False(t, beyond.HasMore)

		defaults, err := store.ListTasksPage(ctx, contractUser, TaskListFilter{Offset: -3})
		require.NoError(t, err)
		assert.Equal(t, DefaultTaskListLimit, defaults.Limit)
		assert.Equal(t, 0, defaults.Offset)
		assert.Len(t, defaults.Tasks, 6)
		capped, err := store.ListTasksPage(ctx, contractUser, TaskListFilter{Limit: MaxTaskListLimit + 1})
		require.NoError(t, err)
		assert.Equal(t, MaxTaskListLimit, capped.Limit)

		claimed, _ := claimQueue(t, store, "mail", "worker")
		for name, tt := range map[string]struct {
			filter TaskListFilter
			want   int
		}{
			"by name":             {TaskListFilter{Name: " b "}, 3},
			"by queue and name":   {TaskListFilter{Queue: "ops", Name: "a"}, 2},
			"by status":           {TaskListFilter{Status: TaskStatusRunning}, 1},
			"by queue and status": {TaskListFilter{Queue: "ops", Status: TaskStatusRunning}, 0},
		} {
			tasks, err := store.ListTasks(ctx, contractUser, tt.filter)
			require.NoError(t, err, name)
			assert.Len(t, tasks, tt.want, name)
		}
		running, err := store.ListTasks(ctx, contractUser, TaskListFilter{Status: TaskStatusRunning})
		require.NoError(t, err)
		require.Len(t, running, 1)
		assert.Equal(t, claimed.ID, running[0].ID)

		theirs, err := store.ListTasksPage(ctx, contractUser+1, TaskListFilter{})
		require.NoError(t, err)
		require.Len(t, theirs.Tasks, 1)
		assert.Equal(t, foreign.ID, theirs.Tasks[0].ID)
		assert.Equal(t, int64(1), theirs.Total)
	})
}

func TestStoreContractListTaskEventsPage(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "events", UserID: contractUser})
		for i := 1; i <= 5; i++ {
			_, err := store.AppendTaskEvent(ctx, task.ID, fmt.Sprintf("e%d", i), map[string]any{"i": float64(i)})
			require.NoError(t, err)
		}

		tests := []struct {
			name       string
			filter     EventListFilter
			want       []string
			moreBefore bool
			moreAfter  bool
			limit      int
		}{
			{name: "latest page by default", want: []string{"e1", "e2", "e3", "e4", "e5"}, limit: DefaultEventListLimit},
			{name: "latest two", filter: EventListFilter{Limit: 2}, want: []string{"e4", "e5"}, moreBefore: true, limit: 2},
			{name: "before a cursor", filter: EventListFilter{BeforeSequence: 4, Limit: 2}, want: []string{"e2", "e3"}, moreBefore: true, moreAfter: true, limit: 2},
			{name: "before the second event", filter: EventListFilter{BeforeSequence: 2, Limit: 2}, want: []string{"e1"}, moreAfter: true, limit: 2},
			{name: "after a cursor", filter: EventListFilter{AfterSequence: 1, Limit: 2}, want: []string{"e2", "e3"}, moreBefore: true, moreAfter: true, limit: 2},
			{name: "after reaches the end", filter: EventListFilter{AfterSequence: 3, Limit: 5}, want: []string{"e4", "e5"}, moreBefore: true, limit: 5},
			{name: "after the last event", filter: EventListFilter{AfterSequence: 5}, want: []string{}, moreBefore: true, limit: DefaultEventListLimit},
			{name: "limit is capped", filter: EventListFilter{Limit: MaxEventListLimit + 1}, want: []string{"e1", "e2", "e3", "e4", "e5"}, limit: MaxEventListLimit},
		}
		for _, tt := range tests {
			page, err := store.ListTaskEventsPage(ctx, contractUser, task.ID, tt.filter)
			require.NoError(t, err, tt.name)
			assert.True(t, page.Found, tt.name)
			assert.Equal(t, TaskStatusQueued, page.Status, tt.name)
			assert.Equal(t, tt.want, eventNames(page.Events), tt.name)
			assert.Equal(t, tt.moreBefore, page.HasMoreBefore, tt.name)
			assert.Equal(t, tt.moreAfter, page.HasMoreAfter, tt.name)
			assert.Equal(t, tt.limit, page.Limit, tt.name)
			if len(page.Events) == 0 {
				assert.Zero(t, page.FirstSequence, tt.name)
				assert.Zero(t, page.LastSequence, tt.name)
				continue
			}
			assert.Equal(t, page.Events[0].Sequence, page.FirstSequence, tt.name)
			assert.Equal(t, page.Events[len(page.Events)-1].Sequence, page.LastSequence, tt.name)
		}

		tail, status, found, err := store.ListTaskEvents(ctx, contractUser, task.ID, 3)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, TaskStatusQueued, status)
		assert.Equal(t, []string{"e4", "e5"}, eventNames(tail))

		for name, lookup := range map[string]struct {
			userID int64
			taskID string
		}{"another owner": {contractUser + 1, task.ID}, "unknown task": {contractUser, "missing"}} {
			page, err := store.ListTaskEventsPage(ctx, lookup.userID, lookup.taskID, EventListFilter{})
			require.NoError(t, err, name)
			assert.False(t, page.Found, name)
			assert.Empty(t, page.Events, name)
			_, _, found, err := store.ListTaskEvents(ctx, lookup.userID, lookup.taskID, 0)
			require.NoError(t, err, name)
			assert.False(t, found, name)
		}
	})
}

func TestStoreContractTaskEventsAreSequencedAndKeyedOnce(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Queue: "chat", Name: "events", UserID: contractUser})
		other := mustSpawn(t, store, SpawnRequest{Queue: "chat", Name: "events", UserID: contractUser})

		first, err := store.AppendTaskEvent(ctx, task.ID, "started", map[string]any{"n": float64(1), "nested": map[string]any{"ok": true}})
		require.NoError(t, err)
		assert.Equal(t, Event{ID: first.ID, TaskID: task.ID, Queue: "chat", Name: "started", Sequence: 1, Payload: map[string]any{"n": float64(1), "nested": map[string]any{"ok": true}}, OccurredAt: first.OccurredAt}, first)
		assert.NotZero(t, first.ID)
		assert.False(t, first.OccurredAt.IsZero())
		elsewhere, err := store.AppendTaskEvent(ctx, other.ID, "started", nil)
		require.NoError(t, err)
		assert.Equal(t, int64(1), elsewhere.Sequence, "every task counts its own events")

		keyed, err := store.AppendTaskEventOnce(ctx, task.ID, "  key-1  ", "delta", map[string]any{"data": "a"})
		require.NoError(t, err)
		assert.Equal(t, int64(2), keyed.Sequence)
		assert.Equal(t, "key-1", keyed.EventKey)
		repeated, err := store.AppendTaskEventOnce(ctx, task.ID, "key-1", "delta", map[string]any{"data": "b"})
		require.NoError(t, err)
		assert.Equal(t, keyed, repeated, "a repeated key returns the first event")
		sameKeyElsewhere, err := store.AppendTaskEventOnce(ctx, other.ID, "key-1", "delta", nil)
		require.NoError(t, err)
		assert.NotEqual(t, keyed.ID, sameKeyElsewhere.ID, "a key is scoped to its task")

		_, err = store.AppendTaskEvent(ctx, "missing", "started", nil)
		require.ErrorIs(t, err, ErrTaskNotFound)
		_, err = store.AppendTaskEventOnce(ctx, "missing", "key", "started", nil)
		require.ErrorIs(t, err, ErrTaskNotFound)

		store = reopen()
		repeated, err = store.AppendTaskEventOnce(ctx, task.ID, "key-1", "delta", map[string]any{"data": "c"})
		require.NoError(t, err)
		assert.Equal(t, keyed, repeated, "a key survives a restart")
		next, err := store.AppendTaskEvent(ctx, task.ID, "finished", nil)
		require.NoError(t, err)
		assert.Equal(t, int64(3), next.Sequence, "sequences continue after a restart")
		assert.Greater(t, next.ID, keyed.ID)
		assert.Equal(t, []string{"started", "delta", "finished"}, eventNames(taskEvents(t, store, contractUser, task.ID)))
	})
}

func TestStoreContractConcurrentEventAppends(t *testing.T) {
	t.Parallel()
	const appends = 25
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "events", UserID: contractUser})
		errs := make([]error, 2*appends)
		keyed := make([]Event, appends)
		var wg sync.WaitGroup
		for i := range appends {
			wg.Go(func() {
				_, errs[i] = store.AppendTaskEvent(ctx, task.ID, "event", map[string]any{"i": i})
			})
			wg.Go(func() {
				keyed[i], errs[appends+i] = store.AppendTaskEventOnce(ctx, task.ID, "only-once", "keyed", map[string]any{"i": i})
			})
		}
		wg.Wait()

		for i, err := range errs {
			require.NoError(t, err, "append %d", i)
		}
		events := taskEvents(t, store, contractUser, task.ID)
		require.Len(t, events, appends+1)
		for i, event := range events {
			assert.Equal(t, int64(i+1), event.Sequence, "sequences are dense and unique")
		}
		require.Len(t, eventsNamed(events, "keyed"), 1)
		for i := range appends {
			assert.Equal(t, keyed[0].ID, keyed[i].ID, "every caller gets the one keyed event")
		}
	})
}

func TestStoreContractEmitEventWakesMatchingWaiters(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		parked := func(queue string, userID int64, eventName string) (Task, Wait) {
			task, run := spawnClaimed(t, store, SpawnRequest{Queue: queue, Name: "waiter", UserID: userID})
			wait := park(t, store, task, run, Wait{ID: "wait-" + task.ID, Kind: WaitKindEvent, EventName: eventName})
			require.Equal(t, TaskStatusWaiting, mustGetTask(t, store, userID, task.ID).Status)
			return task, wait
		}
		target, targetWait := parked("chat", contractUser, "go")
		otherOwner, otherOwnerWait := parked("chat", contractUser+1, "go")
		otherQueue, _ := parked("mail", contractUser, "go")
		otherEvent, _ := parked("chat", contractUser, "stop")

		event, err := store.EmitEvent(ctx, contractUser, " chat ", " go ", map[string]any{"answer": "yes"})
		require.NoError(t, err)
		assert.Equal(t, Event{ID: event.ID, Queue: "chat", Name: "go", Payload: map[string]any{"answer": "yes"}, OccurredAt: event.OccurredAt}, event)
		assert.NotZero(t, event.ID)

		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, target.ID).Status)
		assert.Equal(t, "fired", mustGetWait(t, store, targetWait.ID).Status)
		raw, found, err := store.GetCheckpoint(ctx, target.ID, EventCheckpointKey("go"))
		require.NoError(t, err)
		require.True(t, found, "the answer is stored for the next attempt")
		assert.JSONEq(t, `{"answer":"yes"}`, string(raw))

		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser+1, otherOwner.ID).Status)
		assert.Equal(t, "waiting", mustGetWait(t, store, otherOwnerWait.ID).Status)
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, otherQueue.ID).Status)
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, otherEvent.ID).Status)
		_, found, err = store.GetCheckpoint(ctx, otherEvent.ID, EventCheckpointKey("go"))
		require.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, taskEvents(t, store, contractUser, target.ID), "a queue event is not part of a task's own log")

		_, err = store.EmitEvent(ctx, contractUser, "", "nobody-waits", nil)
		require.NoError(t, err, "an event without waiters is still recorded")
	})
}

func TestStoreContractFireDueTimers(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		now := time.Now().UTC()
		parked := func(queue string, wait Wait) (Task, Wait) {
			task, run := spawnClaimed(t, store, SpawnRequest{Queue: queue, Name: "sleeper", UserID: contractUser})
			wait.ID = "wait-" + task.ID
			return task, park(t, store, task, run, wait)
		}
		soon, later := now.Add(time.Hour), now.Add(3*time.Hour)
		timer, timerWait := parked("timer", Wait{Kind: WaitKindTimer, WakeAt: &soon})
		timeout, timeoutWait := parked("timeout", Wait{Kind: WaitKindEvent, EventName: "answer", WakeAt: &soon})
		third, _ := parked("third", Wait{Kind: WaitKindTimer, WakeAt: &soon})
		late, lateWait := parked("late", Wait{Kind: WaitKindTimer, WakeAt: &later})
		forever, foreverWait := parked("forever", Wait{Kind: WaitKindEvent, EventName: "answer"})

		fired, err := store.FireDueTimers(ctx, now, 10)
		require.NoError(t, err)
		assert.Zero(t, fired, "nothing is due yet")

		fired, err = store.FireDueTimers(ctx, now.Add(2*time.Hour), 2)
		require.NoError(t, err)
		assert.Equal(t, 2, fired, "a pass fires at most its limit")
		fired, err = store.FireDueTimers(ctx, now.Add(2*time.Hour), 2)
		require.NoError(t, err)
		assert.Equal(t, 1, fired)
		fired, err = store.FireDueTimers(ctx, now.Add(2*time.Hour), 2)
		require.NoError(t, err)
		assert.Zero(t, fired, "a timer fires once")

		for _, task := range []Task{timer, timeout, third} {
			assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, task.ID).Status, "queue %s", task.Queue)
		}
		assert.Equal(t, "fired", mustGetWait(t, store, timerWait.ID).Status)
		assert.Equal(t, "fired", mustGetWait(t, store, timeoutWait.ID).Status, "an event wait with a deadline times out")
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, late.ID).Status)
		assert.Equal(t, "waiting", mustGetWait(t, store, lateWait.ID).Status)
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, forever.ID).Status)
		assert.Equal(t, "waiting", mustGetWait(t, store, foreverWait.ID).Status, "a wait without a deadline never times out")
	})
}

func TestStoreContractWakeChildWaits(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		child := mustSpawn(t, store, SpawnRequest{Queue: "child", Name: "child", UserID: contractUser})
		parent, parentRun := spawnClaimed(t, store, SpawnRequest{Queue: "parent", Name: "parent", UserID: contractUser})
		wait := park(t, store, parent, parentRun, Wait{ID: "wait-child", Kind: WaitKindChild, ChildTaskID: child.ID})
		bystander, bystanderRun := spawnClaimed(t, store, SpawnRequest{Queue: "bystander", Name: "parent", UserID: contractUser})
		park(t, store, bystander, bystanderRun, Wait{ID: "wait-other", Kind: WaitKindChild, ChildTaskID: "another-child"})

		require.NoError(t, store.WakeChildWaits(ctx, child.ID))
		assert.Equal(t, "fired", mustGetWait(t, store, wait.ID).Status)
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, parent.ID).Status)
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, bystander.ID).Status)

		require.NoError(t, store.WakeChildWaits(ctx, child.ID), "waking twice is harmless")
		require.NoError(t, store.WakeChildWaits(ctx, "missing"))
	})
}

func TestStoreContractMarkTaskWaiting(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "waiter", UserID: contractUser})
		_, err := store.CreateWait(ctx, Wait{ID: "wait-1", TaskID: task.ID, RunID: run.ID, Kind: WaitKindEvent, EventName: "one"})
		require.NoError(t, err)

		require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID))
		assert.Equal(t, TaskStatusWaiting, mustGetTask(t, store, contractUser, task.ID).Status)
		attempt, found := runRecord(t, store, run.ID)
		require.True(t, found)
		assert.Equal(t, RunStatusWaiting, attempt.Status)
		_, _, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker", time.Minute)
		require.NoError(t, err)
		assert.False(t, ok, "a parked task is not runnable")

		_, err = store.EmitEvent(ctx, contractUser, DefaultQueue, "one", nil)
		require.NoError(t, err)
		_, second := claimDefault(t, store, "worker")
		_, err = store.CreateWait(ctx, Wait{ID: "wait-2", TaskID: task.ID, RunID: second.ID, Kind: WaitKindEvent, EventName: "two"})
		require.NoError(t, err)
		_, err = store.EmitEvent(ctx, contractUser, DefaultQueue, "two", nil)
		require.NoError(t, err)

		// The answer arrived while the attempt was still running. Parking the
		// task now would lose the wake-up, so it is queued again instead.
		require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, second.ID))
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, task.ID).Status)
	})
}

func TestStoreContractQueueStats(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		stats, err := store.QueueStats(ctx)
		require.NoError(t, err)
		assert.Empty(t, stats)

		mustSpawn(t, store, SpawnRequest{Queue: "ops", Name: "queued", UserID: contractUser})
		mustSpawn(t, store, SpawnRequest{Queue: "ops", Name: "queued", UserID: contractUser + 1})
		finish := func(end func(Task, Run)) {
			task, run := spawnClaimed(t, store, SpawnRequest{Queue: "work", Name: "job", UserID: contractUser})
			end(task, run)
		}
		finish(func(Task, Run) {})
		finish(func(task Task, run Run) { require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID)) })
		finish(func(task Task, run Run) { require.NoError(t, store.CompleteTask(ctx, task.ID, run.ID, []byte(`{}`))) })
		finish(func(task Task, run Run) {
			require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{}`), "boom", time.Time{}))
		})
		finish(func(task Task, _ Run) { require.NoError(t, store.CancelTask(ctx, contractUser, task.ID)) })

		stats, err = store.QueueStats(ctx)
		require.NoError(t, err)
		assert.Equal(t, []QueueStats{
			{Queue: "ops", Queued: 2},
			{Queue: "work", Running: 1, Waiting: 1, Completed: 1, Failed: 1, Cancelled: 1},
		}, stats, "statistics cover every owner, ordered by queue")
	})
}

func TestStoreContractPruneTerminalTasks(t *testing.T) {
	t.Parallel()
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		completed, completedRun := spawnClaimed(t, store, SpawnRequest{Queue: "completed", Name: "job", UserID: contractUser, IdempotencyKey: "once"})
		_, err := store.SaveCheckpoint(ctx, completed.ID, "step", []byte(`{"ok":true}`))
		require.NoError(t, err)
		_, err = store.AppendTaskEvent(ctx, completed.ID, "progress", nil)
		require.NoError(t, err)
		ownWait, err := store.CreateWait(ctx, Wait{ID: "wait-own", TaskID: completed.ID, RunID: completedRun.ID, Kind: WaitKindEvent, EventName: "never"})
		require.NoError(t, err)
		require.NoError(t, store.CompleteTask(ctx, completed.ID, completedRun.ID, []byte(`{"ok":true}`)))
		failed, failedRun := spawnClaimed(t, store, SpawnRequest{Queue: "failed", Name: "job", UserID: contractUser})
		require.NoError(t, store.FailTask(ctx, failed.ID, failedRun.ID, []byte(`{}`), "boom", time.Time{}))
		cancelled := mustSpawn(t, store, SpawnRequest{Queue: "cancelled", Name: "job", UserID: contractUser})
		require.NoError(t, store.CancelTask(ctx, contractUser, cancelled.ID))
		queued := mustSpawn(t, store, SpawnRequest{Queue: "queued", Name: "job", UserID: contractUser})
		running, _ := spawnClaimed(t, store, SpawnRequest{Queue: "running", Name: "job", UserID: contractUser})
		parent, parentRun := spawnClaimed(t, store, SpawnRequest{Queue: "parent", Name: "job", UserID: contractUser})
		parentWait := park(t, store, parent, parentRun, Wait{ID: "wait-parent", Kind: WaitKindChild, ChildTaskID: completed.ID})

		removed, err := store.PruneTerminalTasks(ctx, time.Now().Add(-time.Hour))
		require.NoError(t, err)
		assert.Zero(t, removed, "tasks that finished after the cutoff stay")

		removed, err = store.PruneTerminalTasks(ctx, time.Now().Add(time.Hour))
		require.NoError(t, err)
		assert.Equal(t, int64(3), removed)
		for _, task := range []Task{completed, failed, cancelled} {
			_, found, err := store.GetTask(ctx, contractUser, task.ID)
			require.NoError(t, err)
			assert.False(t, found, "queue %s", task.Queue)
		}
		for _, task := range []Task{queued, running, parent} {
			_, found, err := store.GetTask(ctx, contractUser, task.ID)
			require.NoError(t, err)
			assert.True(t, found, "unfinished work is never pruned: queue %s", task.Queue)
		}
		_, found, err := store.GetCheckpoint(ctx, completed.ID, "step")
		require.NoError(t, err)
		assert.False(t, found, "checkpoints go with their task")
		_, _, found, err = store.ListTaskEvents(ctx, contractUser, completed.ID, 0)
		require.NoError(t, err)
		assert.False(t, found)
		_, found, err = store.GetWait(ctx, ownWait.ID)
		require.NoError(t, err)
		assert.False(t, found, "waits go with their task")
		_, found, err = store.GetWait(ctx, parentWait.ID)
		require.NoError(t, err)
		assert.False(t, found, "a wait for a pruned child is removed as well")
		_, found = runRecord(t, store, completedRun.ID)
		assert.False(t, found, "attempts go with their task")

		mustSpawn(t, store, SpawnRequest{Queue: "completed", Name: "job", UserID: contractUser, IdempotencyKey: "once"})
		removed, err = store.PruneTerminalTasks(ctx, time.Now().Add(time.Hour))
		require.NoError(t, err)
		assert.Zero(t, removed)
	})
}

// A restart must not lose or reinterpret anything a client can read back, and
// work claimed before it must still be owned by the same attempt afterwards.
func TestStoreContractStateSurvivesReopen(t *testing.T) {
	t.Parallel()
	eachReopenableStore(t, func(t *testing.T, store Store, reopen func() Store) {
		ctx := t.Context()
		availableAt := time.Now().UTC().Add(time.Hour)
		queued := mustSpawn(t, store, SpawnRequest{
			Queue: "queued", Name: "job", UserID: contractUser, IdempotencyKey: "key",
			Params: map[string]any{"text": "hello", "list": []any{float64(1), "two"}}, Headers: map[string]any{"trace": "abc"},
			ParentTaskID: "parent-task", ParentRunID: "parent-run",
			RetryPolicy: RetryPolicy{MaxAttempts: 4, Backoff: "exponential", BaseDelaySeconds: 2, MaxDelaySeconds: 30}, AvailableAt: availableAt,
		})
		running, runningRun := spawnClaimed(t, store, SpawnRequest{Queue: "running", Name: "job", UserID: contractUser})
		_, err := store.SaveCheckpoint(ctx, running.ID, "step", []byte(`{"n":1}`))
		require.NoError(t, err)
		_, err = store.AppendTaskEventOnce(ctx, running.ID, "key-1", "progress", map[string]any{"pct": float64(50)})
		require.NoError(t, err)
		waiting, waitingRun := spawnClaimed(t, store, SpawnRequest{Queue: "waiting", Name: "job", UserID: contractUser})
		wakeAt := time.Now().UTC().Add(2 * time.Hour)
		wait := park(t, store, waiting, waitingRun, Wait{ID: "wait-1", Kind: WaitKindEvent, EventName: "answer", WakeAt: &wakeAt})
		completed, completedRun := spawnClaimed(t, store, SpawnRequest{Queue: "completed", Name: "job", UserID: contractUser})
		require.NoError(t, store.CompleteTask(ctx, completed.ID, completedRun.ID, []byte(`{"answer":42}`)))
		failed, failedRun := spawnClaimed(t, store, SpawnRequest{Queue: "failed", Name: "job", UserID: contractUser})
		require.NoError(t, store.FailTask(ctx, failed.ID, failedRun.ID, []byte(`{"error":"boom"}`), "boom", time.Time{}))
		cancelled := mustSpawn(t, store, SpawnRequest{Queue: "cancelled", Name: "job", UserID: contractUser})
		require.NoError(t, store.CancelTask(ctx, contractUser, cancelled.ID))

		type snapshot struct {
			tasks  map[string]Task
			events map[string][]Event
			wait   Wait
			stats  []QueueStats
		}
		ids := []string{queued.ID, running.ID, waiting.ID, completed.ID, failed.ID, cancelled.ID}
		read := func(store Store) snapshot {
			snap := snapshot{tasks: map[string]Task{}, events: map[string][]Event{}, wait: mustGetWait(t, store, wait.ID)}
			for _, id := range ids {
				snap.tasks[id] = mustGetTask(t, store, contractUser, id)
				snap.events[id] = taskEvents(t, store, contractUser, id)
			}
			stats, err := store.QueueStats(ctx)
			require.NoError(t, err)
			snap.stats = stats
			return snap
		}
		before := read(store)
		assert.Equal(t, queued, before.tasks[queued.ID])
		assert.True(t, availableAt.Equal(before.tasks[queued.ID].AvailableAt))
		assert.JSONEq(t, `{"answer":42}`, string(before.tasks[completed.ID].Result))

		store = reopen()
		assert.Equal(t, before, read(store))

		require.NoError(t, store.CompleteTask(ctx, running.ID, runningRun.ID, []byte(`{"done":true}`)), "the attempt claimed before the restart still owns its task")
		saved, err := store.SaveCheckpoint(ctx, running.ID, "step", []byte(`{"n":2}`))
		require.NoError(t, err)
		assert.JSONEq(t, `{"n":1}`, string(saved))
		_, err = store.EmitEvent(ctx, contractUser, "waiting", "answer", map[string]any{"ok": true})
		require.NoError(t, err)
		assert.Equal(t, TaskStatusQueued, mustGetTask(t, store, contractUser, waiting.ID).Status, "a wait registered before the restart still wakes its task")
	})
}

// A handler that survives its own cancellation or expiry is covered for
// completion by completion_test.go. This is the same life cycle seen from a
// second client: it must observe every step the first one took.
func TestStoreContractClientsShareOneView(t *testing.T) {
	t.Parallel()
	eachConcurrentStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		writer, reader := NewClient(store), NewClient(store)
		spawned, err := writer.Spawn(ctx, SpawnRequest{Name: "shared", UserID: contractUser})
		require.NoError(t, err)

		waitCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		type outcome struct {
			snapshot *ResultSnapshot
			err      error
		}
		done := make(chan outcome, 1)
		go func() {
			snapshot, err := reader.AwaitResult(waitCtx, contractUser, spawned.TaskID, time.Millisecond)
			done <- outcome{snapshot, err}
		}()

		_, run := claimDefault(t, store, "worker")
		require.NoError(t, store.CompleteTask(ctx, spawned.TaskID, run.ID, []byte(`{"answer":42}`)))
		result := <-done
		require.NoError(t, result.err)
		assert.Equal(t, TaskStatusCompleted, result.snapshot.State)
		var decoded map[string]int
		require.NoError(t, result.snapshot.DecodeResult(&decoded))
		assert.Equal(t, map[string]int{"answer": 42}, decoded)
		raw, err := json.Marshal(result.snapshot)
		require.NoError(t, err)
		assert.JSONEq(t, fmt.Sprintf(`{"task_id":%q,"state":"completed","result":{"answer":42}}`, spawned.TaskID), string(raw))
	})
}

func TestLocalActivity(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		counter, ok := store.(interface {
			Activity(context.Context, int64, string, string, string) (OwnerActivity, error)
		})
		require.True(t, ok)
		req := SpawnRequest{Queue: "chat", Name: "root", UserID: contractUser}
		ctx := t.Context()
		parent, run := spawnClaimed(t, store, req)
		child := req
		child.ParentTaskID = parent.ID
		mustSpawn(t, store, child)
		mustSpawn(t, store, SpawnRequest{Queue: "chat", Name: "other", UserID: contractUser})
		foreign := req
		foreign.UserID++
		mustSpawn(t, store, foreign)
		check := func(n, pending, queued, running, waiting int64) {
			t.Helper()
			got, err := counter.Activity(ctx, contractUser, "chat", "root", "input_answer.")
			require.NoError(t, err)
			require.Equal(t, OwnerActivity{Tasks: n, PendingEvents: pending, Queued: queued, Running: running, Waiting: waiting}, got)
		}
		check(1, 0, 2, 1, 0)
		for _, name := range []string{"input_answer.1", "inputXanswer.2", "input_answer.3", "another"} {
			_, err := store.CreateWait(ctx, Wait{ID: name, TaskID: parent.ID, RunID: run.ID, Kind: WaitKindEvent, EventName: name, Status: "waiting"})
			require.NoError(t, err)
		}
		check(1, 2, 2, 1, 0)
		require.NoError(t, store.MarkTaskWaiting(ctx, parent.ID, run.ID))
		check(1, 2, 2, 0, 1)
		_, err := store.EmitEvent(ctx, contractUser, "chat", "input_answer.3", map[string]any{})
		require.NoError(t, err)
		check(1, 1, 3, 0, 0)
		require.NoError(t, store.CancelTask(ctx, contractUser, parent.ID))
		// Cancelling the root also cancels the queued child.
		check(0, 0, 1, 0, 0)
		mustSpawn(t, store, req)
		check(1, 0, 2, 0, 0)
		stop, cancel := context.WithCancel(ctx)
		cancel()
		_, err = counter.Activity(stop, contractUser, "chat", "root", "input_answer.")
		require.ErrorIs(t, err, context.Canceled)
	})
}
