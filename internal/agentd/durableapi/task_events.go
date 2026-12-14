package durableapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"manifold/internal/durable"
)

// eventPollInterval is how often an open event stream asks the store for more.
const eventPollInterval = 500 * time.Millisecond

// serveTaskEvents answers with one page of a task's events, or with a live
// stream when the caller accepts text/event-stream.
func serveTaskEvents(w http.ResponseWriter, r *http.Request, deps Deps, userID int64, taskID string) {
	if strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
		streamTaskEvents(w, r, deps.Client, userID, taskID)
		return
	}
	filter, err := eventListFilterFromQuery(r.URL.Query())
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	page, err := deps.Client.ListEventsPage(r.Context(), userID, taskID, filter)
	if err != nil {
		deps.WriteError(w, err)
		return
	}
	if !page.Found {
		http.Error(w, "task not found", http.StatusNotFound)
		return
	}
	deps.WriteJSON(w, http.StatusOK, map[string]any{
		"task_id":         taskID,
		"status":          page.Status,
		"events":          page.Events,
		"limit":           page.Limit,
		"first_sequence":  page.FirstSequence,
		"last_sequence":   page.LastSequence,
		"has_more_before": page.HasMoreBefore,
		"has_more_after":  page.HasMoreAfter,
	})
}

// streamTaskEvents replays a task's events from the first one and then follows
// the task until it finishes or the caller leaves. It ignores the page query.
func streamTaskEvents(w http.ResponseWriter, r *http.Request, client *durable.Client, userID int64, taskID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	var sequence int64
	ticker := time.NewTicker(eventPollInterval)
	defer ticker.Stop()
	for {
		events, status, found, err := client.ListEvents(r.Context(), userID, taskID, sequence)
		if err != nil {
			writeSSE(w, flusher, map[string]any{"error": err.Error()})
			return
		}
		if !found {
			http.Error(w, "task not found", http.StatusNotFound)
			return
		}
		for _, event := range events {
			sequence = max(sequence, event.Sequence)
			writeSSE(w, flusher, event)
		}
		if status == durable.TaskStatusCompleted || status == durable.TaskStatusFailed || status == durable.TaskStatusCancelled {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, payload any) {
	data, _ := json.Marshal(payload)
	_, _ = w.Write([]byte("data: " + string(data) + "\n\n"))
	flusher.Flush()
}
