package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

type overlayTool struct {
	name, description string
	origin            ToolOrigin
}

func (t overlayTool) Name() string { return t.name }

func (t overlayTool) JSONSchema() map[string]any {
	return map[string]any{
		"title":       t.description,
		"description": t.description,
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func (t overlayTool) ToolOrigin() ToolOrigin { return t.origin }

func (t overlayTool) Call(context.Context, json.RawMessage) (any, error) { return t.description, nil }

// The model must read the schema of the tool that will actually run.
func TestOverlayReplacesTheBaseToolEverywhere(t *testing.T) {
	t.Parallel()
	base := NewRegistry()
	base.Register(overlayTool{name: "first", description: "base first"})
	base.Register(overlayTool{name: "shared", description: "base shared"})
	base.Register(overlayTool{name: "last", description: "base last"})
	reg := NewOverlayRegistry(base, nil, overlayTool{},
		overlayTool{name: "shared", description: "run shared", origin: "run"},
		overlayTool{name: "extra", description: "run extra"},
	)

	descriptions := func() []string {
		var out []string
		for _, schema := range reg.Schemas() {
			result, err := reg.Dispatch(t.Context(), schema.Name, json.RawMessage(`{}`))
			require.NoError(t, err)
			require.JSONEq(t, `"`+schema.Description+`"`, string(result), "schema and dispatch disagree about %s", schema.Name)
			require.Equal(t, schema.Title, ToolTitle(reg, schema.Name))
			out = append(out, schema.Description)
		}
		return out
	}
	require.Equal(t, []string{"base first", "run shared", "base last", "run extra"}, descriptions())
	require.Equal(t, ToolOrigin("run"), Origin(reg, "shared"))

	reg.Unregister("shared")
	require.Equal(t, []string{"base first", "base last", "run extra"}, descriptions())

	// Registration belongs to the shared base and cannot displace a run's tool.
	reg.Register(overlayTool{name: "extra", description: "base extra"})
	require.Equal(t, []string{"base first", "base last", "run extra"}, descriptions())
}
