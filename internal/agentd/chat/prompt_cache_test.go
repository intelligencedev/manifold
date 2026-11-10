package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/prompts"
	"manifold/internal/config"
	"manifold/internal/tools"
)

type cacheTestTool struct {
	name   string
	origin tools.ToolOrigin
}

func (t cacheTestTool) Name() string { return t.name }

func (t cacheTestTool) JSONSchema() map[string]any {
	return map[string]any{"description": "tool " + t.name, "parameters": map[string]any{"type": "object"}}
}

func (t cacheTestTool) Call(context.Context, json.RawMessage) (any, error) { return nil, nil }

func (t cacheTestTool) ToolOrigin() tools.ToolOrigin { return t.origin }

func cacheTestRegistry(mcpNames ...string) tools.Registry {
	reg := tools.NewRegistry()
	reg.Register(cacheTestTool{name: "local_tool"})
	for _, name := range mcpNames {
		reg.Register(cacheTestTool{name: name, origin: tools.ToolOriginMCP})
	}
	return reg
}

func cacheTestLayers(reg tools.Registry, allow ...string) PromptLayers {
	return PromptLayers{
		Memory:       true,
		EnableTools:  true,
		AutoDiscover: true,
		RequestInfo:  true,
		ToolCatalog:  reg,
		AllowTools:   allow,
	}
}

// Loaded tools carry their full definitions in the request's tool array, so the
// prompt never repeats them; unloaded tools appear by name so the model knows
// what tool_search can reach.
func TestComposeSystemPromptPublishesOnlyUnloadedNames(t *testing.T) {
	t.Parallel()

	system := ComposeSystemPrompt(&config.Config{}, "base", cacheTestLayers(cacheTestRegistry("mcp_remote")))

	require.Equal(t, []string{"mcp_remote"}, tools.DiscoveryCatalogNames(system))
	require.NotContains(t, system, "local_tool")
	require.NotContains(t, system, "description: tool mcp_remote")
}

// Allow-list: enabled tools are loaded whatever their origin; everything else
// drops to a name.
func TestComposeSystemPromptHonorsAnAllowList(t *testing.T) {
	t.Parallel()

	reg := cacheTestRegistry("mcp_a", "mcp_b")
	system := ComposeSystemPrompt(&config.Config{}, "base", cacheTestLayers(reg, "mcp_a"))

	require.Equal(t, []string{"local_tool", "mcp_b"}, tools.DiscoveryCatalogNames(system))
	require.NotContains(t, system, "mcp_a,")
}

// The catalog is the only part of the prompt derived from live registry state.
// It sits at the end so everything before it — the part providers cache — is
// byte-identical no matter how the MCP population moves.
func TestConnectingAnMCPServerOnlyChangesTheCatalogSuffix(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	before := ComposeSystemPrompt(cfg, "base", cacheTestLayers(cacheTestRegistry("mcp_a")))
	after := ComposeSystemPrompt(cfg, "base", cacheTestLayers(cacheTestRegistry("mcp_a", "mcp_b")))

	beforePrefix, _ := tools.SplitAtDiscoveryCatalog(before)
	afterPrefix, afterCatalog := tools.SplitAtDiscoveryCatalog(after)
	require.Equal(t, beforePrefix, afterPrefix, "a new MCP server rewrote the stable prefix")
	require.Contains(t, afterCatalog, "mcp_b")
}

// The per-turn directive is the only block that rides on the user turn.
func TestUserTurnCarriesOnlyThePerTurnDirective(t *testing.T) {
	t.Parallel()

	userTurn := ComposeUserPromptContext(&config.Config{}, "", cacheTestLayers(cacheTestRegistry("mcp_remote")))

	require.Contains(t, userTurn, "[tool_discovery_directive]")
	require.Nil(t, tools.DiscoveryCatalogNames(userTurn))
}

// A specialist's stored prompt already carries its catalog; layering must not
// add a second one.
func TestComposeSystemPromptDoesNotDoubleTheCatalog(t *testing.T) {
	t.Parallel()

	layers := cacheTestLayers(cacheTestRegistry("mcp_remote"))
	stored := ComposeSystemPrompt(&config.Config{}, "base", layers)
	again := ComposeSystemPrompt(&config.Config{}, stored, layers)
	require.Equal(t, 1, strings.Count(again, "[/available_tools]"))
}

func TestComposeSystemPromptSkipsTheCatalogWhenToolsAreOff(t *testing.T) {
	t.Parallel()

	layers := cacheTestLayers(cacheTestRegistry("mcp_remote"))
	layers.EnableTools = false
	require.Nil(t, tools.DiscoveryCatalogNames(ComposeSystemPrompt(&config.Config{}, "base", layers)))
}

func TestComposeSystemPromptRefreshesDateBeforeCatalog(t *testing.T) {
	t.Parallel()

	for _, base := range []string{"base", "base\n\n[current_date]\nCurrent date: 2000-01-01\n[/current_date]"} {
		layers := cacheTestLayers(cacheTestRegistry("mcp_remote"))
		stored := ComposeSystemPrompt(&config.Config{}, base, layers)
		again := ComposeSystemPrompt(&config.Config{}, stored, layers)
		require.Equal(t, stored, again)
		require.Equal(t, 1, strings.Count(again, "[current_date]"))
		require.NotContains(t, again, "2000-01-01")
		prefix, catalog := tools.SplitAtDiscoveryCatalog(again)
		require.Contains(t, prefix, "Current date: ")
		require.NotContains(t, catalog, "[current_date]")
		require.True(t, strings.HasPrefix(prefix, prompts.EnsureCurrentDate(base)))
	}
}
