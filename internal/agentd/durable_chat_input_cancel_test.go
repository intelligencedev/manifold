package agentd

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/durable"
)

func spawnDurableChatTestRun(t *testing.T, store durable.Store) (*app, durable.Task) {
	t.Helper()
	ctx := context.Background()
	client := durable.NewClient(store)
	spawned, err := client.Spawn(ctx, durable.SpawnRequest{Queue: durableChatQueue, Name: durableChatRunTaskName, UserID: systemUserID})
	if err != nil {
		t.Fatalf("spawn chat run: %v", err)
	}
	task, found, err := store.GetTask(ctx, systemUserID, spawned.TaskID)
	if err != nil || !found {
		t.Fatalf("get task found=%v err=%v", found, err)
	}
	return &app{durableStore: store, durableClient: client}, task
}

func recordChatInputRequest(t *testing.T, store durable.Store, taskID, requestID string) {
	t.Helper()
	payload := inputRequestEventPayload(inputrequest.Request{ID: requestID, Question: "Approve command execution: ls"}, "session-1", taskID)
	if _, err := store.AppendTaskEventOnce(context.Background(), taskID, "event:"+requestID, "chat.input_request", map[string]any{"event": payload}); err != nil {
		t.Fatalf("append input_request: %v", err)
	}
}

func cancelledChatRequestIDs(t *testing.T, store durable.Store, taskID string) []string {
	t.Helper()
	events, _, found, err := store.ListTaskEvents(context.Background(), systemUserID, taskID, 0)
	if err != nil || !found {
		t.Fatalf("list events found=%v err=%v", found, err)
	}
	ids := []string{}
	for _, event := range events {
		payload, ok := durableChatEventPayload(event)
		if !ok || durableChatPayloadString(payload, "type") != "input_request_cancelled" {
			continue
		}
		ids = append(ids, durableChatPayloadString(payload, "request_id"))
	}
	return ids
}

func TestCancelOpenDurableChatInputRequestsClosesUnansweredPrompts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	recordChatInputRequest(t, store, task.ID, "req-answered")
	recordChatInputRequest(t, store, task.ID, "req-open")
	answer, _ := json.Marshal(map[string]any{"answer": "approve"})
	if _, err := store.SaveCheckpoint(ctx, task.ID, durable.EventCheckpointKey(durableChatInputAnswerEvent("req-answered")), answer); err != nil {
		t.Fatalf("save answer checkpoint: %v", err)
	}

	app.cancelOpenDurableChatInputRequests(ctx, systemUserID, task.ID, "Run cancelled")

	got := cancelledChatRequestIDs(t, store, task.ID)
	if len(got) != 1 || got[0] != "req-open" {
		t.Fatalf("cancelled request ids = %v, want [req-open]", got)
	}
}

func TestCancelOpenDurableChatInputRequestsIsIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	recordChatInputRequest(t, store, task.ID, "req-open")
	app.cancelOpenDurableChatInputRequests(ctx, systemUserID, task.ID, "Run cancelled")
	app.cancelOpenDurableChatInputRequests(ctx, systemUserID, task.ID, "Run failed")

	if got := cancelledChatRequestIDs(t, store, task.ID); len(got) != 1 {
		t.Fatalf("cancelled request ids = %v, want a single entry", got)
	}
}

func TestCancelDurableTaskClosesOpenChatInputRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	recordChatInputRequest(t, store, task.ID, "req-open")
	if err := app.cancelDurableTask(ctx, systemUserID, task.ID); err != nil {
		t.Fatalf("cancel durable task: %v", err)
	}

	got := cancelledChatRequestIDs(t, store, task.ID)
	if len(got) != 1 || got[0] != "req-open" {
		t.Fatalf("cancelled request ids = %v, want [req-open]", got)
	}
}

// A cancelled prompt must be re-emitted when the run is retried, otherwise the
// card stays "Request cancelled" with no way to answer it.
func TestDurableChatEventWriterReplaysCancelledInputRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)

	request := inputrequest.Request{ID: "req-open", Question: "Approve command execution: ls"}
	_, run, ok, err := store.ClaimNext(ctx, []string{task.Queue}, "worker", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim: %v, %v", ok, err)
	}
	taskCtx := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Store: store, Client: app.durableClient})

	writer := newDurableChatEventWriter(taskCtx, task.ID, "session-1")
	writer.write(inputRequestEventPayload(request, "session-1", task.ID))
	if got := len(chatInputRequestEvents(t, store, task.ID, "req-open")); got != 1 {
		t.Fatalf("input_request events after first pass = %d, want 1", got)
	}

	// Replaying without a cancellation must not duplicate the prompt.
	replay := newDurableChatEventWriter(taskCtx, task.ID, "session-1")
	replay.write(inputRequestEventPayload(request, "session-1", task.ID))
	if got := len(chatInputRequestEvents(t, store, task.ID, "req-open")); got != 1 {
		t.Fatalf("input_request events after suppressed replay = %d, want 1", got)
	}

	app.cancelOpenDurableChatInputRequests(ctx, systemUserID, task.ID, "Run failed")

	retry := newDurableChatEventWriter(taskCtx, task.ID, "session-1")
	retry.write(inputRequestEventPayload(request, "session-1", task.ID))
	if got := len(chatInputRequestEvents(t, store, task.ID, "req-open")); got != 2 {
		t.Fatalf("input_request events after retry = %d, want 2", got)
	}
}

func chatInputRequestEvents(t *testing.T, store durable.Store, taskID, requestID string) []durable.Event {
	t.Helper()
	events, _, found, err := store.ListTaskEvents(context.Background(), systemUserID, taskID, 0)
	if err != nil || !found {
		t.Fatalf("list events found=%v err=%v", found, err)
	}
	matched := []durable.Event{}
	for _, event := range events {
		payload, ok := durableChatEventPayload(event)
		if !ok || durableChatPayloadString(payload, "type") != "input_request" {
			continue
		}
		if durableChatPayloadString(payload, "request_id") == requestID {
			matched = append(matched, event)
		}
	}
	return matched
}

func TestCancelledAttemptCannotStartPulseOrChat(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := durable.NewMemoryStore()
	app, task := spawnDurableChatTestRun(t, store)
	_, run, ok, err := store.ClaimNext(ctx, []string{task.Queue}, "worker", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim: %v, %v", ok, err)
	}
	attempt := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Store: store})
	if err := store.CancelTask(ctx, task.UserID, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.runDurablePulseTask(attempt, nil); err != durable.ErrCancelled {
		t.Fatalf("pulse got %v", err)
	}
	if _, err := app.runDurableChatTask(attempt, nil); err != durable.ErrCancelled {
		t.Fatalf("chat got %v", err)
	}
}
