package durable

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file pin what each store does today where the memory
// store and SQLite disagree. They describe; they do not endorse. Every one of
// them has a row in README.md, which says which task settles the difference.

// perStore picks the expectation for the store under test. Each use marks a
// place where the two stores disagree.
func perStore[T any](t *testing.T, store Store, memory, sqlite T) T {
	t.Helper()
	switch store.(type) {
	case *MemoryStore:
		return memory
	case *SQLiteStore:
		return sqlite
	default:
		t.Fatalf("unsupported store %T", store)
		panic("unreachable")
	}
}

func TestStoreDifferenceClaimOrder(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		for i := 1; i <= 10; i++ {
			mustSpawn(t, store, SpawnRequest{Queue: "many", Name: fmt.Sprintf("task %d", i), UserID: contractUser})
		}
		first, _ := claimQueue(t, store, "many", "worker")
		assert.Equal(t, "task 1", first.Name)
		second, _ := claimQueue(t, store, "many", "worker")
		assert.Equal(t, perStore(t, store, "task 10", "task 2"), second.Name,
			"memory compares ids as text, so the tenth task of a store overtakes the second")

		now := time.Now().UTC()
		mustSpawn(t, store, SpawnRequest{Queue: "due", Name: "spawned first, due later", UserID: contractUser, AvailableAt: now.Add(-time.Minute)})
		mustSpawn(t, store, SpawnRequest{Queue: "due", Name: "spawned second, due earlier", UserID: contractUser, AvailableAt: now.Add(-time.Hour)})
		first, _ = claimQueue(t, store, "due", "worker")
		assert.Equal(t, perStore(t, store, "spawned first, due later", "spawned second, due earlier"), first.Name,
			"memory hands out tasks by id, SQLite by the time they became runnable")
	})
}

func TestStoreDifferenceEmitEventOverAnExistingAnswer(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "waiter", UserID: contractUser})
		_, err := store.SaveCheckpoint(ctx, task.ID, EventCheckpointKey("go"), []byte(`{"answer":"old"}`))
		require.NoError(t, err)
		park(t, store, task, run, Wait{ID: "wait-1", Kind: WaitKindEvent, EventName: "go"})

		_, err = store.EmitEvent(ctx, contractUser, DefaultQueue, "go", map[string]any{"answer": "new"})
		require.NoError(t, err)

		raw, found, err := store.GetCheckpoint(ctx, task.ID, EventCheckpointKey("go"))
		require.NoError(t, err)
		require.True(t, found)
		assert.JSONEq(t, perStore(t, store, `{"answer":"new"}`, `{"answer":"old"}`), string(raw),
			"memory replaces a stored answer, SQLite keeps the first")
	})
}

func TestStoreDifferenceEmptyValues(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		emptyMap := perStore(t, store, map[string]any(nil), map[string]any{})

		task, run := spawnClaimed(t, store, SpawnRequest{Name: "waiter", UserID: contractUser})
		assert.Equal(t, emptyMap, task.Params, "a task without params")
		assert.Equal(t, emptyMap, task.Headers, "a task without headers")
		appended, err := store.AppendTaskEvent(ctx, task.ID, "empty", nil)
		require.NoError(t, err)
		assert.Equal(t, emptyMap, appended.Payload, "an event without payload")
		saved, err := store.SaveCheckpoint(ctx, task.ID, "empty", nil)
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, "", "{}"), string(saved), "a checkpoint without value")

		park(t, store, task, run, Wait{ID: "wait-1", Kind: WaitKindEvent, EventName: "go"})
		emitted, err := store.EmitEvent(ctx, contractUser, DefaultQueue, "go", nil)
		require.NoError(t, err)
		assert.Equal(t, emptyMap, emitted.Payload, "a queue event without payload")
		raw, found, err := store.GetCheckpoint(ctx, task.ID, EventCheckpointKey("go"))
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, perStore(t, store, "null", "{}"), string(raw), "the answer stored for an event without payload")
	})
}

// A wake-up can arrive while the task it is meant for is still running: the
// handler registered the wait and has not returned yet. SQLite leaves such a
// task alone and lets MarkTaskWaiting queue it. Memory queues it at once, which
// lets a second worker claim it while the first attempt is still at work.
func TestStoreDifferenceWakeOfARunningTask(t *testing.T) {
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
				assert.Equal(t, perStore(t, store, TaskStatusQueued, TaskStatusRunning), mustGetTask(t, store, contractUser, task.ID).Status)
				_, _, claimedAgain, err := store.ClaimNext(ctx, []string{DefaultQueue}, "second", time.Minute)
				require.NoError(t, err)
				assert.Equal(t, perStore(t, store, true, false), claimedAgain, "a second worker gets the task while the first attempt is still live")
			})
		})
	}
}

func TestStoreDifferenceFailTask(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "flaky", UserID: contractUser})
		require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{"error":"one"}`), "one", time.Now()))

		queued := mustGetTask(t, store, contractUser, task.ID)
		require.Equal(t, TaskStatusQueued, queued.Status)
		assert.Equal(t, perStore(t, store, "", "one"), queued.Error, "only SQLite shows the last error of a task that will be retried")
		assert.Equal(t, perStore(t, store, "", `{"error":"one"}`), string(queued.Failure))

		_, second := claimDefault(t, store, "worker")
		require.NoError(t, store.CompleteTask(ctx, task.ID, second.ID, []byte(`{"ok":true}`)))
		completed := mustGetTask(t, store, contractUser, task.ID)
		assert.Equal(t, perStore(t, store, "", "one"), completed.Error, "and SQLite still shows it after the retry succeeded")
		assert.Equal(t, perStore(t, store, "", `{"error":"one"}`), string(completed.Failure))

		err := store.FailTask(ctx, "missing", run.ID, nil, "boom", time.Time{})
		assert.ErrorIs(t, err, perStore(t, store, ErrTaskNotFound, sql.ErrNoRows), "a missing task is reported with a store-specific error")
	})
}

func TestStoreDifferenceMarkTaskWaitingOfAnUnknownTask(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		require.NoError(t, store.MarkTaskWaiting(ctx, "missing", "missing-run"))

		invented, found, err := store.GetTask(ctx, 0, "missing")
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, true, false), found, "memory invents a record for the unknown task")
		assert.Equal(t, perStore(t, store, TaskStatusWaiting, TaskStatus("")), invented.Status)
		_, found = runRecord(t, store, "missing-run")
		assert.Equal(t, perStore(t, store, true, false), found, "and one for the unknown attempt")
	})
}

func TestStoreDifferenceTerminalEvents(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		completed, run := spawnClaimed(t, store, SpawnRequest{Queue: "completed", Name: "job", UserID: contractUser})
		require.NoError(t, store.CompleteTask(ctx, completed.ID, run.ID, []byte(`{"answer":42}`)))
		events := taskEvents(t, store, contractUser, completed.ID)
		assert.Equal(t, perStore(t, store, []string{}, []string{"task_completed"}), eventNames(events), "only SQLite records a completion")
		if len(events) == 1 {
			assert.Equal(t, map[string]any{"result": map[string]any{"answer": float64(42)}}, events[0].Payload)
		}

		cancelled := mustSpawn(t, store, SpawnRequest{Queue: "cancelled", Name: "job", UserID: contractUser})
		require.NoError(t, store.CancelTask(ctx, contractUser, cancelled.ID))
		events = taskEvents(t, store, contractUser, cancelled.ID)
		assert.Equal(t, perStore(t, store, []string{}, []string{"task_cancelled"}), eventNames(events), "only SQLite records a cancellation")
		if len(events) == 1 {
			assert.Equal(t, map[string]any{"status": "cancelled"}, events[0].Payload)
		}

		again, err := store.CancelTaskTree(ctx, contractUser, cancelled.ID)
		require.NoError(t, err)
		assert.Equal(t, []string{cancelled.ID}, again, "both stores cancel a cancelled task once more")
		assert.Equal(t, perStore(t, store, []string{}, []string{"task_cancelled", "task_cancelled"}),
			eventNames(taskEvents(t, store, contractUser, cancelled.ID)), "and SQLite records that as a second cancellation")
	})
}

func TestStoreDifferenceFireDueTimersWithoutLimit(t *testing.T) {
	t.Parallel()
	const waits = 101
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "sleeper", UserID: contractUser})
		wakeAt := time.Now().UTC().Add(-time.Minute)
		for i := range waits {
			_, err := store.CreateWait(ctx, Wait{ID: fmt.Sprintf("wait-%d", i), TaskID: task.ID, RunID: run.ID, Kind: WaitKindTimer, WakeAt: &wakeAt})
			require.NoError(t, err)
		}

		fired, err := store.FireDueTimers(ctx, time.Now(), 0)
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, waits, 100), fired, "a limit of zero means no limit in memory and one hundred in SQLite")
	})
}

func TestStoreDifferenceClaimNextAndItsQueueArgument(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		queues := []string{" mail ", ""}
		_, _, _, err := store.ClaimNext(t.Context(), queues, "worker", time.Minute)
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, []string{" mail ", ""}, []string{"mail", DefaultQueue}), queues,
			"SQLite normalizes the caller's slice in place")
	})
}

func TestStoreDifferenceHeartbeatOfAnUnknownAttempt(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		task, _ := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		err := store.Heartbeat(t.Context(), task.ID, "missing-run", "worker", time.Now().Add(time.Minute))
		if _, memory := store.(*MemoryStore); memory {
			assert.ErrorIs(t, err, ErrTaskNotFound)
			return
		}
		assert.NoError(t, err, "SQLite does not look at how many attempts a renewal touched")
	})
}

func TestStoreDifferenceTrimmedArguments(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "job", UserID: contractUser})

		event, err := store.AppendTaskEvent(ctx, task.ID, "  spaced  ", nil)
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, "  spaced  ", "spaced"), event.Name, "only SQLite trims an event name")
		_, found, err := store.GetTask(ctx, contractUser, " "+task.ID+" ")
		require.NoError(t, err)
		assert.Equal(t, perStore(t, store, false, true), found, "only SQLite trims a task id")
	})
}

func TestStoreDifferenceOffsetBeyondTheLastTask(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		mustSpawn(t, store, SpawnRequest{Name: "job", UserID: contractUser})
		mustSpawn(t, store, SpawnRequest{Name: "job", UserID: contractUser})

		page, err := store.ListTasksPage(t.Context(), contractUser, TaskListFilter{Offset: 9})
		require.NoError(t, err)
		assert.Empty(t, page.Tasks)
		assert.Equal(t, perStore(t, store, 2, 9), page.Offset, "memory reports the offset it clamped to, SQLite the one it was given")
	})
}

func TestStoreDifferenceCheckpointOfAnUnknownTask(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		_, err := store.SaveCheckpoint(t.Context(), "missing", "step", []byte(`{}`))
		if _, memory := store.(*MemoryStore); memory {
			assert.NoError(t, err, "memory keeps a checkpoint for a task it does not have")
			return
		}
		assert.Error(t, err, "SQLite refuses it through its foreign key")
	})
}

// The memory store never looks at the context. SQLite does, so a write that a
// worker issues while it shuts down is lost there and applied in memory.
func TestStoreDifferenceWriteWithACancelledContext(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		task, run := spawnClaimed(t, store, SpawnRequest{Name: "probe", UserID: contractUser})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := store.CompleteTask(ctx, task.ID, run.ID, []byte(`{}`))

		if _, memory := store.(*MemoryStore); memory {
			assert.NoError(t, err)
		} else {
			assert.ErrorIs(t, err, context.Canceled)
		}
		assert.Equal(t, perStore(t, store, TaskStatusCompleted, TaskStatusRunning), mustGetTask(t, store, contractUser, task.ID).Status)
	})
}

// SQLite stores a time as RFC 3339 text with as many fractional digits as the
// value needs and compares it as text. Within one second a value without a
// fraction therefore sorts after every value with one. This is not a difference
// in policy, but it is why SQLite's ordering and expiry are only exact to the
// second.
func TestSQLiteStoreComparesTimesAsText(t *testing.T) {
	t.Parallel()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	second := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	mustSpawn(t, store, SpawnRequest{Name: "due on the second", UserID: contractUser, AvailableAt: second})
	mustSpawn(t, store, SpawnRequest{Name: "due half a second later", UserID: contractUser, AvailableAt: second.Add(500 * time.Millisecond)})

	first, _ := claimDefault(t, store, "worker")

	assert.Equal(t, "due half a second later", first.Name)
}
