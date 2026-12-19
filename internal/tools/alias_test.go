package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubAliasTool struct {
	name    string
	aliases []string
	origin  ToolOrigin
}

func (t stubAliasTool) Name() string           { return t.name }
func (t stubAliasTool) Aliases() []string      { return t.aliases }
func (t stubAliasTool) ToolOrigin() ToolOrigin { return t.origin }
func (t stubAliasTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.name,
		"title":       "Brave Web Search",
		"description": "Search the web",
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
	}
}
func (t stubAliasTool) Call(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{"ok": true, "tool": t.name}, nil
}

func TestRegistryAliasesResolveWithoutDuplicateSchemas(t *testing.T) {
	t.Parallel()
	reg := NewRegistry()
	reg.Register(stubAliasTool{
		name:    "brave_web_search",
		aliases: []string{"brave_brave_web_search"},
		origin:  ToolOriginMCP,
	})

	require.Equal(t, []string{"brave_web_search"}, SchemaNames(reg))
	require.Equal(t, "brave_web_search", ResolveToolName(reg, "brave_brave_web_search"))
	require.Equal(t, ToolOriginMCP, Origin(reg, "brave_brave_web_search"))
	require.Equal(t, "Brave Web Search", ToolTitle(reg, "brave_brave_web_search"))

	payload, err := reg.Dispatch(context.Background(), "brave_brave_web_search", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"ok":true,"tool":"brave_web_search"}`, string(payload))

	filtered := NewFilteredRegistry(reg, []string{"brave_brave_web_search"})
	require.Equal(t, []string{"brave_web_search"}, SchemaNames(filtered))
	payload, err = filtered.Dispatch(context.Background(), "brave_web_search", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"ok":true,"tool":"brave_web_search"}`, string(payload))

	reg.Unregister("brave_web_search")
	require.Empty(t, SchemaNames(reg))
	require.Equal(t, "brave_brave_web_search", ResolveToolName(reg, "brave_brave_web_search"))
}

func TestAliasesSurviveOverlaysAndFilters(t *testing.T) {
	t.Parallel()
	base := NewRegistry()
	base.Register(stubAliasTool{name: "brave_web_search", aliases: []string{"brave_brave_web_search"}, origin: ToolOriginMCP})

	tool, ok := LookupTool(base, "brave_brave_web_search")
	require.True(t, ok)
	require.Equal(t, "brave_web_search", tool.Name())
	_, ok = LookupTool(base, "missing")
	require.False(t, ok)

	filtered := NewFilteredRegistry(base, []string{"brave_brave_web_search"})
	require.Equal(t, ToolOriginMCP, Origin(filtered, "brave_web_search"))
	require.True(t, AllowsDelegation(filtered, "brave_web_search"))

	overlaid := NewOverlayRegistry(filtered, stubAliasTool{name: "brave_web_search"})
	payload, err := overlaid.Dispatch(context.Background(), "brave_brave_web_search", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"ok":true,"tool":"brave_web_search"}`, string(payload))
	require.Empty(t, Origin(overlaid, "brave_web_search"), "the overlay owns the name")
}
