package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"manifold/internal/pulse"
)

type pulseTaskResponse struct {
	ReviewRunID       string     `json:"reviewRunId,omitempty"`
	ID                string     `json:"id"`
	RouteTarget       string     `json:"routeTarget,omitempty"`
	Title             string     `json:"title"`
	Prompt            string     `json:"prompt"`
	ScheduleType      string     `json:"scheduleType"`
	ScheduleLabel     string     `json:"scheduleLabel"`
	IntervalSeconds   int        `json:"intervalSeconds"`
	IntervalHuman     string     `json:"intervalHuman"`
	SpecificTime      string     `json:"specificTime,omitempty"`
	SpecificAt        time.Time  `json:"specificAt"`
	Enabled           bool       `json:"enabled"`
	Due               bool       `json:"due"`
	LastRunAt         time.Time  `json:"lastRunAt"`
	LastRunHuman      string     `json:"lastRunHuman,omitempty"`
	NextRunAt         time.Time  `json:"nextRunAt"`
	NextRunHuman      string     `json:"nextRunHuman,omitempty"`
	LastResultSummary string     `json:"lastResultSummary,omitempty"`
	ActiveRunID       string     `json:"activeRunId,omitempty"`
	ActiveRunStatus   string     `json:"activeRunStatus,omitempty"`
	ActiveRunQueuedAt *time.Time `json:"activeRunQueuedAt,omitempty"`
	LastRunID         string     `json:"lastRunId,omitempty"`
	LastRunStatus     string     `json:"lastRunStatus,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

type pulseTaskUpsertRequest struct {
	RouteTarget     string `json:"routeTarget"`
	Title           string `json:"title"`
	Prompt          string `json:"prompt"`
	ScheduleType    string `json:"scheduleType"`
	IntervalSeconds int    `json:"intervalSeconds"`
	SpecificTime    string `json:"specificTime"`
	SpecificAt      string `json:"specificAt"`
	Enabled         *bool  `json:"enabled"`
}

type pulseTaskPatchRequest struct {
	RouteTarget     *string `json:"routeTarget"`
	Title           *string `json:"title"`
	Prompt          *string `json:"prompt"`
	ScheduleType    *string `json:"scheduleType"`
	IntervalSeconds *int    `json:"intervalSeconds"`
	SpecificTime    *string `json:"specificTime"`
	SpecificAt      *string `json:"specificAt"`
	Enabled         *bool   `json:"enabled"`
}

// pulseTasksHandler serves scheduled agent runs.
func (a *app) pulseTasksHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		setChatCORSHeaders(w, r, "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if _, ok, err := a.resolveProjectsUser(r); !ok || err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			tasks, err := a.pulseTaskResponses(r.Context())
			if err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": tasks})
		case http.MethodPost:
			var req pulseTaskUpsertRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			task, err := a.upsertPulseTask(r.Context(), "", req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(task)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) pulseTaskDetailHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setChatCORSHeaders(w, r, "GET, POST, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if _, ok, err := a.resolveProjectsUser(r); !ok || err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/pulse/tasks/"), "/")
		parts := strings.Split(rest, "/")
		if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
			http.NotFound(w, r)
			return
		}
		taskID, err := url.PathUnescape(parts[0])
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(parts) == 2 && r.Method == http.MethodPost {
			a.handlePulseTaskAction(w, r, taskID, parts[1])
			return
		}
		if len(parts) != 1 {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPatch:
			var req pulseTaskPatchRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			task, err := a.patchPulseTask(r.Context(), taskID, req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(task)
		case http.MethodDelete:
			if err := a.deletePulseTask(r.Context(), taskID); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) handlePulseTaskAction(w http.ResponseWriter, r *http.Request, taskID, action string) {
	switch action {
	case "run-now":
		task, err := a.forcePulseTaskRunNow(r.Context(), taskID, r.Header.Get("X-Pulse-Reviewed-Run"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(task)
	case "enable", "disable":
		enabled := action == "enable"
		task, err := a.patchPulseTaskEnabled(r.Context(), taskID, &enabled)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(task)
	default:
		http.NotFound(w, r)
	}
}

func (a *app) pulseTaskResponses(ctx context.Context) ([]pulseTaskResponse, error) {
	if a.pulseRuntime == nil || a.pulseRuntime.store == nil {
		return []pulseTaskResponse{}, nil
	}
	scopes, err := a.pulseRuntime.store.ListRooms(ctx, "")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	planner := pulse.NewService()
	out := make([]pulseTaskResponse, 0)
	for _, scope := range scopes {
		if scope.RoomID != pulse.LocalRoomID {
			continue
		}
		tasks, err := a.pulseRuntime.store.ListTasks(ctx, scope.RoomID, scope.RouteTarget)
		if err != nil {
			return nil, err
		}
		plan := planner.EvaluateRoom(now, scope, tasks, scope.RouteTarget)
		for _, status := range plan.Tasks {
			out = append(out, a.pulseTaskResponseFromStatus(ctx, status))
		}
	}
	// Order by creation only. Sorting on mutable state (Due/Enabled) made a card
	// jump to a new position the moment it was toggled, so the button moved out
	// from under the pointer and the toggle looked like it had done nothing.
	// Due and disabled are conveyed on the card instead.
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].Title < out[j].Title
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (a *app) pulseTaskResponseFromStatus(ctx context.Context, status pulse.TaskStatus) pulseTaskResponse {
	response := pulseTaskResponse{
		ID:                status.Task.ID,
		RouteTarget:       status.Task.RouteTarget,
		Title:             status.Task.Title,
		Prompt:            status.Task.Prompt,
		ScheduleType:      status.Task.ScheduleType,
		ScheduleLabel:     status.ScheduleLabel,
		IntervalSeconds:   status.Task.IntervalSeconds,
		IntervalHuman:     status.IntervalHuman,
		SpecificTime:      status.Task.SpecificTime,
		SpecificAt:        status.Task.SpecificAt,
		Enabled:           status.Task.Enabled,
		Due:               status.Due,
		LastRunAt:         status.Task.LastRunAt,
		LastRunHuman:      status.LastRunHuman,
		LastResultSummary: status.Task.LastResultSummary,
		CreatedAt:         status.Task.CreatedAt,
		UpdatedAt:         status.Task.UpdatedAt,
	}
	if !status.NextRunAt.IsZero() {
		response.NextRunAt = status.NextRunAt
		response.NextRunHuman = status.NextRunAt.Format(time.RFC3339)
	}
	a.applyPulseTaskRunState(ctx, &response, status.Task)
	if response.ReviewRunID != "" {
		response.Due = false
		response.NextRunAt = time.Time{}
		response.NextRunHuman = "Review interrupted run"
	}
	return response
}
