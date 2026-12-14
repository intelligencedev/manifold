package agentd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/secrets"
)

func TestMCPRoutesOwnerAndRedaction(t *testing.T) {
	t.Parallel()
	codec, err := secrets.NewCodec([]byte(strings.Repeat("k", 32)))
	require.NoError(t, err)
	store := databases.NewSQLiteMCPStoreWithCodec(openAgentdTestSQLite(t), codec)
	for owner, name := range map[int64]string{systemUserID: "local tools", 7: "foreign"} {
		_, err := store.Upsert(t.Context(), owner, persistence.MCPServer{Name: name, Disabled: true, BearerToken: "secret-marker"})
		require.NoError(t, err)
	}
	router := desktopRouter(t, &app{cfg: &config.Config{}, singleUser: true, mcpStore: store})
	const servers = "/api/mcp/servers"
	list := routeCall(router, http.MethodGet, servers+"?userId=7", "")
	assertRoute(t, list, routeWant{status: http.StatusOK, contentType: jsonType})
	assert.Equal(t, "no-store", list.Header().Get("Cache-Control"))
	assert.Contains(t, list.Body.String(), "local tools")
	assert.NotContains(t, list.Body.String(), "foreign")
	assert.NotContains(t, list.Body.String(), "secret-marker")

	for _, tc := range []struct {
		method, path, body string
		want               routeWant
	}{
		{http.MethodHead, servers, "", routeWant{405, plainText, "method not allowed\n"}},
		{http.MethodGet, servers + "/", "", routeWant{404, plainText, notFoundPage}},
		{http.MethodPost, servers, "{", routeWant{400, plainText, "bad request\n"}},
		{http.MethodPut, servers + "/local%20tools", "{", routeWant{400, plainText, "bad request\n"}},
		{http.MethodDelete, servers + "/foreign", "", routeWant{404, plainText, "server not found\n"}},
		{http.MethodPut, servers + "/validate", "{}", routeWant{405, plainText, "method not allowed\n"}},
		{http.MethodPost, servers + "/validate", "{}", routeWant{400, plainText, "name required\n"}},
		{http.MethodPost, servers + "/validate", `{"name":"no-target"}`, routeWant{400, plainText, "command or url required\n"}},
		{http.MethodGet, "/api/mcp/oauth/bootstrap", "", routeWant{400, plainText, "serverId required\n"}},
		{http.MethodPost, "/api/mcp/oauth/start", "{", routeWant{400, plainText, "bad request\n"}},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			got := routeCall(router, tc.method, tc.path, tc.body)
			assertRoute(t, got, tc.want)
			assert.Empty(t, got.Header().Get("Allow"))
		})
	}
	_, found, err := store.GetByName(t.Context(), 7, "foreign")
	require.NoError(t, err)
	assert.True(t, found)
}

func TestMCPRoutesChallenge(t *testing.T) {
	t.Parallel()
	router := desktopRouter(t, &app{cfg: &config.Config{Auth: config.AuthConfig{Enabled: true}}, singleUser: true})
	for _, path := range []string{"/api/mcp/servers", "/api/mcp/servers/", "/api/mcp/servers/tools", "/api/mcp/servers/validate"} {
		got := routeCall(router, http.MethodPost, path, "{")
		assertRoute(t, got, routeWant{401, plainText, "unauthorized\n"})
		assert.Equal(t, `Bearer realm="sio"`, got.Header().Get("WWW-Authenticate"), path)
	}
	start := routeCall(router, http.MethodPost, "/api/mcp/oauth/start", "{")
	assertRoute(t, start, routeWant{401, plainText, "unauthorized\n"})
	assert.Empty(t, start.Header().Get("WWW-Authenticate"))
	bootstrap := routeCall(router, http.MethodGet, "/api/mcp/oauth/bootstrap", "")
	assertRoute(t, bootstrap, routeWant{403, plainText, "forbidden\n"})
}
