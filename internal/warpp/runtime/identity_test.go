package runtime_test

import (
	"testing"
	"time"

	"manifold/internal/durable"
	"manifold/internal/warpp"
	"manifold/internal/warpp/runtime"

	"github.com/stretchr/testify/require"
)

func TestRunIdentitySurvivesHydrationConflict(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	task, err := client.Spawn(ctx, durable.SpawnRequest{Queue: runtime.Queue, Name: runtime.RunTask, UserID: 9, Params: map[string]any{"workflow_id": "remote"}})
	require.NoError(t, err)
	// A fresh runtime can hydrate the durable run under its own identity.
	fresh := runtime.New(nil, client)
	_, status, ok := fresh.GetRunEvents(9, task.TaskID)
	require.True(t, ok)
	require.Equal(t, warpp.StatusRunning, status)
	// A durable record may not replace another owner's live subscription.
	r := runtime.New(nil, client)
	id := r.CreateRunWithID(0, "local", task.TaskID, nil)
	require.NotEmpty(t, id)
	require.Empty(t, r.CreateRunWithID(0, "local", " ", nil))
	_, ch, done, found := r.SubscribeRun(0, id)
	require.True(t, found)
	require.False(t, done)
	defer r.UnsubscribeRun(id, ch)
	_, _, ok = r.GetRunEvents(9, id)
	require.False(t, ok)
	_, _, _, ok = r.SubscribeRun(9, id)
	require.False(t, ok)
	require.True(t, r.AppendRunEvent(0, id, warpp.Event{Type: warpp.EventRunCancelled}))
	select {
	case event := <-ch:
		require.Equal(t, warpp.EventRunCancelled, event.Type)
	default:
		t.Fatal("lost the original subscription")
	}
}

func TestHydrateInterruptedRun(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	spawn, err := client.Spawn(ctx, durable.SpawnRequest{Queue: runtime.Queue, Name: runtime.RunTask, Params: map[string]any{"workflow_id": "saved"}})
	require.NoError(t, err)
	task, run, found, err := store.ClaimNext(ctx, []string{runtime.Queue}, "worker", time.Minute)
	require.NoError(t, err)
	require.True(t, found)
	attempt := durable.WithTaskContext(ctx, durable.TaskContext{Task: task, Run: run, Client: client, Store: store})
	_, err = durable.RecordEvent(attempt, "warpp.run_started", nil)
	require.NoError(t, err)
	value := warpp.Event{Type: warpp.EventNodeCompleted, NodePath: "loop[1].answer", Message: "saved", Outputs: map[string]any{"out": "ok"}}
	recorded, err := durable.RecordEvent(attempt, "warpp.node_completed", runtime.EventPayload(value))
	require.NoError(t, err)
	require.NoError(t, client.Cancel(ctx, 0, spawn.TaskID))
	r := runtime.New(nil, client)
	events, ch, done, found := r.SubscribeRun(0, spawn.TaskID)
	require.True(t, found)
	require.True(t, done)
	require.Nil(t, ch)
	require.Len(t, events, 3)
	require.Equal(t, warpp.EventRunStarted, events[0].Type)
	require.Equal(t, recorded.Sequence, events[1].Sequence)
	require.Equal(t, value.NodePath, events[1].NodePath)
	require.Equal(t, value.Outputs, events[1].Outputs)
	require.Equal(t, warpp.EventRunCancelled, events[2].Type)
	require.Greater(t, events[2].Sequence, recorded.Sequence)
	require.False(t, r.AppendRunEvent(0, spawn.TaskID, warpp.Event{Type: warpp.EventRunCompleted}))
	require.True(t, r.AppendRunEvent(0, spawn.TaskID, events[2]))
	again, status, ok := r.GetRunEvents(0, spawn.TaskID)
	require.True(t, ok)
	require.Equal(t, warpp.StatusCancelled, status)
	require.Equal(t, events, again)
}

func TestSlowSubscriptionReconnectsWithoutGaps(t *testing.T) {
	t.Parallel()
	r := runtime.New(nil)
	id := r.CreateRun(0, "example", nil)
	_, slow, _, ok := r.SubscribeRun(0, id)
	require.True(t, ok)
	for i := range cap(slow) + 2 {
		require.True(t, r.AppendRunEvent(0, id, warpp.Event{Sequence: int64(i + 1), Type: warpp.EventNodeCompleted}))
	}
	for range cap(slow) {
		select {
		case _, open := <-slow:
			require.True(t, open)
		default:
			t.Fatal("subscriber lost a buffered event")
		}
	}
	select {
	case _, open := <-slow:
		require.False(t, open)
	default:
		t.Fatal("subscriber not released")
	}
	snapshot, live, done, ok := r.SubscribeRun(0, id)
	require.True(t, ok)
	require.False(t, done)
	defer r.UnsubscribeRun(id, live)
	require.Len(t, snapshot, cap(slow)+2)
	for i, ev := range snapshot {
		require.Equal(t, int64(i+1), ev.Sequence)
	}
	require.True(t, r.AppendRunEvent(0, id, snapshot[0]))
	require.True(t, r.AppendRunEvent(0, id, warpp.Event{Type: warpp.EventRunFailed, Error: "fixture"}))
	select {
	case ev := <-live:
		require.Equal(t, warpp.EventRunFailed, ev.Type)
		require.Equal(t, int64(len(snapshot)+1), ev.Sequence)
	default:
		t.Fatal("missing terminal event")
	}
	_, status, ok := r.GetRunEvents(0, id)
	require.True(t, ok)
	require.Equal(t, warpp.StatusFailed, status)
}
