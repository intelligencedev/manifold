package teamsapi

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

func TestWriteDisablesCaching(t *testing.T) {
	recorder := httptest.NewRecorder()

	write(recorder, http.StatusOK, map[string]string{"name": "content"})

	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

var errRefused = errors.New("refused by the app")

// fakeDeps answers for owner 3. The team "refused" fails every write, and the
// team "missing" does not exist.
func fakeDeps(members *[]string) Deps {
	fail := func(name string) error {
		switch name {
		case "refused":
			return errRefused
		case "missing":
			return persistence.ErrNotFound
		}
		return nil
	}
	record := func(verb string) func(context.Context, int64, string, string) error {
		return func(_ context.Context, _ int64, team, specialist string) error {
			if members != nil {
				*members = append(*members, verb+" "+team+"/"+specialist)
			}
			return fail(team)
		}
	}
	return Deps{
		Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return 3, true },
		List: func(_ context.Context, userID int64) ([]persistence.SpecialistTeam, error) {
			return []persistence.SpecialistTeam{{UserID: userID, Name: "ops"}}, nil
		},
		Create: func(_ context.Context, userID int64, team persistence.SpecialistTeam) (persistence.SpecialistTeam, error) {
			team.UserID = userID
			return team, fail(team.Name)
		},
		Get: func(_ context.Context, userID int64, name string) (persistence.SpecialistTeam, bool, error) {
			return persistence.SpecialistTeam{UserID: userID, Name: name}, name != "missing", nil
		},
		Update: func(_ context.Context, userID int64, name string, team persistence.SpecialistTeam) (persistence.SpecialistTeam, error) {
			team.UserID, team.Name = userID, name
			return team, fail(name)
		},
		Delete:       func(_ context.Context, _ int64, name string) error { return fail(name) },
		AddMember:    record("add"),
		RemoveMember: record("remove"),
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
		{"list", http.MethodGet, "/api/teams", "", http.StatusOK, "application/json", `"name":"ops"`},
		{"create", http.MethodPost, "/api/teams", `{"name":"night"}`, http.StatusCreated, "application/json", `"userId":3`},
		{"create refused", http.MethodPost, "/api/teams", `{"name":"refused"}`, http.StatusBadRequest, plain, "refused by the app\n"},
		{"create bad JSON", http.MethodPost, "/api/teams", `{`, http.StatusBadRequest, plain, "bad request\n"},
		{"create too large", http.MethodPost, "/api/teams", `{"name":"` + strings.Repeat("x", 1<<20) + `"}`, http.StatusBadRequest, plain, "bad request\n"},
		{"collection PATCH", http.MethodPatch, "/api/teams", "", http.StatusMethodNotAllowed, plain, "method not allowed\n"},

		{"get", http.MethodGet, "/api/teams/ops", "", http.StatusOK, "application/json", `"name":"ops"`},
		{"get missing", http.MethodGet, "/api/teams/missing", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"get without a name", http.MethodGet, "/api/teams/", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"update takes the name from the path", http.MethodPut, "/api/teams/ops", `{"name":"other"}`, http.StatusOK, "application/json", `"name":"ops"`},
		{"update refused", http.MethodPut, "/api/teams/refused", `{}`, http.StatusBadRequest, plain, "refused by the app\n"},
		{"update bad JSON", http.MethodPut, "/api/teams/ops", `{`, http.StatusBadRequest, plain, "bad request\n"},
		{"delete", http.MethodDelete, "/api/teams/ops", "", http.StatusNoContent, "", ""},
		{"delete failing hides the cause", http.MethodDelete, "/api/teams/refused", "", http.StatusInternalServerError, plain, "internal server error\n"},
		{"detail PATCH", http.MethodPatch, "/api/teams/ops", "", http.StatusMethodNotAllowed, plain, "method not allowed\n"},

		{"add member", http.MethodPut, "/api/teams/ops/members/alpha", "", http.StatusNoContent, "", ""},
		{"remove member", http.MethodDelete, "/api/teams/ops/members/alpha", "", http.StatusNoContent, "", ""},
		{"member of a missing team", http.MethodPut, "/api/teams/missing/members/alpha", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"member write failing hides the cause", http.MethodDelete, "/api/teams/refused/members/alpha", "", http.StatusInternalServerError, plain, "internal server error\n"},
		{"member without a specialist", http.MethodPut, "/api/teams/ops/members/ ", "", http.StatusNotFound, plain, "404 page not found\n"},
		{"member GET", http.MethodGet, "/api/teams/ops/members/alpha", "", http.StatusMethodNotAllowed, plain, "method not allowed\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler := CollectionHandler(fakeDeps(nil))
			if strings.HasPrefix(test.path, "/api/teams/") {
				handler = DetailHandler(fakeDeps(nil))
			}
			request := httptest.NewRequest(test.method, "/api/teams", strings.NewReader(test.body))
			request.URL.Path = test.path
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assert.Equal(t, test.status, response.Code)
			assert.Equal(t, test.contentType, response.Header().Get("Content-Type"))
			assert.Contains(t, response.Body.String(), test.contains)
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		})
	}
}

func TestDetailHandlerTrimsMemberNames(t *testing.T) {
	t.Parallel()
	var calls []string
	handler := DetailHandler(fakeDeps(&calls))
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		request := httptest.NewRequest(method, "/api/teams", nil)
		request.URL.Path = "/api/teams/ ops /members/ alpha "
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		assert.Equal(t, http.StatusNoContent, response.Code)
	}
	assert.Equal(t, []string{"add ops/alpha", "remove ops/alpha"}, calls)
}

func TestHandlersLeaveTheAnswerToTheApp(t *testing.T) {
	t.Parallel()
	deps := fakeDeps(nil)
	deps.Authorize = func(w http.ResponseWriter, _ *http.Request) (int64, bool) {
		http.Error(w, "who are you", http.StatusUnauthorized)
		return 0, false
	}
	for _, handler := range []http.HandlerFunc{CollectionHandler(deps), DetailHandler(deps)} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPatch, "/api/teams/ops", nil))
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "who are you\n", response.Body.String())
	}
}

func TestHandlersRefuseWithoutAWayToAsk(t *testing.T) {
	t.Parallel()
	for _, handler := range []http.HandlerFunc{CollectionHandler(Deps{}), DetailHandler(Deps{})} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/teams/ops", nil))
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "unauthorized\n", response.Body.String())
	}
}
