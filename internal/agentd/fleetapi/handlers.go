// Package fleetapi owns the run timeline transport while the server composes
// data sources through narrow callbacks.
package fleetapi

import (
	"context"
	"net/http"
	"strings"
)

type Deps struct {
	RequireUserID func(*http.Request) (int64, error)
	BuildTimeline func(context.Context, int64, string) (Timeline, bool)
	WriteJSON     func(http.ResponseWriter, int, any)
}

// Timeline routes check the method before the account and never issue an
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
