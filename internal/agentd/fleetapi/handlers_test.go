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
)

func TestTimelineReadPolicy(t *testing.T) {
	t.Parallel()
	deps := Deps{
		RequireUserID: func(*http.Request) (int64, error) { return 0, errors.New("missing account") },
		BuildTimeline: func(context.Context, int64, string) (Timeline, bool) {
			t.Fatal("unexpected timeline")
			return Timeline{}, false
		},
		WriteJSON: func(http.ResponseWriter, int, any) { t.Fatal("unexpected response") },
	}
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
		TimelineHandler(tc.deps)(got, httptest.NewRequest(tc.method, "/api/runs/demo", nil))
		assert.Equal(t, tc.status, got.Code)
		assert.Empty(t, got.Header().Get("WWW-Authenticate"))
	}
}

func TestTimelineUsesResolvedOwner(t *testing.T) {
	t.Parallel()
	deps := Deps{
		RequireUserID: func(*http.Request) (int64, error) { return 17, nil },
		BuildTimeline: func(_ context.Context, owner int64, id string) (Timeline, bool) {
			assert.Equal(t, int64(17), owner)
			return Timeline{RunID: id, Events: []any{}}, true
		},
		WriteJSON: func(w http.ResponseWriter, status int, payload any) {
			w.WriteHeader(status)
			require.NoError(t, json.NewEncoder(w).Encode(payload))
		},
	}
	got := httptest.NewRecorder()
	TimelineHandler(deps)(got, httptest.NewRequest(http.MethodGet, "/api/runs/demo/timeline", nil))
	assert.JSONEq(t, `{"run_id":"demo","events":[]}`, got.Body.String())
}
