package mcpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/persistence"
)

// fakeMCPStore is an in-memory persistence.MCPStore for handler tests. It stores
// plaintext because these tests exercise API-layer redaction, not storage
// encryption (which is covered in internal/persistence/databases).
type fakeMCPStore struct {
	servers map[string]persistence.MCPServer
}

func newFakeMCPStore() *fakeMCPStore {
	return &fakeMCPStore{servers: map[string]persistence.MCPServer{}}
}

func (s *fakeMCPStore) Init(context.Context) error { return nil }

func (s *fakeMCPStore) List(_ context.Context, _ int64) ([]persistence.MCPServer, error) {
	out := make([]persistence.MCPServer, 0, len(s.servers))
	for _, server := range s.servers {
		out = append(out, server)
	}
	return out, nil
}

func (s *fakeMCPStore) GetByName(_ context.Context, _ int64, name string) (persistence.MCPServer, bool, error) {
	server, found := s.servers[name]
	return server, found, nil
}

func (s *fakeMCPStore) Upsert(_ context.Context, _ int64, server persistence.MCPServer) (persistence.MCPServer, error) {
	s.servers[server.Name] = server
	return server, nil
}

func (s *fakeMCPStore) Delete(_ context.Context, _ int64, name string) error {
	delete(s.servers, name)
	return nil
}

func testDeps(store persistence.MCPStore) ServerHandlerDeps {
	return ServerHandlerDeps{
		Store:     store,
		Authorize: func(http.ResponseWriter, *http.Request) (int64, bool) { return 1, true },
	}
}

func TestListServersRedactsEnvSecrets(t *testing.T) {
	store := newFakeMCPStore()
	_, err := store.Upsert(context.Background(), 1, persistence.MCPServer{
		Name:    "brave",
		Command: "docker",
		Env: map[string]string{
			"BRAVE_API_KEY":       "super-secret",
			"BRAVE_MCP_TRANSPORT": "stdio",
		},
	})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ServersHandler(testDeps(store))(recorder, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotContains(t, recorder.Body.String(), "super-secret")

	var servers []ServerResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &servers))
	require.Len(t, servers, 1)
	require.Equal(t, []string{"BRAVE_API_KEY"}, servers[0].EnvSecretKeys)
	require.Equal(t, map[string]string{"BRAVE_MCP_TRANSPORT": "stdio"}, servers[0].Env)
}

func TestUpdateServerPreservesOmittedSecret(t *testing.T) {
	store := newFakeMCPStore()
	_, err := store.Upsert(context.Background(), 1, persistence.MCPServer{
		Name:    "brave",
		Command: "docker",
		Env:     map[string]string{"BRAVE_API_KEY": "keep-me", "MODE": "stdio"},
	})
	require.NoError(t, err)

	// The client PUTs back only what it received: no secret value.
	body := `{"command":"docker","env":{"MODE":"http"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/mcp/servers/brave", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	ServerDetailHandler(testDeps(store))(recorder, req)
	require.Equal(t, http.StatusOK, recorder.Code)

	stored, found, err := store.GetByName(context.Background(), 1, "brave")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "keep-me", stored.Env["BRAVE_API_KEY"])
	require.Equal(t, "http", stored.Env["MODE"])

	require.NotContains(t, recorder.Body.String(), "keep-me")
}

func TestUpdateServerReplacesRetypedSecret(t *testing.T) {
	store := newFakeMCPStore()
	_, err := store.Upsert(context.Background(), 1, persistence.MCPServer{
		Name: "brave", Command: "docker",
		Env: map[string]string{"BRAVE_API_KEY": "old"},
	})
	require.NoError(t, err)

	body := `{"command":"docker","env":{"BRAVE_API_KEY":"brand-new"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/mcp/servers/brave", strings.NewReader(body))
	ServerDetailHandler(testDeps(store))(httptest.NewRecorder(), req)

	stored, _, err := store.GetByName(context.Background(), 1, "brave")
	require.NoError(t, err)
	require.Equal(t, "brand-new", stored.Env["BRAVE_API_KEY"])
}

func TestUpdateServerPreservesBearerToken(t *testing.T) {
	store := newFakeMCPStore()
	_, err := store.Upsert(context.Background(), 1, persistence.MCPServer{
		Name: "remote", URL: "https://example.com/mcp", BearerToken: "stored-token",
	})
	require.NoError(t, err)

	body := `{"url":"https://example.com/mcp"}`
	req := httptest.NewRequest(http.MethodPut, "/api/mcp/servers/remote", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	ServerDetailHandler(testDeps(store))(recorder, req)

	stored, _, err := store.GetByName(context.Background(), 1, "remote")
	require.NoError(t, err)
	require.Equal(t, "stored-token", stored.BearerToken)
	require.NotContains(t, recorder.Body.String(), "stored-token")
}

// Config-sourced servers flow through a different response path than DB ones;
// both must redact.
func TestListServersRedactsConfigSourcedSecrets(t *testing.T) {
	deps := testDeps(newFakeMCPStore())
	deps.ConfigServers = func() []config.MCPServerConfig {
		return []config.MCPServerConfig{{
			Name:    "brave",
			Command: "docker",
			Env: map[string]string{
				"BRAVE_API_KEY":       "config-secret",
				"BRAVE_MCP_TRANSPORT": "stdio",
			},
			Headers: map[string]string{"X-Auth-Token": "header-secret"},
		}}
	}
	recorder := httptest.NewRecorder()
	ServersHandler(deps)(recorder, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotContains(t, recorder.Body.String(), "config-secret")
	require.NotContains(t, recorder.Body.String(), "header-secret")

	var servers []ServerResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &servers))
	require.Len(t, servers, 1)
	require.Equal(t, []string{"BRAVE_API_KEY"}, servers[0].EnvSecretKeys)
	require.Equal(t, []string{"X-Auth-Token"}, servers[0].HeaderSecretKeys)
	require.Equal(t, "stdio", servers[0].Env["BRAVE_MCP_TRANSPORT"])
}

// A panic in live unregister must not convert a committed delete into a 5xx —
// the UI previously rolled the row back when that happened.
func TestDeleteServerReturns204WhenRemovePanics(t *testing.T) {
	store := newFakeMCPStore()
	_, err := store.Upsert(context.Background(), 1, persistence.MCPServer{
		Name:    "demo",
		Command: "echo",
	})
	require.NoError(t, err)

	deps := testDeps(store)
	deps.Remove = func(string) { panic("unregister boom") }
	deps.RefreshTools = func() { panic("refresh boom") }

	recorder := httptest.NewRecorder()
	ServerDetailHandler(deps)(recorder, httptest.NewRequest(http.MethodDelete, "/api/mcp/servers/demo", nil))
	require.Equal(t, http.StatusNoContent, recorder.Code)

	_, found, err := store.GetByName(context.Background(), 1, "demo")
	require.NoError(t, err)
	require.False(t, found)
}

func TestCreateServerPreservesStoredTokenOnRedactedUpsert(t *testing.T) {
	t.Parallel()
	store := newFakeMCPStore()
	_, err := store.Upsert(t.Context(), 1, persistence.MCPServer{Name: "remote", BearerToken: "stored-marker"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers", strings.NewReader(`{"name":" remote ","disabled":true}`))
	got := httptest.NewRecorder()
	ServersHandler(testDeps(store))(got, req)
	require.Equal(t, http.StatusCreated, got.Code)
	require.NotContains(t, got.Body.String(), "stored-marker")
	saved, found, err := store.GetByName(t.Context(), 1, "remote")
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, saved.Disabled)
	require.Equal(t, "stored-marker", saved.BearerToken)
}
