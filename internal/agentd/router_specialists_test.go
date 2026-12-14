package agentd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/observability"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/secrets"
	"manifold/internal/specialists"
	"manifold/internal/tools"
)

// agentRouteFixture is a desktop app holding the local owner's specialists and
// teams, and one of each that belongs to another account.
//
// Requests against one fixture run one after another: the SQLite specialist
// store assigns its codec on every call, which the race detector reports when
// two requests overlap.
type agentRouteFixture struct {
	app    *app
	router http.Handler
}

const fixtureProviderKey = "sk-fixture-provider-key"

func newAgentRouteFixture(t *testing.T, auth bool) agentRouteFixture {
	t.Helper()
	ctx := t.Context()
	cfg := &config.Config{
		EnableTools: true,
		Auth:        config.AuthConfig{Enabled: auth},
		LLMClient: config.LLMClientConfig{
			Provider: "openai",
			OpenAI:   config.OpenAIConfig{Model: "gpt-fixture", BaseURL: "https://llm.invalid/v1", APIKey: fixtureProviderKey},
		},
	}
	baseTools := tools.NewRegistry()
	// The stores are the ones the app ships with: the in-memory doubles answer
	// unknown names differently.
	db := openAgentdTestSQLite(t)
	codec, err := secrets.NewCodec([]byte(strings.Repeat("k", 32)))
	require.NoError(t, err)
	a := &app{
		cfg:              cfg,
		singleUser:       true,
		specStore:        databases.NewSQLiteSpecialistsStoreWithCodec(db, codec),
		teamStore:        databases.NewSQLiteSpecialistTeamsStore(db),
		specRegistry:     specialists.NewRegistry(cfg.LLMClient, nil, nil, baseTools),
		userSpecRegs:     map[int64]*specialists.Registry{},
		baseToolRegistry: baseTools,
	}
	for _, specialist := range []persistence.Specialist{
		{UserID: systemUserID, Name: "alpha", Provider: "openai", Model: "gpt-alpha", APIKey: "sk-alpha-key", ExtraHeaders: map[string]string{"Authorization": "Bearer alpha"}},
		{UserID: systemUserID, Name: "beta", Provider: "openai", Model: "gpt-beta"},
		{UserID: systemUserID, Name: "resting", Provider: "openai", Model: "gpt-resting", Paused: true},
		{UserID: 7, Name: "foreign", Provider: "openai", Model: "gpt-foreign"},
	} {
		_, err := a.specStore.Upsert(ctx, specialist.UserID, specialist)
		require.NoError(t, err)
	}
	for _, team := range []persistence.SpecialistTeam{
		{UserID: systemUserID, Name: "ops", Description: "keeps things running", OrchestratorName: "alpha", Members: []string{"alpha", "beta"}},
		{UserID: 7, Name: "elsewhere", OrchestratorName: "foreign", Members: []string{"foreign"}},
	} {
		_, err := a.teamStore.Upsert(ctx, team.UserID, team)
		require.NoError(t, err)
	}
	return agentRouteFixture{app: a, router: desktopRouter(t, a)}
}

func TestSpecialistRoutesStatusAndErrorBodies(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, false)
	const list = "/api/specialists"
	big := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	methodNotAllowed := routeWant{http.StatusMethodNotAllowed, plainText, "method not allowed\n"}
	badRequest := routeWant{http.StatusBadRequest, plainText, "bad request\n"}
	notFound := routeWant{http.StatusNotFound, plainText, notFoundPage}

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
		{"create without a name", http.MethodPost, list, `{"model":"m"}`, routeWant{http.StatusBadRequest, plainText, "name required\n"}},
		{"create the orchestrator before the engine exists", http.MethodPost, list, `{"name":"orchestrator"}`, routeWant{http.StatusBadRequest, plainText, "orchestrator overlay requires an initialized agent engine\n"}},
		{"list with a trailing slash is the detail route without a name", http.MethodGet, list + "/", "", notFound},

		{"detail", http.MethodGet, list + "/alpha", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail trims spaces", http.MethodGet, list + "/%20alpha%20", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail of the orchestrator always exists", http.MethodGet, list + "/orchestrator", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"detail keeps a trailing slash in the name", http.MethodGet, list + "/alpha/", "", notFound},
		{"detail unknown", http.MethodGet, list + "/missing", "", notFound},
		{"detail of another account's specialist", http.MethodGet, list + "/foreign", "", notFound},
		{"detail POST", http.MethodPost, list + "/alpha", "{}", methodNotAllowed},
		{"detail HEAD", http.MethodHead, list + "/alpha", "", methodNotAllowed},
		{"update bad JSON", http.MethodPut, list + "/alpha", "{", badRequest},
		{"update over one mebibyte", http.MethodPut, list + "/alpha", big, badRequest},
		{"update the orchestrator before the engine exists", http.MethodPut, list + "/orchestrator", `{}`, routeWant{http.StatusBadRequest, plainText, "orchestrator overlay requires an initialized agent engine\n"}},
		{"delete the orchestrator", http.MethodDelete, list + "/orchestrator", "", routeWant{http.StatusBadRequest, plainText, "cannot delete orchestrator\n"}},
		{"delete a team's orchestrator", http.MethodDelete, list + "/alpha", "", routeWant{http.StatusBadRequest, plainText, "cannot remove team orchestrator\n"}},

		{"defaults", http.MethodGet, list + "/defaults", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"defaults POST", http.MethodPost, list + "/defaults", "{}", methodNotAllowed},
		{"defaults with a trailing slash is a specialist name", http.MethodGet, list + "/defaults/", "", notFound},

		{"status", http.MethodGet, "/api/status", "", routeWant{status: http.StatusOK, contentType: jsonType}},
		{"status POST", http.MethodPost, "/api/status", "{}", methodNotAllowed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := routeCall(f.router, test.method, test.path, test.body)
			assertRoute(t, response, test.want)
			assert.Empty(t, response.Header().Get("Allow"))
			assert.Empty(t, response.Header().Get("WWW-Authenticate"))
			if strings.HasPrefix(test.path, list) && !strings.HasPrefix(test.path, list+"/defaults") || test.want.contentType == jsonType {
				// The specialist adapter forbids caching before it looks at the request.
				assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			}
			assert.NotContains(t, response.Body.String(), fixtureProviderKey)
			assert.NotContains(t, response.Body.String(), "sk-alpha-key")
		})
	}
}

func TestSpecialistRoutesBodies(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, false)

	t.Run("the list starts with the orchestrator and holds only the owner's specialists", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/specialists", "")
		got := decodeBody[[]persistence.Specialist](t, response.Body.String())
		names := make([]string, 0, len(got))
		for _, specialist := range got {
			names = append(names, specialist.Name)
		}
		require.NotEmpty(t, names)
		assert.Equal(t, specialists.OrchestratorName, names[0])
		assert.ElementsMatch(t, []string{specialists.OrchestratorName, "alpha", "beta", "resting"}, names)
		assert.Equal(t, observability.RedactedValue, got[0].APIKey, "the provider key is never sent")
	})

	t.Run("detail carries teams and hides credentials", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/specialists/alpha", "")
		got := decodeBody[persistence.Specialist](t, response.Body.String())
		assert.Equal(t, "alpha", got.Name)
		assert.Equal(t, []string{"ops"}, got.Teams)
		assert.Equal(t, observability.RedactedValue, got.APIKey)
		assert.Equal(t, map[string]string{"Authorization": observability.RedactedValue}, got.ExtraHeaders)
	})

	t.Run("defaults name every known provider", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/specialists/defaults", "")
		got := decodeBody[map[string]persistence.Specialist](t, response.Body.String())
		providers := make([]string, 0, len(got))
		for provider := range got {
			providers = append(providers, provider)
		}
		assert.ElementsMatch(t, config.KnownProviders(), providers)
		assert.Equal(t, "gpt-fixture", got["openai"].Model)
		assert.Equal(t, observability.RedactedValue, got["openai"].APIKey)
	})

	t.Run("status lists the specialists that are not paused", func(t *testing.T) {
		response := routeCall(f.router, http.MethodGet, "/api/status", "")
		got := decodeBody[[]map[string]string](t, response.Body.String())
		names := make([]string, 0, len(got))
		for _, agent := range got {
			names = append(names, agent["name"])
			assert.Equal(t, agent["name"], agent["id"])
			assert.Equal(t, "online", agent["state"])
			assert.NotEmpty(t, agent["updatedAt"])
		}
		assert.ElementsMatch(t, []string{"alpha", "beta"}, names)
	})
}

func TestSpecialistRoutesWrites(t *testing.T) {
	t.Parallel()

	t.Run("create answers 201 with the saved specialist", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		response := routeCall(f.router, http.MethodPost, "/api/specialists", `{"name":"gamma","model":"gpt-gamma","userId":7,"apiKey":"sk-gamma-key","teams":["ops"]}`)
		assertRoute(t, response, routeWant{status: http.StatusCreated, contentType: jsonType})
		got := decodeBody[persistence.Specialist](t, response.Body.String())
		assert.Equal(t, "gamma", got.Name)
		assert.Equal(t, "openai", got.Provider, "the active provider fills an empty one")
		assert.Equal(t, observability.RedactedValue, got.APIKey)
		assert.Equal(t, []string{"ops"}, got.Teams)

		stored, found, err := f.app.specStore.GetByName(t.Context(), systemUserID, "gamma")
		require.NoError(t, err)
		require.True(t, found, "the body's userId must not choose the owner")
		assert.Equal(t, "sk-gamma-key", stored.APIKey)
	})

	t.Run("update names the specialist from the path", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		response := routeCall(f.router, http.MethodPut, "/api/specialists/beta", `{"name":"renamed","model":"gpt-beta-2"}`)
		assertRoute(t, response, routeWant{status: http.StatusOK, contentType: jsonType})
		got := decodeBody[persistence.Specialist](t, response.Body.String())
		assert.Equal(t, "beta", got.Name)
		assert.Equal(t, "gpt-beta-2", got.Model)
	})

	t.Run("delete answers 204 with no body, also for a name that does not exist", func(t *testing.T) {
		t.Parallel()
		f := newAgentRouteFixture(t, false)
		for _, name := range []string{"beta", "missing", "foreign"} {
			response := routeCall(f.router, http.MethodDelete, "/api/specialists/"+name, "")
			assertRoute(t, response, routeWant{status: http.StatusNoContent})
			assert.Empty(t, response.Body.String())
		}
		_, found, err := f.app.specStore.GetByName(t.Context(), systemUserID, "beta")
		require.NoError(t, err)
		assert.False(t, found)
		_, found, err = f.app.specStore.GetByName(t.Context(), 7, "foreign")
		require.NoError(t, err)
		assert.True(t, found, "another account's specialist is out of reach")
		team, _, err := f.app.teamStore.GetByName(t.Context(), systemUserID, "ops")
		require.NoError(t, err)
		assert.Equal(t, []string{"alpha"}, team.Members, "a deleted specialist leaves its teams")
	})
}

// With account sign-in configured (kept until P02) a request that carries no
// account is challenged before the method or the path is looked at.
func TestSpecialistRoutesChallengeWithoutAccount(t *testing.T) {
	t.Parallel()
	f := newAgentRouteFixture(t, true)
	for _, path := range []string{"/api/specialists", "/api/specialists/", "/api/specialists/alpha", "/api/specialists/defaults", "/api/status"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			response := routeCall(f.router, method, path, "")
			assertRoute(t, response, routeWant{http.StatusUnauthorized, plainText, "unauthorized\n"})
			assert.Equal(t, `Bearer realm="sio"`, response.Header().Get("WWW-Authenticate"), "%s %s", method, path)
		}
	}
}
