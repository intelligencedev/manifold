package agentsapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/persistence"
)

func TestWriteJSONDisablesCaching(t *testing.T) {
	recorder := httptest.NewRecorder()

	writeJSON(recorder, http.StatusOK, map[string]string{"name": "writer"})

	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

var (
	errRefused = errors.New("refused by the app")
	errBroken  = errors.New("disk gone")
)

// fakeDeps answers for owner 3 and fails for the names "refused" and "broken".
func fakeDeps() Deps {
	fail := func(name string) error {
		switch name {
		case "refused":
			return errRefused
		case "broken":
			return errBroken
		}
		return nil
	}
	return Deps{
		Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return 3, true },
		List: func(_ context.Context, userID int64) ([]persistence.Agent, error) {
			return []persistence.Agent{{UserID: userID, Name: "alpha"}}, nil
		},
		Create: func(_ context.Context, userID int64, agent persistence.Agent) (persistence.Agent, int, error) {
			agent.UserID = userID
			return agent, http.StatusCreated, fail(agent.Name)
		},
		Get: func(_ context.Context, userID int64, name string) (persistence.Agent, bool, error) {
			return persistence.Agent{UserID: userID, Name: name}, name != "missing", fail(name)
		},
		Update: func(_ context.Context, userID int64, name string, agent persistence.Agent) (persistence.Agent, error) {
			agent.UserID, agent.Name = userID, name
			return agent, fail(name)
		},
		Delete:           func(_ context.Context, _ int64, name string) error { return fail(name) },
		DeleteBadRequest: func(err error) bool { return errors.Is(err, errRefused) },
	}
}

func TestHandlers(t *testing.T) {
	t.Parallel()
	const plain = "text/plain; charset=utf-8"
	tests := []struct {
		name        string
		method      string
		path        string
		body        string
		status      int
		contentType string
		contains    string
	}{
		{"list", http.MethodGet, "/api/agents", "", http.StatusOK, "application/json", `"name":"alpha"`},
		{"create", http.MethodPost, "/api/agents", `{"name":"beta"}`, http.StatusCreated, "application/json", `"userId":3`},
		{"create refused", http.MethodPost, "/api/agents", `{"name":"refused"}`, http.StatusBadRequest, plain, "refused by the app\n"},
		{"create bad JSON", http.MethodPost, "/api/agents", `{`, http.StatusBadRequest, plain, "bad request\n"},
		{"create too large", http.MethodPost, "/api/agents", `{"name":"` + strings.Repeat("x", 1<<20) + `"}`, http.StatusBadRequest, plain, "bad request\n"},
		{"collection PATCH", http.MethodPatch, "/api/agents", "", http.StatusMethodNotAllowed, plain, "method not allowed\n"},

		{"get", http.MethodGet, "/api/agents/alpha", "", http.StatusOK, "application/json", `"name":"alpha"`},
		{"get missing", http.MethodGet, "/api/agents/missing", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"get broken", http.MethodGet, "/api/agents/broken", "", http.StatusInternalServerError, plain, "internal server error\n"},
		{"get without a name", http.MethodGet, "/api/agents/", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"update takes the name from the path", http.MethodPut, "/api/agents/alpha", `{"name":"other"}`, http.StatusOK, "application/json", `"name":"alpha"`},
		{"update refused", http.MethodPut, "/api/agents/refused", `{}`, http.StatusBadRequest, plain, "refused by the app\n"},
		{"update bad JSON", http.MethodPut, "/api/agents/alpha", `{`, http.StatusBadRequest, plain, "bad request\n"},
		{"delete", http.MethodDelete, "/api/agents/alpha", "", http.StatusNoContent, "", ""},
		{"delete refused by the app is the caller's mistake", http.MethodDelete, "/api/agents/refused", "", http.StatusBadRequest, plain, "refused by the app\n"},
		{"delete failing otherwise hides the cause", http.MethodDelete, "/api/agents/broken", "", http.StatusInternalServerError, plain, "error\n"},
		{"detail PATCH", http.MethodPatch, "/api/agents/alpha", "", http.StatusMethodNotAllowed, plain, "method not allowed\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler := CollectionHandler(fakeDeps())
			if strings.HasPrefix(test.path, "/api/agents/") {
				handler = DetailHandler(fakeDeps())
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)))
			assert.Equal(t, test.status, response.Code)
			assert.Equal(t, test.contentType, response.Header().Get("Content-Type"))
			assert.Contains(t, response.Body.String(), test.contains)
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		})
	}
}

func TestHandlersLeaveTheAnswerToTheApp(t *testing.T) {
	t.Parallel()
	deps := fakeDeps()
	deps.Authorize = func(w http.ResponseWriter, _ *http.Request) (int64, bool) {
		http.Error(w, "who are you", http.StatusUnauthorized)
		return 0, false
	}
	for _, handler := range []http.HandlerFunc{CollectionHandler(deps), DetailHandler(deps)} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPatch, "/api/agents/alpha", nil))
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "who are you\n", response.Body.String())
	}
}

func TestHandlersRefuseWithoutAWayToAsk(t *testing.T) {
	t.Parallel()
	for _, handler := range []http.HandlerFunc{CollectionHandler(Deps{}), DetailHandler(Deps{})} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/agents/alpha", nil))
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "unauthorized\n", response.Body.String())
	}
}

func TestDetailPausePatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"id":1,"paused":true}`, 204}, {`{"id":1,"paused":false}`, 204},
		{`{"id":2,"paused":true}`, 409}, {`{"id":3,"paused":true}`, 500},
		{`{"paused":true}`, 400}, {`{"id":1}`, 400}, {`{"id":1,"paused":null}`, 400},
		{`{"id":1,"paused":true,"model":"other"}`, 400}, {`{"id":1,"paused":true}{}`, 400},
		{`{"id":1,"paused":true}` + strings.Repeat(" ", 1025), 400},
	} {
		t.Run(tc.body[:min(39, len(tc.body))], func(t *testing.T) {
			calls := 0
			h := DetailHandler(Deps{Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return 7, true },
				SetPaused: func(_ context.Context, owner int64, name string, id int64, paused bool) (bool, error) {
					calls++
					assert.Equal(t, int64(7), owner)
					assert.Equal(t, "writer", name)
					assert.Equal(t, strings.Contains(tc.body, "true"), paused)
					if id == 3 {
						return false, errors.New("private data")
					}
					return id == 1, nil
				}})
			w := httptest.NewRecorder()
			h(w, httptest.NewRequest(http.MethodPatch, "/api/agents/writer", strings.NewReader(tc.body)))
			assert.Equal(t, tc.status, w.Code)
			assert.NotContains(t, w.Body.String(), "private")
			assert.Equal(t, tc.status != 400, calls == 1)
		})
	}
}
