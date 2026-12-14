package agentd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/desktopauth"
	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/warpp"
)

func stopWorkflow(t *testing.T, a *app, id, site string, code int) {
	t.Helper()
	const token = "synthetic-token"
	req := httptest.NewRequest(http.MethodPost, "/api/warpp/runs/"+id+"/cancel", nil)
	req.Header.Set(desktopauth.HeaderName, token)
	req.Header.Set("Sec-Fetch-Site", site)
	w := httptest.NewRecorder()
	desktopauth.Middleware(token, a.warppRunEventsHandler()).ServeHTTP(w, req)
	require.Equal(t, code, w.Code, w.Body.String())
}

func TestStopLocalFlow(t *testing.T) {
	a := newWarppTestApp()
	a.singleUser = true
	defer a.close()
	entered, exited := make(chan struct{}), make(chan struct{})
	a.llm = workflowProvider{respond: func(ctx context.Context, _ []llm.Message) (llm.Message, error) {
		close(entered)
		<-ctx.Done()
		close(exited)
		return llm.Message{}, ctx.Err()
	}}
	id := startChain(t, a)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("workflow did not start")
	}
	stopWorkflow(t, a, id, "cross-site", 403)
	stopWorkflow(t, a, "missing", "", 404)
	stopWorkflow(t, a, id, "", 202)
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("execution still running")
	}
	a.localWorkflows.runs.Wait()
	_, status, found := a.warppState().GetRunEvents(0, id)
	require.True(t, found)
	require.Equal(t, warpp.StatusCancelled, status)
	stopWorkflow(t, a, id, "", 204)
}

func TestStopDurableFlow(t *testing.T) {
	a := newWarppTestApp()
	a.singleUser = true
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	a.durableClient = client
	a.warpp = newWarppService(newFakeWarppStore(), client)
	id := startChain(t, a)
	other, err := client.Spawn(t.Context(), durable.SpawnRequest{Queue: "unrelated", Name: "unrelated", UserID: 0})
	require.NoError(t, err)
	stopWorkflow(t, a, other.TaskID, "", 404)
	_, _, exists := a.warppState().GetRunEvents(0, other.TaskID)
	require.False(t, exists)
	task, ok, err := store.GetTask(t.Context(), 0, other.TaskID)
	require.NoError(t, err)
	require.True(t, ok)
	require.NotEqual(t, durable.TaskStatusCancelled, task.Status)
	stopWorkflow(t, a, id, "", 204)
	stopWorkflow(t, a, id, "", 204)
	task, ok, err = store.GetTask(t.Context(), 0, id)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, durable.TaskStatusCancelled, task.Status)
	a.warppState().AppendRunEvent(0, id, warpp.Event{Type: warpp.EventRunCompleted})
	for range 2 {
		events, status, found := a.warppState().GetRunEvents(0, id)
		require.True(t, found)
		require.Equal(t, warpp.StatusCancelled, status)
		require.Len(t, events, 1)
		require.Equal(t, warpp.EventRunCancelled, events[0].Type)
		a.warpp = newWarppService(newFakeWarppStore(), client)
	}
}
