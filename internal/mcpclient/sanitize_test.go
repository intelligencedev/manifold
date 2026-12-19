package mcpclient

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	mcppkg "github.com/modelcontextprotocol/go-sdk/mcp"

	"manifold/internal/tools"
)

func TestSanitizeSchema_ObjectAddsProperties(t *testing.T) {
	s := map[string]any{"type": "object"}
	sanitizeSchema(s, "")
	if props, ok := s["properties"].(map[string]any); !ok || props == nil {
		t.Fatalf("expected properties map, got %#v", s["properties"])
	}
}

func TestSanitizeSchema_ArrayAddsItems(t *testing.T) {
	s := map[string]any{"type": "array"}
	sanitizeSchema(s, "")
	v, ok := s["items"].(map[string]any)
	if !ok || v == nil {
		t.Fatalf("expected items map, got %#v", s["items"])
	}
	if v["type"] != "string" {
		t.Fatalf("expected default items.type string, got %v", v["type"])
	}
}

func TestSanitizeSchema_CompositionAndRequiredNormalization(t *testing.T) {
	// Build a schema with oneOf and required as []any
	top := map[string]any{
		"oneOf": []any{
			map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{}}, "required": []any{"a"}},
		},
		"required": []any{"root"},
	}
	sanitizeSchema(top, "")
	// Ensure nested required normalized to []string
	one := top["oneOf"].([]any)[0].(map[string]any)
	if _, ok := one["required"].([]string); !ok {
		t.Fatalf("expected nested required to be []string, got %#v", one["required"])
	}
	if _, ok := top["required"].([]string); !ok {
		t.Fatalf("expected top required to be []string, got %#v", top["required"])
	}
}

func TestMCPTool_JSONSchema_DefaultsAndDescription(t *testing.T) {
	// Create a tool with nil InputSchema to exercise defaults
	tool := &mcpTool{server: "s", session: nil, tool: &mcppkg.Tool{Name: "t", Description: "d", InputSchema: nil}}
	out := tool.JSONSchema()
	// Should include parameters with type object and properties map
	params, ok := out["parameters"].(map[string]any)
	if !ok {
		t.Fatalf("expected parameters map, got %#v", out["parameters"])
	}
	if params["type"] != "object" {
		t.Fatalf("expected object type, got %v", params["type"])
	}
	if _, ok := params["properties"].(map[string]any); !ok {
		t.Fatalf("expected properties map, got %#v", params["properties"])
	}
	if out["description"] != "d" {
		t.Fatalf("expected description d, got %v", out["description"])
	}
	// Ensure we can marshal to JSON
	if _, err := json.Marshal(out); err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
}

func TestDedupeMCPToolNameAndAliases(t *testing.T) {
	cases := []struct {
		server    string
		tool      string
		canonical string
		legacy    string
	}{
		{"brave", "brave_web_search", "brave_web_search", "brave_brave_web_search"},
		{"Brave", "brave_web_search", "Brave_web_search", "Brave_brave_web_search"},
		{"github", "search_issues", "github_search_issues", ""},
		{"brave", "brave_", "brave_brave_", ""},
		{"my server", "my_server_ping", "my_server_ping", "my_server_my_server_ping"},
	}
	for _, tc := range cases {
		canonical, legacy := dedupeMCPToolName(tc.server, tc.tool)
		if canonical != tc.canonical || legacy != tc.legacy {
			t.Fatalf("dedupeMCPToolName(%q, %q) = (%q, %q), want (%q, %q)", tc.server, tc.tool, canonical, legacy, tc.canonical, tc.legacy)
		}
	}

	deduped := &mcpTool{server: "brave", tool: &mcppkg.Tool{Name: "brave_web_search"}}
	if got := deduped.Name(); got != "brave_web_search" {
		t.Fatalf("expected deduplicated name brave_web_search, got %q", got)
	}
	if aliases := deduped.Aliases(); len(aliases) != 1 || aliases[0] != "brave_brave_web_search" {
		t.Fatalf("expected legacy alias [brave_brave_web_search], got %#v", aliases)
	}

	colliding := &mcpTool{server: "brave", keepLegacyName: true, tool: &mcppkg.Tool{Name: "brave_web_search"}}
	if got := colliding.Name(); got != "brave_brave_web_search" {
		t.Fatalf("expected colliding name brave_brave_web_search, got %q", got)
	}
	if aliases := colliding.Aliases(); len(aliases) != 0 {
		t.Fatalf("expected no aliases when keeping legacy name, got %#v", aliases)
	}
}

type registeredTool string

func (n registeredTool) Name() string               { return string(n) }
func (n registeredTool) JSONSchema() map[string]any { return map[string]any{} }
func (n registeredTool) Call(context.Context, json.RawMessage) (any, error) {
	return nil, nil
}

func TestLegacyNamedToolsAvoidsTakenNames(t *testing.T) {
	list := func(names ...string) []*mcppkg.Tool {
		out := make([]*mcppkg.Tool, 0, len(names))
		for _, name := range names {
			out = append(out, &mcppkg.Tool{Name: name})
		}
		return out
	}
	cases := []struct {
		name       string
		registered []tools.Tool
		server     string
		discovered []*mcppkg.Tool
		want       map[string]bool
	}{
		{name: "free", server: "brave", discovered: list("brave_web_search"), want: map[string]bool{}},
		{name: "built-in", registered: []tools.Tool{registeredTool("file_read")}, server: "file", discovered: list("file_read"), want: map[string]bool{"file_read": true}},
		{name: "another server", registered: []tools.Tool{&mcpTool{server: "a_b", tool: &mcppkg.Tool{Name: "c"}}}, server: "a", discovered: list("a_b_c"), want: map[string]bool{"a_b_c": true}},
		{name: "same server registered again", registered: []tools.Tool{&mcpTool{server: "brave", tool: &mcppkg.Tool{Name: "brave_x"}}}, server: "brave", discovered: list("brave_x"), want: map[string]bool{}},
		{name: "plain sibling", server: "brave", discovered: list("x", "brave_x"), want: map[string]bool{"brave_x": true}},
		{name: "sibling's legacy name", server: "brave", discovered: list("brave_x", "brave_brave_x"), want: map[string]bool{"brave_brave_x": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := tools.NewRegistry()
			for _, tool := range tc.registered {
				reg.Register(tool)
			}
			if got := legacyNamedTools(reg, tc.server, tc.discovered); !maps.Equal(got, tc.want) {
				t.Fatalf("legacyNamedTools = %v, want %v", got, tc.want)
			}
		})
	}
}
