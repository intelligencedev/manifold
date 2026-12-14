package fleetapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/fleet"
)

func TestFleetReadPolicy(t *testing.T) {
	t.Parallel()
	deps := Deps{
		RequireUserID: func(*http.Request) (int64, error) { return 0, errors.New("missing account") },
		BuildState:    func(context.Context, int64) any { t.Fatal("unexpected snapshot"); return nil },
		BuildTimeline: func(context.Context, int64, string) (Timeline, bool) {
			t.Fatal("unexpected timeline")
			return Timeline{}, false
		},
		WriteJSON: func(http.ResponseWriter, int, any) { t.Fatal("unexpected response") },
		Subscribe: func(context.Context, int64) ([]fleet.Event, <-chan fleet.Event) {
			t.Fatal("unexpected subscription")
			return nil, nil
		},
	}
	for _, handler := range []func(Deps) http.HandlerFunc{StateHandler, EventsHandler, TimelineHandler} {
		for _, tc := range []struct {
			deps   Deps
			method string
			status int
		}{
			{Deps{}, http.MethodGet, http.StatusServiceUnavailable},
			{deps, http.MethodPost, http.StatusMethodNotAllowed},
			{deps, http.MethodGet, http.StatusUnauthorized},
		} {
			got := httptest.NewRecorder()
			handler(tc.deps)(got, httptest.NewRequest(tc.method, "/api/runs/demo", nil))
			assert.Equal(t, tc.status, got.Code)
			assert.Empty(t, got.Header().Get("WWW-Authenticate"))
		}
	}
}

func TestFleetReadsUseResolvedOwner(t *testing.T) {
	t.Parallel()
	deps := Deps{
		RequireUserID: func(*http.Request) (int64, error) { return 17, nil },
		BuildState:    func(_ context.Context, owner int64) any { return owner },
		BuildTimeline: func(_ context.Context, owner int64, id string) (Timeline, bool) {
			assert.Equal(t, int64(17), owner)
			return Timeline{RunID: id, Events: []any{}}, true
		},
		WriteJSON: func(w http.ResponseWriter, status int, payload any) {
			w.WriteHeader(status)
			require.NoError(t, json.NewEncoder(w).Encode(payload))
		},
		Subscribe: func(_ context.Context, owner int64) ([]fleet.Event, <-chan fleet.Event) {
			assert.Equal(t, int64(17), owner)
			live := make(chan fleet.Event, 1)
			live <- fleet.Event{Kind: fleet.EventRunFinished}
			close(live)
			return []fleet.Event{{Kind: fleet.EventRunStarted}}, live
		},
	}
	got := httptest.NewRecorder()
	StateHandler(deps)(got, httptest.NewRequest(http.MethodGet, "/api/fleet/state", nil))
	assert.JSONEq(t, "17", got.Body.String())
	got = httptest.NewRecorder()
	TimelineHandler(deps)(got, httptest.NewRequest(http.MethodGet, "/api/runs/demo/timeline", nil))
	assert.JSONEq(t, `{"run_id":"demo","events":[]}`, got.Body.String())
	got = httptest.NewRecorder()
	EventsHandler(deps)(got, httptest.NewRequest(http.MethodGet, "/api/fleet/events", nil))
	assert.True(t, got.Flushed)
	assert.Equal(t, "data: {\"kind\":\"run_started\",\"at\":\"0001-01-01T00:00:00Z\"}\n\ndata: {\"kind\":\"run_finished\",\"at\":\"0001-01-01T00:00:00Z\"}\n\n", got.Body.String())
}
