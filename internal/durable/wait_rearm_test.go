package durable

import (
	"context"
	"testing"
	"time"
)

// Cancelling a run marks its waits "cancelled". Retrying replays the handler,
// which re-registers the same wait -- but EmitEvent only wakes waits in
// "waiting", so a stale cancelled wait leaves the retried run unanswerable
// forever. This is what strands a chat run whose approval prompt was cancelled
// and then resumed.
func TestCreateWaitReArmsCancelledWaitOnRetry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { _ = db.Close() })
	assertWaitReArmedAfterCancel(t, ctx, store)
}

func TestMemoryCreateWaitReArmsCancelledWaitOnRetry(t *testing.T) {
	t.Parallel()
	assertWaitReArmedAfterCancel(t, context.Background(), NewMemoryStore())
}

func assertWaitReArmedAfterCancel(t *testing.T, ctx context.Context, store Store) {
	t.Helper()
	client := NewClient(store)

	spawned, err := client.Spawn(ctx, SpawnRequest{Name: "chat", UserID: 7})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	task, run, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim ok=%v err=%v", ok, err)
	}
	runCtx := WithTaskContext(ctx, TaskContext{Task: task, Run: run, Store: store, Client: client})
	if _, err := AwaitEvent[map[string]any](runCtx, "chat.input_answer.req-1", 0); err != ErrSuspended {
		t.Fatalf("AwaitEvent = %v, want ErrSuspended", err)
	}
	if err := store.MarkTaskWaiting(ctx, task.ID, run.ID); err != nil {
		t.Fatalf("mark waiting: %v", err)
	}

	// User cancels the run, then resumes it.
	if err := store.CancelTask(ctx, 7, task.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := store.RetryTask(ctx, 7, task.ID, false); err != nil {
		t.Fatalf("retry: %v", err)
	}
	retried, retriedRun, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim after retry ok=%v err=%v", ok, err)
	}

	// The replayed attempt re-registers the same wait and suspends again.
	retryCtx := WithTaskContext(ctx, TaskContext{Task: retried, Run: retriedRun, Store: store, Client: client})
	if _, err := AwaitEvent[map[string]any](retryCtx, "chat.input_answer.req-1", 0); err != ErrSuspended {
		t.Fatalf("AwaitEvent after retry = %v, want ErrSuspended", err)
	}
	if err := store.MarkTaskWaiting(ctx, retried.ID, retriedRun.ID); err != nil {
		t.Fatalf("mark waiting after retry: %v", err)
	}

	// Answering must now wake the run.
	if _, err := client.EmitEvent(ctx, 7, DefaultQueue, "chat.input_answer.req-1", map[string]any{"answer": "approve"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if _, _, claimed, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute); err != nil || !claimed {
		after, _, _ := store.GetTask(ctx, 7, spawned.TaskID)
		t.Fatalf("answer did not wake the retried run: claimed=%v err=%v status=%q", claimed, err, after.Status)
	}
}
