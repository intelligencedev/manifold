// Package durableapi serves the app's background-task routes: listing,
// starting, inspecting, cancelling and retrying tasks, their events, and queue
// depth.
package durableapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"manifold/internal/durable"
)

// Deps is what the app lends the background-task routes.
type Deps struct {
	Client   *durable.Client
	Store    durable.Store
	Registry *durable.Registry
	// Authorize names the account a request acts for. When it cannot, it
	// answers the request itself and reports false.
	Authorize func(http.ResponseWriter, *http.Request) (int64, bool)
	// Cancel stops one task. The app supplies it because the app owns the
	// worker and the prompts a cancelled chat run leaves open.
	Cancel     func(ctx context.Context, userID int64, taskID string) error
	WriteJSON  func(http.ResponseWriter, int, any)
	WriteError func(http.ResponseWriter, error)
}

type EmitRequest struct {
	Queue   string         `json:"queue,omitempty"`
	Name    string         `json:"name"`
	Payload map[string]any `json:"payload,omitempty"`
}

// owner refuses the request when the routes cannot work, and otherwise asks
// the app whose request it is. It reports false once it has answered.
func (deps Deps) owner(w http.ResponseWriter, r *http.Request, backend bool) (int64, bool) {
	if !backend || deps.Authorize == nil || deps.WriteJSON == nil || deps.WriteError == nil {
		http.Error(w, "durable backend unavailable", http.StatusServiceUnavailable)
		return 0, false
	}
	return deps.Authorize(w, r)
}

// TasksHandler serves list and enqueue operations for durable tasks.
func TasksHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := deps.owner(w, r, deps.Client != nil && deps.Store != nil)
		if !ok {
			return
		}
		switch r.Method {
		case http.MethodGet:
			filter, err := taskListFilterFromQuery(r.URL.Query())
			if err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			page, err := deps.Client.ListTasksPage(r.Context(), userID, filter)
			if err != nil {
				deps.WriteError(w, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, page)
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			defer r.Body.Close()
			var request durable.SpawnRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			request.UserID = userID
			if strings.TrimSpace(request.Queue) == "" {
				request.Queue = durable.DefaultQueue
			}
			if deps.Registry != nil {
				if _, ok := deps.Registry.Get(request.Queue, request.Name); !ok {
					deps.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "durable handler not found"})
					return
				}
			}
			result, err := deps.Client.Spawn(r.Context(), request)
			if err != nil {
				deps.WriteError(w, err)
				return
			}
			status := http.StatusAccepted
			if result.Created {
				status = http.StatusCreated
			}
			deps.WriteJSON(w, status, result)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// taskListFilterFromQuery reads the collection filters. A limit of zero asks
// for the store's default page size.
func taskListFilterFromQuery(values url.Values) (durable.TaskListFilter, error) {
	filter := durable.TaskListFilter{Queue: strings.TrimSpace(values.Get("queue")), Name: strings.TrimSpace(values.Get("name"))}
	if status := strings.TrimSpace(values.Get("status")); status != "" {
		switch durable.TaskStatus(status) {
		case durable.TaskStatusQueued, durable.TaskStatusRunning, durable.TaskStatusWaiting, durable.TaskStatusCompleted, durable.TaskStatusFailed, durable.TaskStatusCancelled:
			filter.Status = durable.TaskStatus(status)
		default:
			return durable.TaskListFilter{}, errors.New("invalid status")
		}
	}
	if raw := strings.TrimSpace(values.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return durable.TaskListFilter{}, errors.New("invalid limit")
		}
		filter.Limit = value
	}
	if raw := strings.TrimSpace(values.Get("offset")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return durable.TaskListFilter{}, errors.New("invalid offset")
		}
		filter.Offset = value
	}
	return filter, nil
}

// eventListFilterFromQuery reads one task's event page. Unlike the task list
// it refuses a limit of zero, and it clamps a limit above the maximum instead
// of refusing it. A page is anchored after one sequence or before one, never
// both; zero counts as an anchor.
func eventListFilterFromQuery(values url.Values) (durable.EventListFilter, error) {
	filter := durable.EventListFilter{Limit: durable.DefaultEventListLimit}
	if raw := strings.TrimSpace(values.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return durable.EventListFilter{}, errors.New("invalid limit")
		}
		filter.Limit = min(limit, durable.MaxEventListLimit)
	}
	after, hasAfter, err := parseOptionalSequence(values.Get("after"))
	if err != nil {
		return durable.EventListFilter{}, err
	}
	before, hasBefore, err := parseOptionalSequence(values.Get("before"))
	if err != nil {
		return durable.EventListFilter{}, err
	}
	if hasAfter && hasBefore {
		return durable.EventListFilter{}, errors.New("after and before are mutually exclusive")
	}
	filter.AfterSequence = after
	filter.BeforeSequence = before
	return filter, nil
}

func parseOptionalSequence(raw string) (int64, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false, nil
	}
	seq, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seq < 0 {
		return 0, false, errors.New("invalid sequence")
	}
	return seq, true, nil
}

// EventsHandler emits an application event to a durable task family.
func EventsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := deps.owner(w, r, deps.Client != nil)
		if !ok {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		defer r.Body.Close()
		var request EmitRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		event, err := deps.Client.EmitEvent(r.Context(), userID, request.Queue, request.Name, request.Payload)
		if err != nil {
			deps.WriteError(w, err)
			return
		}
		deps.WriteJSON(w, http.StatusAccepted, event)
	}
}

// QueuesHandler returns durable queue statistics.
func QueuesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := deps.owner(w, r, deps.Store != nil); !ok {
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		stats, err := deps.Store.QueueStats(r.Context())
		if err != nil {
			deps.WriteError(w, err)
			return
		}
		deps.WriteJSON(w, http.StatusOK, map[string]any{"queues": stats})
	}
}

// TaskDetailHandler routes lookup, events, cancellation, and retry for one
// durable task.
func TaskDetailHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := deps.owner(w, r, deps.Client != nil && deps.Store != nil && deps.Cancel != nil)
		if !ok {
			return
		}
		taskID, suffix, ok := parseTaskPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch suffix {
		case "":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			task, found, err := deps.Store.GetTask(r.Context(), userID, taskID)
			if err != nil {
				deps.WriteError(w, err)
				return
			}
			if !found {
				http.Error(w, "task not found", http.StatusNotFound)
				return
			}
			deps.WriteJSON(w, http.StatusOK, map[string]any{"task": task})
		case "events":
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			serveTaskEvents(w, r, deps, userID, taskID)
		case "cancel":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if err := deps.Cancel(r.Context(), userID, taskID); err != nil {
				deps.WriteError(w, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "status": durable.TaskStatusCancelled})
		case "retry":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			reset, ok := decodeRetryRequest(w, r)
			if !ok {
				return
			}
			task, err := deps.Client.Retry(r.Context(), userID, taskID, reset)
			if err != nil {
				deps.WriteError(w, err)
				return
			}
			deps.WriteJSON(w, http.StatusOK, map[string]any{"task": task})
		default:
			http.NotFound(w, r)
		}
	}
}

func parseTaskPath(path string) (string, string, bool) {
	rest := strings.Trim(strings.TrimPrefix(path, "/api/durable/tasks/"), "/")
	if rest == "" {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) > 2 {
		return "", "", false
	}
	if len(parts) == 1 {
		return parts[0], "", true
	}
	return parts[0], parts[1], true
}

func decodeRetryRequest(w http.ResponseWriter, r *http.Request) (bool, bool) {
	if r.Body == nil || r.ContentLength == 0 {
		return false, true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	var request struct {
		ResetCheckpoints bool `json:"reset_checkpoints,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false, false
	}
	return request.ResetCheckpoints, true
}
