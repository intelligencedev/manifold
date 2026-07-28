package agentd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

// MCP configuration is UI-first: mcp.yaml is a one-time import source, so every
// configured server (local stdio included) must reach the encrypted store where
// the Settings UI can manage it.
func TestSeedConfigServersMigratesLocalServers(t *testing.T) {
	store := databases.NewMCPStore(nil)
	a := buildTestApp(t, nil, store)
	a.cfg.MCP.Servers = []config.MCPServerConfig{{
		Name:    "brave",
		Command: "docker",
		Args:    []string{"run", "-i", "--rm", "mcp/brave-search"},
		Env:     map[string]string{"BRAVE_API_KEY": "from-yaml", "BRAVE_MCP_TRANSPORT": "stdio"},
	}}

	a.seedConfigServersToDBIfMissing(context.Background(), systemUserID, nil)

	servers, err := store.List(context.Background(), systemUserID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, "brave", servers[0].Name)
	require.Equal(t, "docker", servers[0].Command)
	require.Equal(t, []string{"run", "-i", "--rm", "mcp/brave-search"}, servers[0].Args)
	require.Equal(t, "from-yaml", servers[0].Env["BRAVE_API_KEY"])
	require.Equal(t, "stdio", servers[0].Env["BRAVE_MCP_TRANSPORT"])
}

func TestSeedConfigServersMigratesRemoteServers(t *testing.T) {
	store := databases.NewMCPStore(nil)
	a := buildTestApp(t, nil, store)
	a.cfg.MCP.Servers = []config.MCPServerConfig{{
		Name:    "remote",
		URL:     "https://example.com/mcp",
		Headers: map[string]string{"X-Team": "core"},
	}}

	a.seedConfigServersToDBIfMissing(context.Background(), systemUserID, nil)

	servers, err := store.List(context.Background(), systemUserID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, "https://example.com/mcp", servers[0].URL)
	require.Equal(t, "core", servers[0].Headers["X-Team"])
}

// A UI edit must never be clobbered by the legacy config file.
func TestSeedConfigServersDoesNotOverwriteExisting(t *testing.T) {
	store := databases.NewMCPStore(nil)
	a := buildTestApp(t, nil, store)
	_, err := store.Upsert(context.Background(), systemUserID, persist.MCPServer{
		Name:    "brave",
		Command: "docker",
		Env:     map[string]string{"BRAVE_API_KEY": "user-edited"},
	})
	require.NoError(t, err)

	a.cfg.MCP.Servers = []config.MCPServerConfig{{
		Name:    "brave",
		Command: "docker",
		Env:     map[string]string{"BRAVE_API_KEY": "from-yaml"},
	}}

	existing, err := store.List(context.Background(), systemUserID)
	require.NoError(t, err)
	a.seedConfigServersToDBIfMissing(context.Background(), systemUserID, existing)

	servers, err := store.List(context.Background(), systemUserID)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, "user-edited", servers[0].Env["BRAVE_API_KEY"])
}
