package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	durableapi "manifold/internal/agentd/durableapi"
	"manifold/internal/durable"
)

// authorizeOwner names the account a private route acts for. When it cannot,
// it answers 401, with a sign-in challenge while account sign-in is still
// configured, and reports false. Resource adapters receive it as Authorize so
// that this policy has one owner.
func (a *app) authorizeOwner(w http.ResponseWriter, r *http.Request) (int64, bool) {
	userID, err := a.requireUserID(r)
	if err == nil {
		return userID, true
	}
	if a.cfg.Auth.Enabled {
		w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
	}
	http.Error(w, "unauthorized", http.StatusUnauthorized)
	return 0, false
}

func (a *app) durableAPIDeps() durableapi.Deps {
	return durableapi.Deps{
		Client:     a.durableClient,
		Store:      a.durableStore,
		Registry:   a.durableRegistry,
		Authorize:  a.authorizeOwner,
		Cancel:     a.cancelDurableTask,
		WriteJSON:  writeJSON,
		WriteError: writeDurableError,
	}
}

func (a *app) durableTasksHandler() http.HandlerFunc {
	return durableapi.TasksHandler(a.durableAPIDeps())
}

func (a *app) durableTaskDetailHandler() http.HandlerFunc {
	return durableapi.TaskDetailHandler(a.durableAPIDeps())
}

func (a *app) durableEventsHandler() http.HandlerFunc {
	return durableapi.EventsHandler(a.durableAPIDeps())
}

func (a *app) durableQueuesHandler() http.HandlerFunc {
	return durableapi.QueuesHandler(a.durableAPIDeps())
}

func (a *app) cancelDurableTask(ctx context.Context, userID int64, taskID string) error {
	if a == nil {
		return durable.ErrNotFound
	}
	cancel := func() error { return durable.ErrNotFound }
	switch {
	case a.durableWorker != nil:
		cancel = func() error { return a.durableWorker.CancelTask(ctx, userID, taskID) }
	case a.durableClient != nil:
		cancel = func() error { return a.durableClient.Cancel(ctx, userID, taskID) }
	}
	if err := cancel(); err != nil {
		return err
	}
	// A suspended run has no goroutine left to notice the cancellation, so its
	// outstanding approval prompts have to be closed out here. Non-chat tasks
	// have no such prompts and this is a no-op for them.
	a.cancelOpenDurableChatInputRequests(ctx, userID, taskID, "Run cancelled")
	return nil
}

func durableTaskStatusTerminal(status durable.TaskStatus) bool {
	return status == durable.TaskStatusCompleted || status == durable.TaskStatusFailed || status == durable.TaskStatusCancelled
}

func writeDurableSSE(w http.ResponseWriter, fl http.Flusher, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
	fl.Flush()
}

// writeDurableSSEComment emits an SSE comment frame. Comments carry no event
// payload, so clients ignore them, but they flush response headers and keep an
// otherwise idle connection alive.
func writeDurableSSEComment(w http.ResponseWriter, fl http.Flusher, note string) {
	_, _ = w.Write([]byte(": " + note + "\n\n"))
	fl.Flush()
}

func writeDurableError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, durable.ErrTaskNotFound), errors.Is(err, durable.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, durable.ErrInvalidState):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}
