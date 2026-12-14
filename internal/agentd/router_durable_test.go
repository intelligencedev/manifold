package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/durable"
)

// durableRouteFixture is a desktop app with one task in each state the
// background-task routes distinguish, plus a task owned by another account.
type durableRouteFixture struct {
	app       *app
	store     *durable.MemoryStore
	router    http.Handler
	queued    string
	failed    string
	cancelled string
	foreign   string
}

func newDurableRouteFixture(t *testing.T) durableRouteFixture {
	t.Helper()
	ctx := t.Context()
	store := durable.NewMemoryStore()
	client := durable.NewClient(store)
	spawn := func(request durable.SpawnRequest) string {
		result, err := client.Spawn(ctx, request)
		require.NoError(t, err)
		return result.TaskID
	}
	f := durableRouteFixture{store: store}

	f.failed = spawn(durable.SpawnRequest{Queue: "ops", Name: "deploy"})
	task, run, ok, err := store.ClaimNext(ctx, []string{"ops"}, "worker", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, f.failed, task.ID)
	require.NoError(t, store.FailTask(ctx, task.ID, run.ID, []byte(`{"error":"failed"}`), "failed", time.Time{}))

	f.cancelled = spawn(durable.SpawnRequest{Queue: "ops", Name: "deploy"})
	for i := range 3 {
		_, err := store.AppendTaskEvent(ctx, f.cancelled, "step", map[string]any{"index": i})
		require.NoError(t, err)
	}
	require.NoError(t, client.Cancel(ctx, systemUserID, f.cancelled))

	f.queued = spawn(durable.SpawnRequest{Queue: "mail", Name: "digest"})
	f.foreign = spawn(durable.SpawnRequest{Queue: "ops", Name: "deploy", UserID: 7})

	f.app = &app{cfg: &config.Config{}, singleUser: true, durableStore: store, durableClient: client}
	f.router = desktopRouter(t, f.app)
	return f
}

func decodeBody[T any](t *testing.T, body string) T {
	t.Helper()
	var value T
	require.NoError(t, json.Unmarshal([]byte(body), &value), "body %q", body)
	return value
}

const (
	notFoundPage    = "404 page not found\n"
	durableNotFound = `{"error":"durable task not found"}` + "\n"
)

func TestDurableRoutesStatusAndErrorBodies(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)
	tasks := "/api/durable/tasks"
	big := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   routeWant
	}{
		{"list", http.MethodGet, tasks, "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"list limit not a number", http.MethodGet, tasks + "?limit=ten", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"list negative limit", http.MethodGet, tasks + "?limit=-1", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"list zero limit uses the default", http.MethodGet, tasks + "?limit=0", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"list negative offset", http.MethodGet, tasks + "?offset=-1", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"list unknown status", http.MethodGet, tasks + "?status=paused", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"list HEAD", http.MethodHead, tasks, "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"list PUT", http.MethodPut, tasks, "{}", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"list DELETE", http.MethodDelete, tasks, "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"spawn bad JSON", http.MethodPost, tasks, "{", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"spawn over one mebibyte", http.MethodPost, tasks, big, routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"collection with a trailing slash is the detail route without a task", http.MethodGet, tasks + "/", "", routeWant{http.StatusNotFound, plainText, notFoundPage}},
		{"doubled slash redirects to the clean path", http.MethodGet, "/api/durable//tasks", "", routeWant{http.StatusTemporaryRedirect, "text/html; charset=utf-8", "<a href=\"/api/durable/tasks\">Temporary Redirect</a>.\n\n"}},

		{"detail", http.MethodGet, tasks + "/" + f.queued, "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail with a trailing slash", http.MethodGet, tasks + "/" + f.queued + "/", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail unknown task", http.MethodGet, tasks + "/missing", "", routeWant{http.StatusNotFound, plainText, "task not found\n"}},
		{"detail of another account's task", http.MethodGet, tasks + "/" + f.foreign, "", routeWant{http.StatusNotFound, plainText, "task not found\n"}},
		{"detail POST", http.MethodPost, tasks + "/" + f.queued, "{}", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"detail HEAD", http.MethodHead, tasks + "/" + f.queued, "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"detail unknown action", http.MethodGet, tasks + "/" + f.queued + "/logs", "", routeWant{http.StatusNotFound, plainText, notFoundPage}},
		{"detail path too deep", http.MethodGet, tasks + "/" + f.queued + "/events/1", "", routeWant{http.StatusNotFound, plainText, notFoundPage}},

		{"events", http.MethodGet, tasks + "/" + f.cancelled + "/events", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"events with a trailing slash", http.MethodGet, tasks + "/" + f.cancelled + "/events/", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"events zero limit", http.MethodGet, tasks + "/" + f.cancelled + "/events?limit=0", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events negative limit", http.MethodGet, tasks + "/" + f.cancelled + "/events?limit=-5", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events limit not a number", http.MethodGet, tasks + "/" + f.cancelled + "/events?limit=ten", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events both cursors", http.MethodGet, tasks + "/" + f.cancelled + "/events?after=1&before=3", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events both cursors at zero", http.MethodGet, tasks + "/" + f.cancelled + "/events?after=0&before=0", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events negative cursor", http.MethodGet, tasks + "/" + f.cancelled + "/events?after=-1", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events cursor not a number", http.MethodGet, tasks + "/" + f.cancelled + "/events?before=x", "", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"events unknown task", http.MethodGet, tasks + "/missing/events", "", routeWant{http.StatusNotFound, plainText, "task not found\n"}},
		{"events of another account's task", http.MethodGet, tasks + "/" + f.foreign + "/events", "", routeWant{http.StatusNotFound, plainText, "task not found\n"}},
		{"events POST", http.MethodPost, tasks + "/" + f.cancelled + "/events", "{}", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},

		{"cancel GET", http.MethodGet, tasks + "/" + f.queued + "/cancel", "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"cancel unknown task", http.MethodPost, tasks + "/missing/cancel", "", routeWant{http.StatusNotFound, jsonType, durableNotFound}},
		{"cancel another account's task", http.MethodPost, tasks + "/" + f.foreign + "/cancel", "", routeWant{http.StatusNotFound, jsonType, durableNotFound}},

		{"retry GET", http.MethodGet, tasks + "/" + f.failed + "/retry", "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"retry bad JSON", http.MethodPost, tasks + "/" + f.failed + "/retry", "{", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"retry a task that has not failed", http.MethodPost, tasks + "/" + f.queued + "/retry", "", routeWant{http.StatusConflict, jsonType, `{"error":"durable task state does not allow this operation"}` + "\n"}},
		{"retry unknown task", http.MethodPost, tasks + "/missing/retry", "", routeWant{http.StatusNotFound, jsonType, durableNotFound}},
		{"retry another account's task", http.MethodPost, tasks + "/" + f.foreign + "/retry", "", routeWant{http.StatusNotFound, jsonType, durableNotFound}},

		{"emit GET", http.MethodGet, "/api/durable/events", "", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"emit bad JSON", http.MethodPost, "/api/durable/events", "{", routeWant{http.StatusBadRequest, plainText, "bad request\n"}},
		{"emit", http.MethodPost, "/api/durable/events", `{"queue":"ops","name":"released","payload":{"ok":true}}`, routeWant{status: http.StatusAccepted, contentType: jsonType}},
		// An exact route has no trailing-slash twin: the request falls through to
		// the UI, which serves the app shell to GET and refuses other methods.
		{"emit with a trailing slash", http.MethodPost, "/api/durable/events/", "{}", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
		{"queues with a trailing slash", http.MethodGet, "/api/durable/queues/", "", routeWant{status: http.StatusOK, contentType: "text/html; charset=utf-8"}},

		{"queues", http.MethodGet, "/api/durable/queues", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"queues POST", http.MethodPost, "/api/durable/queues", "{}", routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := routeCall(f.router, test.method, test.path, test.body)
			assertRoute(t, response, test.want)
			// No durable route names its methods; a client learns them from 405 alone.
			assert.Empty(t, response.Header().Get("Allow"))
			assert.Empty(t, response.Header().Get("WWW-Authenticate"))
			if test.want.contentType == jsonType {
				assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestDurableRoutesListAndDetailBodies(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)

	t.Run("the list holds only the local owner's tasks", func(t *testing.T) {
		t.Parallel()
		response := routeCall(f.router, http.MethodGet, "/api/durable/tasks", "")
		page := decodeBody[durable.TaskListPage](t, response.Body.String())
		ids := make([]string, 0, len(page.Tasks))
		for _, task := range page.Tasks {
			ids = append(ids, task.ID)
		}
		assert.ElementsMatch(t, []string{f.queued, f.failed, f.cancelled}, ids)
		assert.EqualValues(t, 3, page.Total)
		assert.False(t, page.HasMore)
	})

	t.Run("filters trim their values", func(t *testing.T) {
		t.Parallel()
		response := routeCall(f.router, http.MethodGet, "/api/durable/tasks?queue=%20mail%20&name=%20digest&status=%20queued%20&limit=%205&offset=%200", "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		page := decodeBody[durable.TaskListPage](t, response.Body.String())
		require.Len(t, page.Tasks, 1)
		assert.Equal(t, f.queued, page.Tasks[0].ID)
		assert.Equal(t, 5, page.Limit)
	})

	t.Run("detail wraps the task", func(t *testing.T) {
		t.Parallel()
		response := routeCall(f.router, http.MethodGet, "/api/durable/tasks/"+f.queued, "")
		body := decodeBody[map[string]durable.Task](t, response.Body.String())
		require.Contains(t, body, "task")
		assert.Equal(t, f.queued, body["task"].ID)
		assert.Equal(t, durable.TaskStatusQueued, body["task"].Status)
	})

	t.Run("queues wraps the statistics", func(t *testing.T) {
		t.Parallel()
		response := routeCall(f.router, http.MethodGet, "/api/durable/queues", "")
		body := decodeBody[map[string]json.RawMessage](t, response.Body.String())
		assert.Contains(t, body, "queues")
		assert.Len(t, body, 1)
	})
}

func TestDurableRoutesEventPages(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)
	events := "/api/durable/tasks/" + f.cancelled + "/events"

	all := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, events, "").Body.String())
	require.NotEmpty(t, all.Events)
	last := all.Events[len(all.Events)-1].Sequence

	t.Run("the body names every page field", func(t *testing.T) {
		t.Parallel()
		body := decodeBody[map[string]json.RawMessage](t, routeCall(f.router, http.MethodGet, events, "").Body.String())
		keys := make([]string, 0, len(body))
		for key := range body {
			keys = append(keys, key)
		}
		assert.ElementsMatch(t, []string{"task_id", "status", "events", "limit", "first_sequence", "last_sequence", "has_more_before", "has_more_after"}, keys)
		assert.Equal(t, f.cancelled, all.TaskID)
		assert.Equal(t, durable.TaskStatusCancelled, all.Status)
		assert.Equal(t, durable.DefaultEventListLimit, all.Limit)
	})

	t.Run("an oversized limit is clamped, not refused", func(t *testing.T) {
		t.Parallel()
		page := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, events+"?limit=1000000", "").Body.String())
		assert.Equal(t, durable.MaxEventListLimit, page.Limit)
	})

	t.Run("after and before page in opposite directions", func(t *testing.T) {
		t.Parallel()
		after := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, events+"?after=%201%20&limit=1", "").Body.String())
		assert.Equal(t, []int64{2}, eventSequences(after.Events))
		assert.True(t, after.HasMoreBefore)
		assert.True(t, after.HasMoreAfter)

		before := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, events+"?before=2", "").Body.String())
		assert.Equal(t, []int64{1}, eventSequences(before.Events))

		// Zero is a cursor of its own: nothing precedes the first event.
		start := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, events+"?after=0&limit=1000", "").Body.String())
		assert.Equal(t, last, start.LastSequence)
		assert.Len(t, start.Events, len(all.Events))
	})
}

func TestDurableRoutesEventStream(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)
	wantsStream := withHeader("Accept", "application/json, Text/Event-Stream")

	t.Run("a finished task replays its events and ends", func(t *testing.T) {
		t.Parallel()
		page := decodeBody[durableEventPageResponse](t, routeCall(f.router, http.MethodGet, "/api/durable/tasks/"+f.cancelled+"/events", "").Body.String())
		response := routeCall(f.router, http.MethodGet, "/api/durable/tasks/"+f.cancelled+"/events?limit=nonsense", "", wantsStream)
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
		assert.Equal(t, "no-cache", response.Header().Get("Cache-Control"))
		frames := strings.Split(strings.TrimSuffix(response.Body.String(), "\n\n"), "\n\n")
		require.Len(t, frames, len(page.Events))
		for i, frame := range frames {
			require.True(t, strings.HasPrefix(frame, "data: "), frame)
			event := decodeBody[durable.Event](t, strings.TrimPrefix(frame, "data: "))
			assert.Equal(t, page.Events[i].Sequence, event.Sequence)
			assert.Equal(t, page.Events[i].Name, event.Name)
		}
	})

	t.Run("a running task stops streaming when the caller leaves", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		response := routeCall(f.router, http.MethodGet, "/api/durable/tasks/"+f.queued+"/events", "", wantsStream,
			func(r *http.Request) { *r = *r.WithContext(ctx) })
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
	})

	t.Run("an unknown task is not found", func(t *testing.T) {
		t.Parallel()
		for _, id := range []string{"missing", f.foreign} {
			response := routeCall(f.router, http.MethodGet, "/api/durable/tasks/"+id+"/events", "", wantsStream)
			assertRoute(t, response, routeWant{http.StatusNotFound, plainText, "task not found\n"})
			assert.Equal(t, "no-cache", response.Header().Get("Cache-Control"))
		}
	})
}

func TestDurableRoutesWrites(t *testing.T) {
	t.Parallel()

	t.Run("spawn belongs to the local owner and defaults the queue", func(t *testing.T) {
		t.Parallel()
		f := newDurableRouteFixture(t)
		body := `{"name":"report","user_id":7,"idempotency_key":"once"}`
		first := routeCall(f.router, http.MethodPost, "/api/durable/tasks", body)
		assertRoute(t, first, routeWant{status: http.StatusCreated, contentType: jsonType})
		created := decodeBody[durable.SpawnResult](t, first.Body.String())
		assert.True(t, created.Created)

		task, found, err := f.store.GetTask(t.Context(), systemUserID, created.TaskID)
		require.NoError(t, err)
		require.True(t, found, "the body's user_id must not choose the owner")
		assert.Equal(t, durable.DefaultQueue, task.Queue)

		second := routeCall(f.router, http.MethodPost, "/api/durable/tasks", body)
		assertRoute(t, second, routeWant{status: http.StatusAccepted, contentType: jsonType})
		repeated := decodeBody[durable.SpawnResult](t, second.Body.String())
		assert.False(t, repeated.Created)
		assert.Equal(t, created.TaskID, repeated.TaskID)
	})

	t.Run("spawn refuses a task no handler will run", func(t *testing.T) {
		t.Parallel()
		f := newDurableRouteFixture(t)
		f.app.durableRegistry = durable.NewRegistry()
		f.app.durableRegistry.Register("ops", "deploy", func(context.Context, map[string]any) (map[string]any, error) { return nil, nil })
		router := desktopRouter(t, f.app)

		unknown := routeCall(router, http.MethodPost, "/api/durable/tasks", `{"queue":"ops","name":"restart"}`)
		assertRoute(t, unknown, routeWant{http.StatusBadRequest, jsonType, `{"error":"durable handler not found"}` + "\n"})
		// The default queue is applied before the lookup.
		defaulted := routeCall(router, http.MethodPost, "/api/durable/tasks", `{"name":"deploy"}`)
		assertRoute(t, defaulted, routeWant{http.StatusBadRequest, jsonType, `{"error":"durable handler not found"}` + "\n"})
		known := routeCall(router, http.MethodPost, "/api/durable/tasks", `{"queue":"ops","name":"deploy"}`)
		assertRoute(t, known, routeWant{status: http.StatusCreated, contentType: jsonType})
	})

	t.Run("cancel reports the task as cancelled", func(t *testing.T) {
		t.Parallel()
		f := newDurableRouteFixture(t)
		response := routeCall(f.router, http.MethodPost, "/api/durable/tasks/"+f.queued+"/cancel", "")
		assertRoute(t, response, routeWant{http.StatusOK, jsonType, `{"status":"cancelled","task_id":"` + f.queued + `"}` + "\n"})
		task, _, err := f.store.GetTask(t.Context(), systemUserID, f.queued)
		require.NoError(t, err)
		assert.Equal(t, durable.TaskStatusCancelled, task.Status)

		foreign, _, err := f.store.GetTask(t.Context(), 7, f.foreign)
		require.NoError(t, err)
		assert.Equal(t, durable.TaskStatusQueued, foreign.Status)
	})

	t.Run("retry queues a failed task again", func(t *testing.T) {
		t.Parallel()
		for name, body := range map[string]string{"no body": "", "empty object": "{}", "reset": `{"reset_checkpoints":true}`} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newDurableRouteFixture(t)
				response := routeCall(f.router, http.MethodPost, "/api/durable/tasks/"+f.failed+"/retry", body)
				assertRoute(t, response, routeWant{status: http.StatusOK, contentType: jsonType})
				got := decodeBody[map[string]durable.Task](t, response.Body.String())
				assert.Equal(t, durable.TaskStatusQueued, got["task"].Status)
				assert.Empty(t, got["task"].Error)
			})
		}
	})

	t.Run("emit answers with the stored event", func(t *testing.T) {
		t.Parallel()
		f := newDurableRouteFixture(t)
		response := routeCall(f.router, http.MethodPost, "/api/durable/events", `{"queue":"ops","name":"released","payload":{"ok":true}}`)
		event := decodeBody[durable.Event](t, response.Body.String())
		assert.Equal(t, "ops", event.Queue)
		assert.Equal(t, "released", event.Name)
		assert.Equal(t, map[string]any{"ok": true}, event.Payload)
	})
}

func TestDurableRoutesWithoutBackend(t *testing.T) {
	t.Parallel()
	router := desktopRouter(t, &app{cfg: &config.Config{}, singleUser: true})
	for _, path := range []string{"/api/durable/tasks", "/api/durable/tasks/any", "/api/durable/tasks/any/events", "/api/durable/events", "/api/durable/queues"} {
		// Availability is checked before the method.
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			response := routeCall(router, method, path, "")
			assertRoute(t, response, routeWant{http.StatusServiceUnavailable, plainText, "durable backend unavailable\n"})
		}
	}
}

// With account sign-in configured (kept until P02) a request that carries no
// account is challenged before the method or the path is looked at.
func TestDurableRoutesChallengeWithoutAccount(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)
	f.app = &app{cfg: &config.Config{Auth: config.AuthConfig{Enabled: true}}, durableStore: f.store, durableClient: durable.NewClient(f.store)}
	router := desktopRouter(t, f.app)
	for _, path := range []string{"/api/durable/tasks", "/api/durable/tasks/", "/api/durable/tasks/" + f.queued, "/api/durable/tasks/" + f.queued + "/events", "/api/durable/tasks/" + f.queued + "/cancel", "/api/durable/events", "/api/durable/queues"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			response := routeCall(router, method, path, "")
			assertRoute(t, response, routeWant{http.StatusUnauthorized, plainText, "unauthorized\n"})
			assert.Equal(t, `Bearer realm="sio"`, response.Header().Get("WWW-Authenticate"), "%s %s", method, path)
		}
	}
}
