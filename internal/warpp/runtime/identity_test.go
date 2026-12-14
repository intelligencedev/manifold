package runtime_test

import (
	"manifold/internal/durable"
	"manifold/internal/warpp"
	"manifold/internal/warpp/runtime"
	"testing"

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
