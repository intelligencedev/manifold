// Package fleetapi owns fleet HTTP transport while the server composes data
// sources through narrow callbacks.
package fleetapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"manifold/internal/fleet"
)

type Deps struct {
	RequireUserID func(*http.Request) (int64, error)
	BuildState    func(context.Context, int64) any
	BuildTimeline func(context.Context, int64, string) (Timeline, bool)
	WriteJSON     func(http.ResponseWriter, int, any)
	Subscribe     func(context.Context, int64) ([]fleet.Event, <-chan fleet.Event)
}

// Fleet routes check the method before the account and never issue an
// account challenge. Other private resources have different precedence.
func (deps Deps) get(available bool, serve func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if deps.RequireUserID == nil || !available {
			http.Error(w, "fleet unavailable", http.StatusServiceUnavailable)
			return
		}
		userID, err := deps.RequireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serve(w, r, userID)
	}
}

// StateHandler serves a snapshot assembled by the composition root.
func StateHandler(deps Deps) http.HandlerFunc {
	return deps.get(deps.BuildState != nil, func(w http.ResponseWriter, r *http.Request, userID int64) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(deps.BuildState(r.Context(), userID))
	})
}

// Timeline combines stored session activity with recent fleet events.
type Timeline struct {
	RunID  string `json:"run_id"`
	Events []any  `json:"events"`
	Status string `json:"status,omitempty"`
}

// TimelineHandler preserves both /api/runs/{id} and /api/runs/{id}/timeline.
func TimelineHandler(deps Deps) http.HandlerFunc {
	return deps.get(deps.BuildTimeline != nil && deps.WriteJSON != nil, func(w http.ResponseWriter, r *http.Request, userID int64) {
		runID := strings.TrimPrefix(r.URL.Path, "/api/runs/")
		runID = strings.Trim(strings.TrimSuffix(runID, "/timeline"), "/")
		if runID == "" || strings.Contains(runID, "/") {
			http.NotFound(w, r)
			return
		}
		timeline, found := deps.BuildTimeline(r.Context(), userID, runID)
		if !found {
			http.NotFound(w, r)
			return
		}
		// Timelines use the app's redacting writer and no-store policy.
		deps.WriteJSON(w, http.StatusOK, timeline)
	})
}

// EventsHandler serves a fleet event snapshot then live SSE stream.
func EventsHandler(deps Deps) http.HandlerFunc {
	return deps.get(deps.Subscribe != nil, func(w http.ResponseWriter, r *http.Request, userID int64) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming not supported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		snapshot, events := deps.Subscribe(r.Context(), userID)
		writeEvents(w, flusher, snapshot)
		for event := range events {
			writeEvents(w, flusher, []fleet.Event{event})
		}
	})
}

func writeEvents(w http.ResponseWriter, flusher http.Flusher, events []fleet.Event) {
	for _, event := range events {
		payload, err := json.Marshal(event)
		if err != nil {
			continue
		}
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(payload)
		_, _ = w.Write([]byte("\n\n"))
		flusher.Flush()
	}
}
