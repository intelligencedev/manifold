package mcpapi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/persistence"
)

func TestRedactServerReportsOAuthConfiguration(t *testing.T) {
	t.Parallel()

	unauthenticated := redactServer(persistence.MCPServer{URL: "http://127.0.0.1:32182/mcp"}, "db", "connected")
	require.False(t, unauthenticated.OAuthConfigured)

	oauth := redactServer(persistence.MCPServer{
		URL:           "https://example.com/mcp",
		OAuthProvider: "dynamic",
	}, "db", "needs_auth")
	require.True(t, oauth.OAuthConfigured)
}

func TestRedactSecretMap(t *testing.T) {
	safe, secretKeys := RedactSecretMap(map[string]string{
		"BRAVE_API_KEY":       "super-secret",
		"BRAVE_MCP_TRANSPORT": "stdio",
	})
	require.Equal(t, map[string]string{"BRAVE_MCP_TRANSPORT": "stdio"}, safe)
	require.Equal(t, []string{"BRAVE_API_KEY"}, secretKeys)
}

func TestRedactSecretMapNil(t *testing.T) {
	safe, secretKeys := RedactSecretMap(nil)
	require.Nil(t, safe)
	require.Empty(t, secretKeys)
}

func TestRedactSecretMapSortsSecretKeys(t *testing.T) {
	_, secretKeys := RedactSecretMap(map[string]string{
		"ZED_TOKEN":     "a",
		"ALPHA_API_KEY": "b",
		"PLAIN":         "c",
	})
	require.Equal(t, []string{"ALPHA_API_KEY", "ZED_TOKEN"}, secretKeys)
}

func TestMergeSecretMapPreservesOmitted(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "kept", "MODE": "stdio"}
	incoming := map[string]string{"MODE": "http"} // secret omitted by the redacted client
	require.Equal(t, map[string]string{"BRAVE_API_KEY": "kept", "MODE": "http"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapOverwritesProvided(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "old"}
	incoming := map[string]string{"BRAVE_API_KEY": "new"}
	require.Equal(t, map[string]string{"BRAVE_API_KEY": "new"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapDeletesOnEmptyValue(t *testing.T) {
	stored := map[string]string{"BRAVE_API_KEY": "old", "MODE": "stdio"}
	incoming := map[string]string{"BRAVE_API_KEY": "", "MODE": "stdio"}
	require.Equal(t, map[string]string{"MODE": "stdio"},
		MergeSecretMap(stored, incoming))
}

func TestMergeSecretMapEmptyResultIsNil(t *testing.T) {
	require.Nil(t, MergeSecretMap(nil, nil))
}
