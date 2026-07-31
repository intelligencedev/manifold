package specialists

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
)

type catalogPlacementTool struct {
	name   string
	origin tools.ToolOrigin
}

func (t catalogPlacementTool) Name() string { return t.name }

func (t catalogPlacementTool) JSONSchema() map[string]any {
	return map[string]any{"description": "tool " + t.name, "parameters": map[string]any{"type": "object"}}
}

func (t catalogPlacementTool) Call(context.Context, json.RawMessage) (any, error) {
	return nil, nil
}

func (t catalogPlacementTool) ToolOrigin() tools.ToolOrigin { return t.origin }

func catalogPlacementRegistry() tools.Registry {
	reg := tools.NewRegistry()
	reg.Register(catalogPlacementTool{name: "local_tool"})
	reg.Register(catalogPlacementTool{name: "mcp_remote", origin: tools.ToolOriginMCP})
	return reg
}

// A specialist's system prompt is built once and reused across that agent's
// runs. Loaded tools travel in the tool array, so the prompt carries only the
// discoverable names.
func TestSpecialistSystemPromptCarriesTheDiscoverableNames(t *testing.T) {
	t.Parallel()

	toolsReg := catalogPlacementRegistry()
	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "k", Model: "m"}}
	list := []config.SpecialistConfig{{Name: "alpha", Description: "first", Model: "m1", EnableTools: true}}
	reg := NewRegistry(base, list, http.DefaultClient, toolsReg)
	reg.SetToolDiscovery(tooldiscovery.NewToolIndex(toolsReg.Schemas()), true, 20)

	a, ok := reg.Get("alpha")
	if !ok {
		t.Fatal("missing specialist")
	}

	if got := tools.DiscoveryCatalogNames(a.System); len(got) != 1 || got[0] != "mcp_remote" {
		t.Fatalf("want mcp_remote listed by name, got %v", got)
	}
	if strings.Contains(a.System, "local_tool") {
		t.Fatalf("loaded tool leaked into the prompt: %q", a.System)
	}
	if !strings.Contains(a.System, "[tool_discovery]") {
		t.Fatalf("specialist system prompt lost the discovery rules: %q", a.System)
	}
	// The specialist catalog stays a user-turn concern; only the tool catalog
	// belongs in the prompt above.
	if !strings.Contains(a.UserPromptContext, "Available specialists you can invoke:") {
		t.Fatalf("specialist addendum lost from the user turn: %q", a.UserPromptContext)
	}
	if tools.DiscoveryCatalogNames(a.UserPromptContext) != nil {
		t.Fatalf("tool catalog leaked into the user turn: %q", a.UserPromptContext)
	}
}

// An allow-listed specialist loads only the tools it is permitted to call;
// everything else is published by name.
func TestSpecialistAllowListPublishesTheRestByName(t *testing.T) {
	t.Parallel()

	toolsReg := catalogPlacementRegistry()
	base := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{APIKey: "k", Model: "m"}}
	list := []config.SpecialistConfig{{
		Name:        "alpha",
		Model:       "m1",
		EnableTools: true,
		AllowTools:  []string{"mcp_remote"},
	}}
	reg := NewRegistry(base, list, http.DefaultClient, toolsReg)
	reg.SetToolDiscovery(tooldiscovery.NewToolIndex(toolsReg.Schemas()), true, 20)

	a, ok := reg.Get("alpha")
	if !ok {
		t.Fatal("missing specialist")
	}
	if got := tools.DiscoveryCatalogNames(a.System); len(got) != 1 || got[0] != "local_tool" {
		t.Fatalf("want the unlisted tool by name only, got %v", got)
	}
	if strings.Contains(a.System, "description: tool mcp_remote") {
		t.Fatalf("allow-listed tool is loaded and must not be inlined: %q", a.System)
	}
}
