package mcpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"manifold/internal/persistence"

	"github.com/stretchr/testify/require"
)

func TestServerTargetChangeRequiresNewConnection(t *testing.T) {
	t.Parallel()
	for _, existing := range []persistence.MCPServer{
		{URL: "https://models.invalid/mcp", BearerToken: "private"},
		{URL: "https://models.invalid/mcp", OAuthRefreshToken: "private"},
		{URL: "https://models.invalid/mcp", Headers: map[string]string{"Authorization": "private"}},
		{Command: "fixture", Args: []string{"existing"}, Env: map[string]string{"API_KEY": "private"}},
	} {
		store := newFakeMCPStore()
		existing.Name = "stored"
		store.servers[existing.Name] = existing
		for _, tc := range []struct {
			handler      http.HandlerFunc
			method, path string
		}{
			{ServerDetailHandler(testDeps(store)), "PUT", "/api/mcp/servers/stored"},
			{ValidateHandler(testDeps(store)), "POST", "/api/mcp/servers/validate"},
		} {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(`{"name":"stored","disabled":true,"command":"fixture","args":["new"]}`))
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			require.Equal(t, http.StatusConflict, rec.Code)
			require.NotContains(t, rec.Body.String(), "private")
			require.Equal(t, existing, store.servers["stored"])
		}
	}
}

type lockedMCPStore struct{ *fakeMCPStore }

func (s lockedMCPStore) GetByName(context.Context, int64, string) (persistence.MCPServer, bool, error) {
	return persistence.MCPServer{}, false, errors.New("private database failure")
}

func TestUnavailableCredentialsStopSave(t *testing.T) {
	t.Parallel()
	store := lockedMCPStore{newFakeMCPStore()}
	for _, tc := range []struct {
		method, path string
		handler      http.HandlerFunc
	}{
		{"POST", "/api/mcp/servers/validate", ValidateHandler(testDeps(store))},
		{"PUT", "/api/mcp/servers/local", ServerDetailHandler(testDeps(store))},
		{"DELETE", "/api/mcp/servers/local", ServerDetailHandler(testDeps(store))},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(`{"name":"local","command":"unavailable-fixture","disabled":true}`))
		tc.handler(rec, req)
		require.GreaterOrEqual(t, rec.Code, 500)
		require.NotContains(t, rec.Body.String(), "private")
		require.Empty(t, store.servers)
	}
}

func TestServerEditsPreserveAuthenticationLifetime(t *testing.T) {
	t.Parallel()
	now := time.Unix(123456, 0)
	stored := persistence.MCPServer{OAuthAccessToken: "private", OAuthRefreshToken: "refresh", OAuthExpiresAt: now, OAuthScopes: []string{"read"}, OAuthProvider: "example"}
	merged := mergeStoredSecrets(stored, persistence.MCPServer{})
	require.Equal(t, stored, merged)
}

func TestHeaderValuesStayInStorage(t *testing.T) {
	t.Parallel()
	s := persistence.MCPServer{Headers: map[string]string{"Authorization": "private", "Cookie": "private", "X-Custom": "private"}}
	view := redactServer(s, "db", "connected")
	require.Empty(t, view.Headers)
	require.Equal(t, []string{"Authorization", "Cookie", "X-Custom"}, view.HeaderSecretKeys)
	require.Equal(t, s.Headers, mergeStoredSecrets(s, persistence.MCPServer{}).Headers)
}
