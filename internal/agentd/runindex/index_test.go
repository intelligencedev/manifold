package runindex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

const user = int64(1)

// fixture holds one run of each kind, oldest first.
type fixture struct {
	index Index
	store durable.Store
	ids   map[string]string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx, store := t.Context(), durable.NewMemoryStore()
	f := fixture{store: store, ids: map[string]string{}}
	spawn := func(key string, request durable.SpawnRequest) (durable.Task, durable.Run) {
		request.UserID, request.Queue = user, key
		task, _, err := store.SpawnTask(ctx, request)
		require.NoError(t, err)
		f.ids[key] = task.ID
		_, run, ok, err := store.ClaimNext(ctx, []string{key}, "worker", time.Minute)
		require.NoError(t, err)
		require.True(t, ok)
		return task, run
	}
	chat := func(prompt string) map[string]any {
		return map[string]any{"request": map[string]any{"prompt": prompt, "session_id": "s1", "project_id": "p1"}, "target": map[string]any{"agent": "minifold"}}
	}

	task, run := spawn("done", durable.SpawnRequest{Name: "chat.run", Params: chat("What changed?\nBe brief.")})
	require.NoError(t, store.CompleteTask(ctx, task.ID, run.ID, []byte(`{"result":"**Three** things."}`)))
	task, run = spawn("failed", durable.SpawnRequest{Name: "pulse.run", Params: map[string]any{"task_id": "news"}, Headers: map[string]any{TitleHeader: "World News"}})
	require.NoError(t, store.FailTask(ctx, task.ID, run.ID, nil, "Basalt refused the request\ntrace", time.Time{}))
	task, run = spawn("waiting", durable.SpawnRequest{Name: "chat.run", Params: chat("Fix the export")})
	_, err := store.AppendTaskEvent(ctx, task.ID, "chat.input_request", map[string]any{"event": map[string]any{"type": "input_request", "request_id": "r1", "question": "Allow `go test`?", "agent": "coder"}})
	require.NoError(t, err)
	_, err = store.CreateWait(ctx, durable.Wait{TaskID: task.ID, RunID: run.ID, Kind: durable.WaitKindEvent, EventName: "answer"})
	require.NoError(t, err)
	require.NoError(t, store.MarkTaskWaiting(ctx, task.ID, run.ID))
	task, _ = spawn("running", durable.SpawnRequest{Name: "warpp.run", Params: map[string]any{"workflow_id": "intro"}})
	_, err = store.AppendTaskEvent(ctx, task.ID, "warpp.node_started", map[string]any{"node_path": "prompt"})
	require.NoError(t, err)
	spawn("child", durable.SpawnRequest{Name: "chat.run", ParentTaskID: task.ID})

	f.index = Index{
		Store: store,
		Names: func(context.Context) map[string]string {
			return map[string]string{"news": "Renamed since", "intro": "Intro builder"}
		},
		Experiments: func(context.Context) ([]Experiment, error) {
			return []Experiment{{ID: "e1", ExperimentID: "x1", Name: "Judge", Status: "failed", Error: "no question", StartedAt: began, EndedAt: began.Add(time.Minute)}}, nil
		},
	}
	return f
}

func TestIndexList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	page, err := f.index.List(t.Context(), user, Filter{})
	require.NoError(t, err)
	got := map[string][4]string{}
	for _, run := range page.Runs {
		got[run.ID] = [4]string{string(run.Origin), string(run.State), run.Title, run.Detail}
		require.NotEmpty(t, run.Trace.Lanes)
	}
	assert.Equal(t, map[string][4]string{
		f.ids["done"]:    {"chat", "done", "What changed?", "Three things."},
		f.ids["failed"]:  {"schedule", "failed", "World News", "Basalt refused the request"},
		f.ids["waiting"]: {"chat", "waiting", "Fix the export", "Allow go test?"},
		f.ids["running"]: {"flow", "running", "Intro builder", "orchestrator: prompt"},
		"e1":             {"experiment", "failed", "Judge", "no question"},
	}, got)
	assert.False(t, page.HasMore)
	assert.True(t, page.Runs[0].StartedAt.After(page.Runs[len(page.Runs)-1].StartedAt) || page.Runs[0].ID != "e1")
}

func TestIndexFilters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for name, tc := range map[string]struct {
		filter Filter
		want   []string
		more   bool
	}{
		"failed":   {Filter{State: StateFailed}, []string{f.ids["failed"], "e1"}, false},
		"waiting":  {Filter{State: StateWaiting}, []string{f.ids["waiting"]}, false},
		"schedule": {Filter{ScheduleID: "news"}, []string{f.ids["failed"]}, false},
		"origin":   {Filter{Origin: OriginFlow}, []string{f.ids["running"]}, false},
		"limit":    {Filter{Origin: OriginChat, Limit: 1}, []string{f.ids["waiting"]}, true},
		"session":  {Filter{SessionID: "unknown"}, []string{}, false},
	} {
		page, err := f.index.List(t.Context(), user, tc.filter)
		require.NoError(t, err, name)
		ids := []string{}
		for _, run := range page.Runs {
			ids = append(ids, run.ID)
		}
		assert.Equal(t, tc.want, ids, name)
		assert.Equal(t, tc.more, page.HasMore, name)
	}
}

func TestIndexReadsAFinishedRunOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	before, found, err := f.index.Get(t.Context(), user, f.ids["done"])
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{"minifold"}, before.Trace.Lanes)
	_, err = f.store.AppendTaskEvent(t.Context(), before.ID, "chat.agent_start", map[string]any{"event": map[string]any{"agent": "late", "call_id": "a", "parent_call_id": "b"}})
	require.NoError(t, err)
	after, _, err := f.index.Get(t.Context(), user, before.ID)
	require.NoError(t, err)
	assert.Equal(t, before.Trace.Lanes, after.Trace.Lanes)

	waiting, _, err := f.index.Get(t.Context(), user, f.ids["waiting"])
	require.NoError(t, err)
	assert.Equal(t, &Request{ID: "r1", Agent: "coder", Question: "Allow `go test`?"}, waiting.Request)

	_, found, err = f.index.Get(t.Context(), user+1, before.ID)
	require.NoError(t, err)
	assert.False(t, found, "another account's run stays hidden")
}

func TestParseState(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{"": true, "failed": true, " waiting ": true, "queued": true, "running": true, "done": true, "stopped": true, "odd": false} {
		_, ok := ParseState(value)
		assert.Equal(t, want, ok, value)
	}
}

func TestHandler(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	broken := f.index
	broken.Experiments = func(context.Context) ([]Experiment, error) { return nil, errors.New("locked") }
	for name, tc := range map[string]struct {
		index        Index
		method, path string
		status       int
	}{
		"list":        {f.index, http.MethodGet, Prefix + "?state=failed&limit=5", http.StatusOK},
		"one":         {f.index, http.MethodGet, Prefix + "/" + f.ids["done"], http.StatusOK},
		"experiment":  {f.index, http.MethodGet, Prefix + "/e1", http.StatusOK},
		"unknown run": {f.index, http.MethodGet, Prefix + "/nope", http.StatusNotFound},
		"bad state":   {f.index, http.MethodGet, Prefix + "?state=odd", http.StatusBadRequest},
		"bad limit":   {f.index, http.MethodGet, Prefix + "?limit=-1", http.StatusBadRequest},
		"wrong verb":  {f.index, http.MethodPost, Prefix, http.StatusMethodNotAllowed},
		"store error": {broken, http.MethodGet, Prefix, http.StatusInternalServerError},
		"lookup fail": {broken, http.MethodGet, Prefix + "/nope", http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			handler := Handler(Deps{
				Index:     tc.index,
				Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return user, true },
				WriteJSON: func(w http.ResponseWriter, status int, value any) {
					w.WriteHeader(status)
					assert.NoError(t, json.NewEncoder(w).Encode(value))
				},
				WriteError: func(w http.ResponseWriter, _ error) { w.WriteHeader(http.StatusInternalServerError) },
			})
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, tc.status, w.Code, w.Body.String())
		})
	}
}
