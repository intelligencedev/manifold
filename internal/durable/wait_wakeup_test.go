package durable

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A wake-up delivered while the task is still "running" fires its wait but
// cannot requeue the task. MarkTaskWaiting must notice and requeue rather than
// park the task, otherwise the run is stranded forever.
func TestSQLiteMarkTaskWaitingRequeuesWakeupDeliveredWhileRunning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { _ = db.Close() })
	client := NewClient(store)

	if _, err := client.Spawn(ctx, SpawnRequest{Name: "chat", UserID: 7}); err != nil {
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

	// Answer arrives before the worker has unwound to MarkTaskWaiting.
	if _, err := client.EmitEvent(ctx, 7, DefaultQueue, "chat.input_answer.req-1", map[string]any{"answer": "approve"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if err := store.MarkTaskWaiting(ctx, task.ID, run.ID); err != nil {
		t.Fatalf("mark waiting: %v", err)
	}

	if _, _, claimed, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute); err != nil || !claimed {
		after, _, _ := store.GetTask(ctx, 7, task.ID)
		t.Fatalf("task not requeued after answer: claimed=%v err=%v status=%q", claimed, err, after.Status)
	}
}

// Suspending again with no wake-up in flight must still park the task, so a
// requeued run cannot spin.
func TestSQLiteMarkTaskWaitingParksWhenNoWakeupArrived(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { _ = db.Close() })
	client := NewClient(store)

	if _, err := client.Spawn(ctx, SpawnRequest{Name: "chat", UserID: 7}); err != nil {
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
	if _, err := client.EmitEvent(ctx, 7, DefaultQueue, "chat.input_answer.req-1", map[string]any{"answer": "approve"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if err := store.MarkTaskWaiting(ctx, task.ID, run.ID); err != nil {
		t.Fatalf("mark waiting: %v", err)
	}

	// Second attempt: consumes the answer, then waits on a fresh request that
	// nobody has answered yet.
	task2, run2, ok, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute)
	if err != nil || !ok {
		t.Fatalf("second claim ok=%v err=%v", ok, err)
	}
	runCtx2 := WithTaskContext(ctx, TaskContext{Task: task2, Run: run2, Store: store, Client: client})
	if _, err := AwaitEvent[map[string]any](runCtx2, "chat.input_answer.req-2", 0); err != ErrSuspended {
		t.Fatalf("second AwaitEvent = %v, want ErrSuspended", err)
	}
	if err := store.MarkTaskWaiting(ctx, task2.ID, run2.ID); err != nil {
		t.Fatalf("second mark waiting: %v", err)
	}
	parked, _, _ := store.GetTask(ctx, 7, task.ID)
	if parked.Status != TaskStatusWaiting {
		t.Fatalf("task status = %q, want %q", parked.Status, TaskStatusWaiting)
	}
	if _, _, claimed, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute); err != nil || claimed {
		t.Fatalf("stale wait requeued the task: claimed=%v err=%v", claimed, err)
	}
}

func TestMemoryStoreMarkTaskWaitingRequeuesWakeupDeliveredWhileRunning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := NewMemoryStore()
	client := NewClient(store)

	if _, err := client.Spawn(ctx, SpawnRequest{Name: "chat", UserID: 7}); err != nil {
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
	if _, err := client.EmitEvent(ctx, 7, DefaultQueue, "chat.input_answer.req-1", map[string]any{"answer": "approve"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if err := store.MarkTaskWaiting(ctx, task.ID, run.ID); err != nil {
		t.Fatalf("mark waiting: %v", err)
	}
	if _, _, claimed, err := store.ClaimNext(ctx, []string{DefaultQueue}, "worker-1", time.Minute); err != nil || !claimed {
		after, _, _ := store.GetTask(ctx, 7, task.ID)
		t.Fatalf("task not requeued after answer: claimed=%v err=%v status=%q", claimed, err, after.Status)
	}
}

// End-to-end: a handler that asks for two approvals must finish even when both
// answers are submitted while the task is still executing, which is what the
// chat UI does when several commands need approval at once.
func TestWorkerResumesWhenApprovalsAnsweredWhileRunning(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	store, db := newSQLiteDurableStore(t, t.TempDir()+"/durable.db")
	t.Cleanup(func() { _ = db.Close() })
	client := NewClient(store)
	registry := NewRegistry()

	var mu sync.Mutex
	answered := map[string]bool{}
	completed := make(chan struct{})
	var completeOnce sync.Once

	registry.Register(DefaultQueue, "approvals", func(ctx context.Context, _ map[string]any) (map[string]any, error) {
		for _, requestID := range []string{"req-1", "req-2"} {
			eventName := "chat.input_answer." + requestID
			resp, err := AwaitEvent[map[string]any](ctx, eventName, 0)
			if err != nil {
				// Answer the request the first time we suspend on it, while the
				// task is still "running" -- the lost wake-up window.
				mu.Lock()
				alreadyAnswered := answered[requestID]
				answered[requestID] = true
				mu.Unlock()
				if !alreadyAnswered && err == ErrSuspended {
					if _, emitErr := client.EmitEvent(ctx, 7, DefaultQueue, eventName, map[string]any{"answer": "approve"}); emitErr != nil {
						t.Errorf("emit %s: %v", eventName, emitErr)
					}
				}
				return nil, err
			}
			if resp["answer"] != "approve" {
				t.Errorf("%s answer = %v, want approve", requestID, resp["answer"])
			}
		}
		completeOnce.Do(func() { close(completed) })
		return map[string]any{"ok": true}, nil
	})

	worker := NewWorker(store, client, registry, WorkerOptions{PollInterval: 10 * time.Millisecond, Lease: time.Minute})
	worker.Start(ctx)
	t.Cleanup(func() { _ = worker.Close() })

	if _, err := client.Spawn(ctx, SpawnRequest{Name: "approvals", UserID: 7}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	select {
	case <-completed:
	case <-ctx.Done():
		t.Fatal("run stranded: approvals answered while running never resumed the task")
	}
}
