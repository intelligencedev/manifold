package agentd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence"
)

func TestTeamRoutesStatusAndErrorBodies(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, false)
	const list = "/api/teams"
	big := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	methodNotAllowed := routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}
	badRequest := routeWant{http.StatusBadRequest, plainText, "bad request\n"}
	notFound := routeWant{http.StatusNotFound, plainText, notFoundPage}
	refused := func(reason string) routeWant { return routeWant{http.StatusBadRequest, plainText, reason + "\n"} }

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   routeWant
	}{
		{"list", http.MethodGet, list, "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"list HEAD", http.MethodHead, list, "", methodNotAllowed},
		{"list PUT", http.MethodPut, list, "{}", methodNotAllowed},
		{"list DELETE", http.MethodDelete, list, "", methodNotAllowed},
		{"create bad JSON", http.MethodPost, list, "{", badRequest},
		{"create over one mebibyte", http.MethodPost, list, big, badRequest},
		{"create without a name", http.MethodPost, list, `{"orchestratorName":"alpha","members":["alpha"]}`, refused("name required")},
		{"create without an orchestrator", http.MethodPost, list, `{"name":"night"}`, refused("team orchestrator is required")},
		{"create led by the reserved orchestrator", http.MethodPost, list, `{"name":"night","orchestratorName":"Orchestrator","members":["orchestrator"]}`, refused("team orchestrator must be a persisted specialist, not the reserved orchestrator")},
		{"create led by a non-member", http.MethodPost, list, `{"name":"night","orchestratorName":"alpha","members":["beta"]}`, refused("team orchestrator must be a team member")},
		{"create led by an unknown specialist", http.MethodPost, list, `{"name":"night","orchestratorName":"ghost","members":["ghost"]}`, refused("team orchestrator specialist not found: ghost")},
		{"create led by another account's specialist", http.MethodPost, list, `{"name":"night","orchestratorName":"foreign","members":["foreign"]}`, refused("team orchestrator specialist not found: foreign")},
		{"list with a trailing slash is the detail route without a name", http.MethodGet, list + "/", "", notFound},

		{"detail", http.MethodGet, list + "/ops", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail trims spaces", http.MethodGet, list + "/%20ops%20", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail keeps a trailing slash in the name", http.MethodGet, list + "/ops/", "", notFound},
		{"detail unknown", http.MethodGet, list + "/missing", "", notFound},
		{"detail of another account's team", http.MethodGet, list + "/elsewhere", "", notFound},
		{"detail POST", http.MethodPost, list + "/ops", "{}", methodNotAllowed},
		{"detail HEAD", http.MethodHead, list + "/ops", "", methodNotAllowed},
		{"update bad JSON", http.MethodPut, list + "/ops", "{", badRequest},
		{"update over one mebibyte", http.MethodPut, list + "/ops", big, badRequest},
		{"update without an orchestrator", http.MethodPut, list + "/ops", `{}`, refused("team orchestrator is required")},

		{"member GET", http.MethodGet, list + "/ops/members/beta", "", methodNotAllowed},
		{"member POST", http.MethodPost, list + "/ops/members/beta", "", methodNotAllowed},
		{"member without a specialist", http.MethodPut, list + "/ops/members/", "", notFound},
		{"member without a team", http.MethodPut, list + "/%20/members/beta", "", notFound},
		{"member of an unknown team", http.MethodPut, list + "/missing/members/beta", "", notFound},
		{"member of another account's team", http.MethodPut, list + "/elsewhere/members/beta", "", notFound},
		// Removing the specialist that leads the team is refused by the app, but
		// the adapter knows only "not found" and reports everything else as 500.
		{"remove the team's orchestrator", http.MethodDelete, list + "/ops/members/alpha", "", routeWant{http.StatusInternalServerError, plainText, "internal server error\n"}},
		// "members" alone is an ordinary team name.
		{"a team named members", http.MethodGet, list + "/ops/members", "", notFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := routeCall(f.router, test.method, test.path, test.body)
			assertRoute(t, response, test.want)
			assert.Empty(t, response.Header().Get("Allow"))
			assert.Empty(t, response.Header().Get("WWW-Authenticate"))
			// The team adapter forbids caching before it looks at the request.
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		})
	}
}

func TestTeamRoutesBodies(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, false)

	t.Run("the list holds only the owner's teams", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/teams", "")
		got := decodeBody[[]persistence.SpecialistTeam](t, response.Body.String())
		require.Len(t, got, 1)
		assert.Equal(t, "ops", got[0].Name)
		assert.ElementsMatch(t, []string{"alpha", "beta"}, got[0].Members)
	})

	t.Run("detail is the team itself", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/teams/ops", "")
		got := decodeBody[persistence.SpecialistTeam](t, response.Body.String())
		assert.Equal(t, "ops", got.Name)
		assert.Equal(t, "alpha", got.OrchestratorName)
		assert.Equal(t, "keeps things running", got.Description)
	})
}

func TestTeamRoutesWrites(t *testing.T) {
	t.Parallel()

	t.Run("create answers 201 and owns the team locally", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		response := routeCall(f.router, http.MethodPost, "/api/teams", `{"name":" night ","userId":7,"orchestratorName":" beta ","members":["beta"]}`)
		assertRoute(t, response, routeWant{status: http.StatusCreated, contentType: jsonType})
		got := decodeBody[persistence.SpecialistTeam](t, response.Body.String())
		assert.Equal(t, "night", got.Name)
		assert.Equal(t, "beta", got.OrchestratorName)
		_, found, err := f.app.teamStore.GetByName(t.Context(), systemUserID, "night")
		require.NoError(t, err)
		assert.True(t, found, "the body's userId must not choose the owner")
	})

	t.Run("update names the team from the path", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		response := routeCall(f.router, http.MethodPut, "/api/teams/ops", `{"name":"renamed","description":"new","orchestratorName":"beta","members":["beta"]}`)
		assertRoute(t, response, routeWant{status: http.StatusOK, contentType: jsonType})
		got := decodeBody[persistence.SpecialistTeam](t, response.Body.String())
		assert.Equal(t, "ops", got.Name)
		assert.Equal(t, "new", got.Description)
		assert.Equal(t, []string{"beta"}, got.Members)
	})

	t.Run("members are added and removed with 204 and no body", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			response := routeCall(f.router, method, "/api/teams/%20ops%20/members/%20resting%20", "")
			assertRoute(t, response, routeWant{status: http.StatusNoContent})
			assert.Empty(t, response.Body.String())
			team, _, err := f.app.teamStore.GetByName(t.Context(), systemUserID, "ops")
			require.NoError(t, err)
			assert.Equal(t, method == http.MethodPut, teamHasMember(team.Members, "resting"), method)
		}
	})

	t.Run("delete answers 204 with no body, also for a name that does not exist", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		for _, name := range []string{"ops", "missing", "elsewhere"} {
			response := routeCall(f.router, http.MethodDelete, "/api/teams/"+name, "")
			assertRoute(t, response, routeWant{status: http.StatusNoContent})
			assert.Empty(t, response.Body.String())
		}
		_, found, err := f.app.teamStore.GetByName(t.Context(), systemUserID, "ops")
		require.NoError(t, err)
		assert.False(t, found)
		_, found, err = f.app.teamStore.GetByName(t.Context(), 7, "elsewhere")
		require.NoError(t, err)
		assert.True(t, found, "another account's team is out of reach")
	})
}

// With account sign-in configured (kept until P02) a request that carries no
// account is challenged before the method or the path is looked at.
func TestTeamRoutesChallengeWithoutAccount(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, true)
	for _, path := range []string{"/api/teams", "/api/teams/", "/api/teams/ops", "/api/teams/ops/members/beta"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			response := routeCall(f.router, method, path, "")
			assertRoute(t, response, routeWant{http.StatusUnauthorized, plainText, "unauthorized\n"})
			assert.Equal(t, `Bearer realm="sio"`, response.Header().Get("WWW-Authenticate"), "%s %s", method, path)
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		}
	}
}
