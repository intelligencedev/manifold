package durableapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

func TestTaskListFilterFromQuery(t *testing.T) {
	t.Parallel()
	tests := []struct {
		query string
		want  durable.TaskListFilter
		err   string
	}{
		{query: "", want: durable.TaskListFilter{}},
		{query: "queue=+ops+&name=+deploy+", want: durable.TaskListFilter{Queue: "ops", Name: "deploy"}},
		{query: "limit=+25+&offset=+50+", want: durable.TaskListFilter{Limit: 25, Offset: 50}},
		{query: "limit=0&offset=0", want: durable.TaskListFilter{}},
		{query: "limit=1000000", want: durable.TaskListFilter{Limit: 1000000}},
		{query: "status=+waiting+", want: durable.TaskListFilter{Status: durable.TaskStatusWaiting}},
		{query: "status=queued", want: durable.TaskListFilter{Status: durable.TaskStatusQueued}},
		{query: "status=running", want: durable.TaskListFilter{Status: durable.TaskStatusRunning}},
		{query: "status=completed", want: durable.TaskListFilter{Status: durable.TaskStatusCompleted}},
		{query: "status=failed", want: durable.TaskListFilter{Status: durable.TaskStatusFailed}},
		{query: "status=cancelled", want: durable.TaskListFilter{Status: durable.TaskStatusCancelled}},
		{query: "status=Queued", err: "invalid status"},
		{query: "status=paused", err: "invalid status"},
		{query: "limit=-1", err: "invalid limit"},
		{query: "limit=ten", err: "invalid limit"},
		{query: "limit=1.5", err: "invalid limit"},
		{query: "offset=-1", err: "invalid offset"},
		{query: "offset=x", err: "invalid offset"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			t.Parallel()
			values, err := url.ParseQuery(test.query)
			require.NoError(t, err)
			got, err := taskListFilterFromQuery(values)
			if test.err != "" {
				require.EqualError(t, err, test.err)
				assert.Zero(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestEventListFilterFromQuery(t *testing.T) {
	t.Parallel()
	byDefault := durable.DefaultEventListLimit
	tests := []struct {
		query string
		want  durable.EventListFilter
		err   string
	}{
		{query: "", want: durable.EventListFilter{Limit: byDefault}},
		{query: "limit=+7+", want: durable.EventListFilter{Limit: 7}},
		{query: "limit=1000", want: durable.EventListFilter{Limit: durable.MaxEventListLimit}},
		{query: "limit=1001", want: durable.EventListFilter{Limit: durable.MaxEventListLimit}},
		{query: "after=+12+", want: durable.EventListFilter{Limit: byDefault, AfterSequence: 12}},
		{query: "before=12&limit=3", want: durable.EventListFilter{Limit: 3, BeforeSequence: 12}},
		{query: "after=0", want: durable.EventListFilter{Limit: byDefault}},
		{query: "before=0", want: durable.EventListFilter{Limit: byDefault}},
		{query: "after=&before=5", want: durable.EventListFilter{Limit: byDefault, BeforeSequence: 5}},
		{query: "limit=0", err: "invalid limit"},
		{query: "limit=-3", err: "invalid limit"},
		{query: "limit=ten", err: "invalid limit"},
		{query: "after=-1", err: "invalid sequence"},
		{query: "after=x", err: "invalid sequence"},
		{query: "before=-1", err: "invalid sequence"},
		{query: "before=1.5", err: "invalid sequence"},
		{query: "after=1&before=9", err: "after and before are mutually exclusive"},
		{query: "after=0&before=0", err: "after and before are mutually exclusive"},
		// The limit is read first, so its error wins.
		{query: "limit=0&after=1&before=9", err: "invalid limit"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			t.Parallel()
			values, err := url.ParseQuery(test.query)
			require.NoError(t, err)
			got, err := eventListFilterFromQuery(values)
			if test.err != "" {
				require.EqualError(t, err, test.err)
				assert.Zero(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestParseTaskPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path   string
		task   string
		action string
		ok     bool
	}{
		{path: "/api/durable/tasks/", ok: false},
		{path: "/api/durable/tasks//", ok: false},
		{path: "/api/durable/tasks/t1", task: "t1", ok: true},
		{path: "/api/durable/tasks/t1/", task: "t1", ok: true},
		{path: "/api/durable/tasks/t1/events", task: "t1", action: "events", ok: true},
		{path: "/api/durable/tasks/t1/events/", task: "t1", action: "events", ok: true},
		{path: "/api/durable/tasks/t1/events/2", ok: false},
	}
	for _, test := range tests {
		task, action, ok := parseTaskPath(test.path)
		assert.Equal(t, test.ok, ok, test.path)
		assert.Equal(t, test.task, task, test.path)
		assert.Equal(t, test.action, action, test.path)
	}
}

// harness is the adapter with a memory store and the smallest stand-ins for
// what the app lends it.
type harness struct {
	deps      Deps
	store     *durable.MemoryStore
	cancelled []string
}

const owner int64 = 3

func newHarness(t *testing.T) *harness {
	t.Helper()
	store := durable.NewMemoryStore()
	h := &harness{store: store}
	h.deps = Deps{
		Client:    durable.NewClient(store),
		Store:     store,
		Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return owner, true },
		Cancel: func(_ context.Context, userID int64, taskID string) error {
			h.cancelled = append(h.cancelled, taskID)
			return store.CancelTask(t.Context(), userID, taskID)
		},
		WriteJSON: func(w http.ResponseWriter, status int, value any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(value)
		},
		WriteError: func(w http.ResponseWriter, err error) {
			http.Error(w, "store: "+err.Error(), http.StatusTeapot)
		},
	}
	return h
}

func (h *harness) spawn(t *testing.T, userID int64) string {
	t.Helper()
	result, err := h.deps.Client.Spawn(t.Context(), durable.SpawnRequest{Name: "work", UserID: userID})
	require.NoError(t, err)
	return result.TaskID
}

func serve(handler http.Handler, method, target, body string, header ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestHandlersAskTheAppBeforeAnythingElse(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	asked := 0
	h.deps.Authorize = func(w http.ResponseWriter, _ *http.Request) (int64, bool) {
		asked++
		http.Error(w, "who are you", http.StatusUnauthorized)
		return 0, false
	}
	handlers := map[string]http.HandlerFunc{
		"/api/durable/tasks":    TasksHandler(h.deps),
		"/api/durable/tasks/t1": TaskDetailHandler(h.deps),
		"/api/durable/events":   EventsHandler(h.deps),
		"/api/durable/queues":   QueuesHandler(h.deps),
	}
	for path, handler := range handlers {
		// PATCH is refused by every handler, yet the caller is asked first.
		response := serve(handler, http.MethodPatch, path, "")
		assert.Equal(t, http.StatusUnauthorized, response.Code, path)
		assert.Equal(t, "who are you\n", response.Body.String(), path)
	}
	assert.Equal(t, len(handlers), asked)
}

func TestHandlersUnavailableWithoutTheirParts(t *testing.T) {
	t.Parallel()
	full := newHarness(t).deps
	without := func(strip func(*Deps)) Deps {
		deps := full
		strip(&deps)
		return deps
	}
	noClient := without(func(d *Deps) { d.Client = nil })
	noStore := without(func(d *Deps) { d.Store = nil })
	tests := []struct {
		name    string
		handler http.HandlerFunc
		status  int
	}{
		{"tasks need the client", TasksHandler(noClient), http.StatusServiceUnavailable},
		{"tasks need the store", TasksHandler(noStore), http.StatusServiceUnavailable},
		{"detail needs the client", TaskDetailHandler(noClient), http.StatusServiceUnavailable},
		{"detail needs the store", TaskDetailHandler(noStore), http.StatusServiceUnavailable},
		{"detail needs cancel", TaskDetailHandler(without(func(d *Deps) { d.Cancel = nil })), http.StatusServiceUnavailable},
		{"emit needs the client", EventsHandler(noClient), http.StatusServiceUnavailable},
		{"emit works without the store", EventsHandler(noStore), http.StatusMethodNotAllowed},
		{"queues need the store", QueuesHandler(noStore), http.StatusServiceUnavailable},
		{"queues work without the client", QueuesHandler(noClient), http.StatusMethodNotAllowed},
		{"no way to ask the app", QueuesHandler(without(func(d *Deps) { d.Authorize = nil })), http.StatusServiceUnavailable},
		{"no JSON writer", QueuesHandler(without(func(d *Deps) { d.WriteJSON = nil })), http.StatusServiceUnavailable},
		{"no error writer", QueuesHandler(without(func(d *Deps) { d.WriteError = nil })), http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := serve(test.handler, http.MethodPatch, "/api/durable/tasks/t1", "")
			assert.Equal(t, test.status, response.Code)
			if test.status == http.StatusServiceUnavailable {
				assert.Equal(t, "durable backend unavailable\n", response.Body.String())
			}
		})
	}
}

func TestTasksHandlerListsAndSpawnsForTheCaller(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	mine := h.spawn(t, owner)
	h.spawn(t, owner+1)
	handler := TasksHandler(h.deps)

	list := serve(handler, http.MethodGet, "/api/durable/tasks", "")
	require.Equal(t, http.StatusOK, list.Code)
	var page durable.TaskListPage
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &page))
	require.Len(t, page.Tasks, 1)
	assert.Equal(t, mine, page.Tasks[0].ID)

	assert.Equal(t, http.StatusBadRequest, serve(handler, http.MethodGet, "/api/durable/tasks?limit=x", "").Code)

	created := serve(handler, http.MethodPost, "/api/durable/tasks", `{"name":"work","user_id":99,"idempotency_key":"k"}`)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	var result durable.SpawnResult
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &result))
	task, found, err := h.store.GetTask(t.Context(), owner, result.TaskID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, durable.DefaultQueue, task.Queue)

	again := serve(handler, http.MethodPost, "/api/durable/tasks", `{"name":"work","idempotency_key":"k"}`)
	assert.Equal(t, http.StatusAccepted, again.Code)
}

func TestTaskDetailHandlerActions(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	mine := h.spawn(t, owner)
	theirs := h.spawn(t, owner+1)
	handler := TaskDetailHandler(h.deps)
	base := "/api/durable/tasks/"

	found := serve(handler, http.MethodGet, base+mine, "")
	require.Equal(t, http.StatusOK, found.Code)
	assert.Contains(t, found.Body.String(), `"task":{"id":"`+mine+`"`)
	assert.Equal(t, http.StatusNotFound, serve(handler, http.MethodGet, base+theirs, "").Code)

	// The store's refusal goes through the app's error writer unchanged.
	conflict := serve(handler, http.MethodPost, base+mine+"/retry", "")
	assert.Equal(t, http.StatusTeapot, conflict.Code)
	assert.Equal(t, "store: "+durable.ErrInvalidState.Error()+"\n", conflict.Body.String())

	foreign := serve(handler, http.MethodPost, base+theirs+"/cancel", "")
	assert.Equal(t, http.StatusTeapot, foreign.Code)
	assert.Equal(t, "store: "+durable.ErrNotFound.Error()+"\n", foreign.Body.String())

	cancel := serve(handler, http.MethodPost, base+mine+"/cancel", "")
	require.Equal(t, http.StatusOK, cancel.Code, cancel.Body.String())
	assert.JSONEq(t, `{"task_id":"`+mine+`","status":"cancelled"}`, cancel.Body.String())
	assert.Equal(t, []string{theirs, mine}, h.cancelled, "cancellation is the app's to perform")

	retry := serve(handler, http.MethodPost, base+mine+"/retry", `{"reset_checkpoints":true}`)
	require.Equal(t, http.StatusOK, retry.Code, retry.Body.String())
	assert.Contains(t, retry.Body.String(), `"status":"queued"`)
}

func TestTaskEventsPageAndStream(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	task := h.spawn(t, owner)
	for range 3 {
		_, err := h.store.AppendTaskEvent(t.Context(), task, "step", nil)
		require.NoError(t, err)
	}
	require.NoError(t, h.store.CancelTask(t.Context(), owner, task))
	handler := TaskDetailHandler(h.deps)
	events := "/api/durable/tasks/" + task + "/events"

	page := serve(handler, http.MethodGet, events+"?limit=2", "")
	require.Equal(t, http.StatusOK, page.Code)
	var body struct {
		TaskID string          `json:"task_id"`
		Events []durable.Event `json:"events"`
		Limit  int             `json:"limit"`
	}
	require.NoError(t, json.Unmarshal(page.Body.Bytes(), &body))
	assert.Equal(t, task, body.TaskID)
	assert.Equal(t, 2, body.Limit)
	assert.Len(t, body.Events, 2)

	assert.Equal(t, http.StatusBadRequest, serve(handler, http.MethodGet, events+"?after=1&before=2", "").Code)

	stream := serve(handler, http.MethodGet, events+"?after=1&before=2", "", "Accept", "text/event-stream")
	require.Equal(t, http.StatusOK, stream.Code)
	assert.Equal(t, "text/event-stream", stream.Header().Get("Content-Type"))
	assert.True(t, stream.Flushed)
	all, _, _, err := h.store.ListTaskEvents(t.Context(), owner, task, 0)
	require.NoError(t, err)
	assert.Equal(t, len(all), strings.Count(stream.Body.String(), "data: {"))
	assert.True(t, strings.HasSuffix(stream.Body.String(), "\n\n"))
}

// failingStore fails the one read the event stream makes.
type failingStore struct {
	durable.Store
}

func (failingStore) ListTaskEvents(context.Context, int64, string, int64) ([]durable.Event, durable.TaskStatus, bool, error) {
	return nil, "", false, errors.New("disk gone")
}

func TestTaskEventStreamReportsAStoreFailureInBand(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deps.Client = durable.NewClient(failingStore{h.store})
	response := serve(TaskDetailHandler(h.deps), http.MethodGet, "/api/durable/tasks/t1/events", "", "Accept", "text/event-stream")
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "data: {\"error\":\"disk gone\"}\n\n", response.Body.String())
}

// plainWriter hides the recorder's Flush, as a wrapper that cannot stream would.
type plainWriter struct{ http.ResponseWriter }

func TestTaskEventStreamNeedsAFlushingWriter(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	task := h.spawn(t, owner)
	request := httptest.NewRequest(http.MethodGet, "/api/durable/tasks/"+task+"/events", nil)
	request.Header.Set("Accept", "text/event-stream")
	response := httptest.NewRecorder()
	TaskDetailHandler(h.deps).ServeHTTP(plainWriter{response}, request)
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.Equal(t, "streaming not supported\n", response.Body.String())
}

func TestEventsAndQueuesHandlers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.spawn(t, owner)

	emitted := serve(EventsHandler(h.deps), http.MethodPost, "/api/durable/events", `{"queue":"ops","name":"released"}`)
	require.Equal(t, http.StatusAccepted, emitted.Code, emitted.Body.String())
	assert.Contains(t, emitted.Body.String(), `"name":"released"`)
	assert.Equal(t, http.StatusBadRequest, serve(EventsHandler(h.deps), http.MethodPost, "/api/durable/events", `nope`).Code)

	queues := serve(QueuesHandler(h.deps), http.MethodGet, "/api/durable/queues", "")
	require.Equal(t, http.StatusOK, queues.Code)
	assert.Contains(t, queues.Body.String(), `"queues":[`)
}
