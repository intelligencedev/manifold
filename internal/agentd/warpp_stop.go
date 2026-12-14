package agentd

import (
	"net/http"

	"manifold/internal/desktopauth"
	"manifold/internal/durable"
	"manifold/internal/warpp"
)

// Stopping the event stream only detaches the viewer. A stop request must
// reach the execution owner even if the run is queued or suspended.
func (a *app) stopWorkflow(w http.ResponseWriter, r *http.Request, owner int64, id string) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.singleUser || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", 403)
		return
	}
	if a.durableClient != nil {
		a.stopDurableWorkflow(w, r, owner, id)
		return
	}
	_, status, ok := a.warppState().GetRunEvents(owner, id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if status == warpp.StatusRunning {
		local := &a.localWorkflows
		local.mu.Lock()
		cancel := local.cancel[id]
		local.mu.Unlock()
		if cancel != nil {
			cancel()
			w.WriteHeader(http.StatusAccepted)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) stopDurableWorkflow(w http.ResponseWriter, r *http.Request, owner int64, id string) {
	ctx := r.Context()
	store := a.durableClient.Store()
	task, ok, err := store.GetTask(ctx, owner, id)
	if err != nil {
		writeDurableError(w, err)
		return
	}
	if !ok || task.Name != warppDurableRunTaskName || task.Queue != warppDurableQueue {
		http.NotFound(w, r)
		return
	}
	if !durableTaskStatusTerminal(task.Status) {
		if err := a.cancelDurableTask(ctx, owner, id); err != nil {
			writeDurableError(w, err)
			return
		}
		// Completion can race with Stop. Only publish cancellation if it won.
		task, ok, err = store.GetTask(ctx, owner, id)
		if err != nil {
			writeDurableError(w, err)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	if task.Status == durable.TaskStatusCancelled {
		a.warppState().AppendRunEvent(owner, id, warpp.Event{Type: warpp.EventRunCancelled, Status: warpp.StatusCancelled})
	}
	w.WriteHeader(http.StatusNoContent)
}
