package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type promptCatalogTool struct {
	name        string
	description string
	origin      ToolOrigin
}

func (t promptCatalogTool) Name() string { return t.name }

func (t promptCatalogTool) JSONSchema() map[string]any {
	return map[string]any{
		"description": t.description,
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}},
	}
}

func (t promptCatalogTool) Call(context.Context, json.RawMessage) (any, error) { return nil, nil }

func (t promptCatalogTool) ToolOrigin() ToolOrigin { return t.origin }

func TestAppendDiscoveryCatalog_AllowListIncludesSchemasAndNamesOnlyForUnselected(t *testing.T) {
	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "selected", description: "Selected tool"})
	reg.Register(promptCatalogTool{name: "mcp_remote", description: "Remote tool", origin: ToolOriginMCP})

	prompt := AppendDiscoveryCatalog("base", reg, []string{"selected"})
	if want := "name: selected"; !strings.Contains(prompt, want) {
		t.Fatalf("prompt missing selected tool definition: %q", prompt)
	}
	if want := "description: Selected tool"; !strings.Contains(prompt, want) {
		t.Fatalf("prompt missing selected description: %q", prompt)
	}
	if want := `"properties"`; !strings.Contains(prompt, want) {
		t.Fatalf("prompt missing selected schema: %q", prompt)
	}
	if want := "mcp_remote"; !strings.Contains(prompt, want) {
		t.Fatalf("prompt missing unselected name: %q", prompt)
	}
	if strings.Contains(prompt, "description: Remote tool") {
		t.Fatalf("unselected tool description must not be appended: %q", prompt)
	}
}

func TestAppendDiscoveryCatalog_AllowAnyInlinesLocalToolsAndListsMCPNames(t *testing.T) {
	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "local_tool", description: "Local tool"})
	reg.Register(promptCatalogTool{name: "remote_tool", description: "Remote tool", origin: ToolOriginMCP})

	prompt := AppendDiscoveryCatalog("base", reg, nil)
	if !strings.Contains(prompt, "description: Local tool") || !strings.Contains(prompt, `"properties"`) {
		t.Fatalf("allow-any prompt must include the local tool definition: %q", prompt)
	}
	if !strings.Contains(prompt, "remote_tool") {
		t.Fatalf("allow-any prompt missing MCP tool name: %q", prompt)
	}
	if strings.Contains(prompt, "description: Remote tool") {
		t.Fatalf("allow-any must append MCP tools by name only: %q", prompt)
	}
}
