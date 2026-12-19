package discovery

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/tools"
)

type fakeTool struct {
	name        string
	description string
	called      bool
}

func (t *fakeTool) Name() string { return t.name }

func (t *fakeTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.name,
		"description": t.description,
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *fakeTool) Call(context.Context, json.RawMessage) (any, error) {
	t.called = true
	return map[string]any{"tool": t.name}, nil
}

func TestDiscoverableRegistryExposesBootstrapAndSearch(t *testing.T) {
	t.Parallel()

	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(&fakeTool{name: "web_fetch", description: "Fetch web pages"})
	reg := NewDiscoverableRegistry(base, NewToolIndex(base.Schemas()), []string{"file_read"}, 5)

	schemas := tools.SchemaNames(reg)
	require.ElementsMatch(t, []string{"file_read", "tool_search"}, schemas)
}

func TestDiscoverableRegistryPromotesViaSearch(t *testing.T) {
	t.Parallel()

	base := tools.NewRegistry()
	webTool := &fakeTool{name: "web_fetch", description: "Fetch web pages"}
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(webTool)
	reg := NewDiscoverableRegistry(base, NewToolIndex(base.Schemas()), []string{"file_read"}, 5)

	_, err := reg.Dispatch(context.Background(), "tool_search", json.RawMessage(`{"query":"fetch web pages"}`))
	require.NoError(t, err)
	require.Contains(t, tools.SchemaNames(reg), "web_fetch")

	_, err = reg.Dispatch(context.Background(), "web_fetch", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, webTool.called)
}

func TestDiscoverableRegistryRespectsCap(t *testing.T) {
	t.Parallel()

	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(&fakeTool{name: "web_fetch", description: "Fetch web pages"})
	base.Register(&fakeTool{name: "apply_patch", description: "Patch files"})
	reg := NewDiscoverableRegistry(base, NewToolIndex(base.Schemas()), []string{"file_read"}, 1)

	promoted := reg.Promote([]string{"web_fetch", "apply_patch"})
	require.Len(t, promoted, 1)
}

func TestDiscoveryRunIsolationAndRecovery(t *testing.T) {
	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "bootstrap"})
	base.Register(&fakeTool{name: "create_tab", description: "open tab"})
	base.Register(&fakeTool{name: "send_mail", description: "send mail"})
	for _, name := range []string{"blender_a", "blender_b", "blender_c", "safari_screenshot", "browser_b", "browser_c"} {
		base.Register(&fakeTool{name: name, description: "screenshot browser"})
	}
	reg := NewDiscoverableRegistry(base, NewToolIndex(base.Schemas()), []string{"bootstrap"}, 4)
	shared := tools.NewOverlayRegistry(reg, &fakeTool{name: "overlay"})
	first := tools.ForRun(shared)
	search := func(r tools.Registry, args string) string {
		b, err := r.Dispatch(t.Context(), "tool_search", json.RawMessage(args))
		require.NoError(t, err)
		return string(b)
	}
	for _, args := range []string{"{}", `{"query":" ","names":[" "]}`, "null"} {
		require.Contains(t, search(first, args), "requires a nonempty query")
	}
	matches := search(first, `{"query":"safari_screenshot"}`)
	require.Contains(t, tools.SchemaNames(first), "safari_screenshot")
	require.Len(t, tools.SchemaNames(first), 6)
	exact := search(first, `{"names":["create_tab"]}`)
	require.Contains(t, exact, `"loaded":true`)
	require.Contains(t, search(first, `{"names":["send_mail"]}`), "Discovery limit reached")
	second := tools.ForRun(shared)
	require.ElementsMatch(t, []string{"bootstrap", "tool_search", "overlay"}, tools.SchemaNames(second))
	tools.RestoreDiscovery(second, tools.LoadedToolNames([]byte(matches)))
	tools.RestoreDiscovery(second, tools.LoadedToolNames([]byte(exact)))
	require.ElementsMatch(t, tools.SchemaNames(first), tools.SchemaNames(second))
	require.ElementsMatch(t, []string{"bootstrap", "tool_search", "overlay"}, tools.SchemaNames(shared))

	for _, name := range []string{"create_tab", "send_mail"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sibling := tools.ForRun(shared)
			result, err := sibling.Dispatch(t.Context(), "tool_search", json.RawMessage(`{"names":["`+name+`","not_permitted"]}`))
			require.NoError(t, err)
			require.Equal(t, []string{name}, tools.LoadedToolNames(result))
			require.ElementsMatch(t, []string{"bootstrap", "tool_search", "overlay", name}, tools.SchemaNames(sibling))
			require.ElementsMatch(t, []string{"bootstrap", "tool_search", "overlay"}, tools.SchemaNames(shared))
		})
	}
}

func TestDiscoverableRegistryForgetsAnUnregisteredTool(t *testing.T) {
	t.Parallel()
	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(&fakeTool{name: "web_fetch", description: "Fetch web pages"})
	index := NewToolIndex(base.Schemas())
	require.Equal(t, []string{"file_read", "web_fetch"}, []string{index.ListAll()[0].Name, index.ListAll()[1].Name})
	require.Empty(t, (*ToolIndex)(nil).ListAll())

	reg := NewDiscoverableRegistry(base, index, []string{"file_read"}, 5)
	require.NotEmpty(t, reg.ToolTitle("file_read"))
	require.NotEmpty(t, reg.ToolTitle("tool_search"))
	require.Empty(t, reg.ToolTitle("web_fetch"), "a tool the model has not loaded stays hidden")
	reg.Promote([]string{"web_fetch"})
	require.NotEmpty(t, reg.ToolTitle("web_fetch"))

	reg.Unregister("web_fetch")
	require.ElementsMatch(t, []string{"file_read", "tool_search"}, tools.SchemaNames(reg))
	reg.Register(&fakeTool{name: "web_fetch", description: "A different tool"})
	require.ElementsMatch(t, []string{"file_read", "tool_search"}, tools.SchemaNames(reg), "a replacement must be discovered again")
	require.Empty(t, reg.ToolOrigin("tool_search"))
}

func TestDiscoverableRegistryGuidesInactiveDelegationToToolSearch(t *testing.T) {
	t.Parallel()
	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(&fakeTool{name: "ask_agent", description: "Ask another specialist"})
	base.Register(&fakeTool{name: "browser", description: "Control browser"})
	index := NewToolIndex(base.Schemas())

	reg := NewDiscoverableRegistry(base, index, []string{"file_read"}, 5)
	payload, err := reg.Dispatch(context.Background(), "ask_agent", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.Contains(t, string(payload), "tool_search")
	require.Contains(t, string(payload), "ask_agent")

	payload, err = reg.Dispatch(context.Background(), "browser", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"error":"tool not allowed"}`, string(payload))
}

type aliasedTool struct {
	*fakeTool
	aliases []string
}

func (t aliasedTool) Aliases() []string { return t.aliases }

// Allow-lists saved before MCP names were shortened still hold the old names.
func TestDiscoverableRegistryAcceptsLegacyAliases(t *testing.T) {
	t.Parallel()
	const name, alias = "brave_web_search", "brave_brave_web_search"
	base := tools.NewRegistry()
	base.Register(&fakeTool{name: "file_read", description: "Read files"})
	base.Register(aliasedTool{&fakeTool{name: name, description: "Search"}, []string{alias}})
	index := NewToolIndex(base.Schemas())

	saved := NewDiscoverableRegistry(base, index, []string{alias}, 5)
	require.Contains(t, tools.SchemaNames(saved), name, "a saved alias must still load its tool")
	require.True(t, saved.IsActive(alias))
	require.Equal(t, saved.ToolTitle(name), saved.ToolTitle(alias))
	require.True(t, tools.AllowsDelegation(saved, alias))

	fresh := NewDiscoverableRegistry(base, index, []string{"file_read"}, 5)
	require.False(t, fresh.IsActive(alias))
	_, err := fresh.Dispatch(context.Background(), "tool_search", json.RawMessage(`{"names":["`+alias+`"]}`))
	require.NoError(t, err)
	require.True(t, fresh.IsActive(name))

	fresh.Unregister(alias)
	require.False(t, fresh.IsActive(name))
}
