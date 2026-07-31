package agentd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"manifold/internal/agent/prompts"
	"manifold/internal/agentd/chat"
	"manifold/internal/config"
	"manifold/internal/tools"
)

func previewApp(mutate func(*config.Config)) *app {
	cfg := &config.Config{Workdir: "/workspace"}
	cfg.EnableTools = true
	cfg.AutoDiscover = true
	cfg.Memory.Enabled = true
	if mutate != nil {
		mutate(cfg)
	}
	return &app{cfg: cfg}
}

func TestComposePromptPreview_IncludesActiveBlocks(t *testing.T) {
	t.Parallel()

	preview := previewApp(nil).composePromptPreview()
	builtin := prompts.DefaultInstructionBlocks()

	if !strings.Contains(preview.SystemPrompt, "[memory]") {
		t.Fatalf("system preview missing the memory block")
	}
	if !strings.Contains(preview.SystemPrompt, "[tool_discovery]") {
		t.Fatalf("system preview missing the tool discovery block")
	}
	// The directive belongs to the user turn, never the system prompt.
	if strings.Contains(preview.SystemPrompt, "[tool_discovery_directive]") {
		t.Fatalf("directive leaked into the system preview")
	}
	if !strings.Contains(preview.UserTurnContext, builtin.ToolDiscoveryDirective) {
		t.Fatalf("user turn preview missing the directive:\n%s", preview.UserTurnContext)
	}
}

func TestComposePromptPreview_MatchesWhatARunReceives(t *testing.T) {
	t.Parallel()

	// The preview is only trustworthy if it goes through the same composition
	// the engine builders use. The registry matters here: the tool catalog is
	// the largest and most volatile part of the prompt, and it used to be
	// appended separately at each build site.
	a := previewApp(nil)
	a.baseToolRegistry = previewToolRegistry()
	layers := chat.PromptLayers{
		Memory:       true,
		EnableTools:  true,
		AutoDiscover: true,
		RequestInfo:  true,
		ToolCatalog:  a.baseToolRegistry,
	}

	preview := a.composePromptPreview()
	if want := chat.ComposeSystemPrompt(a.cfg, a.composeSystemPrompt(), layers); preview.SystemPrompt != want {
		t.Fatalf("preview system prompt diverged from the builder composition")
	}
	if want := chat.ComposeUserPromptContext(a.cfg, "", layers); preview.UserTurnContext != want {
		t.Fatalf("preview user turn context diverged from the builder composition")
	}
}

func TestComposePromptPreview_ReflectsGatesAndOverrides(t *testing.T) {
	t.Parallel()

	a := previewApp(func(cfg *config.Config) {
		cfg.Memory.Enabled = false
		cfg.PromptOverrides.BaseSystem = "Custom base rules."
	})
	preview := a.composePromptPreview()

	blocks := map[string]promptPreviewBlock{}
	for _, block := range preview.Blocks {
		blocks[block.ID] = block
	}

	if !blocks["baseSystem"].Overridden {
		t.Fatalf("configured base system override was not reported")
	}
	if blocks["memoryInstructions"].Included {
		t.Fatalf("memory block reported as included while memory is off")
	}
	if !blocks["toolDiscoveryInstructions"].Included || !blocks["toolDiscoveryDirective"].Included {
		t.Fatalf("discovery blocks should be included whenever tools are enabled")
	}
	if blocks["memoryInstructions"].Note == "" {
		t.Fatalf("excluded memory block should explain its gate")
	}
	if blocks["baseSystem"].Note != "" {
		t.Fatalf("included block should not carry a gate note: %q", blocks["baseSystem"].Note)
	}
	// The directive is a user-turn block whenever tools are enabled.
	if strings.TrimSpace(preview.UserTurnContext) == "" {
		t.Fatal("user turn context should include discovery guidance when tools are enabled")
	}
	if !strings.Contains(preview.SystemPrompt, "Custom base rules.") {
		t.Fatalf("override text missing from the composed preview")
	}
	if strings.Contains(preview.SystemPrompt, "[memory]") {
		t.Fatalf("memory block present while memory is disabled")
	}
}

// previewTool is a minimal registry entry; only its name and origin reach the
// published catalog.
type previewTool struct {
	name   string
	origin tools.ToolOrigin
}

func (t previewTool) Name() string { return t.name }

func (t previewTool) JSONSchema() map[string]any {
	return map[string]any{"description": "preview tool", "parameters": map[string]any{"type": "object"}}
}

func (t previewTool) Call(context.Context, json.RawMessage) (any, error) { return nil, nil }

func (t previewTool) ToolOrigin() tools.ToolOrigin { return t.origin }

func previewToolRegistry() tools.Registry {
	reg := tools.NewRegistry()
	reg.Register(previewTool{name: "local_tool"})
	reg.Register(previewTool{name: "mcp_remote", origin: tools.ToolOriginMCP})
	return reg
}

// The catalog is the one block generated from live state rather than configured
// text, so the preview is an operator's only view of it.
func TestComposePromptPreview_ReportsThePublishedCatalog(t *testing.T) {
	t.Parallel()

	a := previewApp(nil)
	a.baseToolRegistry = previewToolRegistry()
	preview := a.composePromptPreview()

	if preview.DiscoverableTools != 1 {
		t.Fatalf("want 1 discoverable tool, got %d", preview.DiscoverableTools)
	}
	if got := tools.DiscoveryCatalogNames(preview.SystemPrompt); len(got) != 1 || got[0] != "mcp_remote" {
		t.Fatalf("want mcp_remote by name only, got %v", got)
	}
	// Loaded tools travel in the request's tool array, never the prompt.
	if strings.Contains(preview.SystemPrompt, "local_tool") {
		t.Fatalf("loaded tool leaked into the prompt:\n%s", preview.SystemPrompt)
	}
	if preview.SystemPromptChars != len(preview.SystemPrompt) {
		t.Fatalf("reported size %d does not match the prompt", preview.SystemPromptChars)
	}

	blocks := map[string]promptPreviewBlock{}
	for _, block := range preview.Blocks {
		blocks[block.ID] = block
	}
	catalog, ok := blocks["toolCatalog"]
	if !ok {
		t.Fatal("preview does not report the tool catalog as a block")
	}
	if !catalog.Included || catalog.Note == "" {
		t.Fatalf("catalog block should be included and explained, got %+v", catalog)
	}
	if catalog.Placement != "system" {
		t.Fatalf("catalog belongs in the system prompt, got placement %q", catalog.Placement)
	}
	// The catalog must be the prompt's suffix so the stable prefix caches
	// independently of it.
	if _, suffix := tools.SplitAtDiscoveryCatalog(preview.SystemPrompt); !strings.HasSuffix(strings.TrimSpace(preview.SystemPrompt), strings.TrimSpace(suffix)) || suffix == "" {
		t.Fatalf("catalog is not the prompt suffix:\n%s", preview.SystemPrompt)
	}
}

// The per-turn directive is the only block that rides on the user turn. The
// catalog is a standing reference and belongs in the cached prefix.
func TestComposePromptPreview_KeepsTheCatalogOutOfTheUserTurn(t *testing.T) {
	t.Parallel()

	a := previewApp(nil)
	a.baseToolRegistry = previewToolRegistry()
	preview := a.composePromptPreview()

	if got := tools.DiscoveryCatalogNames(preview.UserTurnContext); got != nil {
		t.Fatalf("name list leaked into the user turn: %v", got)
	}
	if !strings.Contains(preview.UserTurnContext, "[tool_discovery_directive]") {
		t.Fatalf("user turn should carry the per-turn directive:\n%s", preview.UserTurnContext)
	}
}

func TestComposePromptPreview_OmitsCatalogWhenToolsAreOff(t *testing.T) {
	t.Parallel()

	a := previewApp(func(cfg *config.Config) { cfg.EnableTools = false })
	a.baseToolRegistry = previewToolRegistry()
	preview := a.composePromptPreview()

	if preview.DiscoverableTools != 0 {
		t.Fatalf("tools are off, so nothing should be published, got %d", preview.DiscoverableTools)
	}
	if strings.Contains(preview.SystemPrompt, "mcp_remote") {
		t.Fatalf("catalog published while tools are off:\n%s", preview.SystemPrompt)
	}
}

// The two discovery blocks are always gated together; the preview must never
// show one without the other.
func TestComposePromptPreview_DiscoveryBlocksShareOneGate(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name                      string
		enableTools, autoDiscover bool
		want                      bool
	}{
		{"both on", true, true, true},
		{"tools off", false, true, false},
		{"legacy discovery flag off", true, false, true},
		{"both off", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := previewApp(func(cfg *config.Config) {
				cfg.EnableTools = tc.enableTools
				cfg.AutoDiscover = tc.autoDiscover
			})
			blocks := map[string]promptPreviewBlock{}
			for _, block := range a.composePromptPreview().Blocks {
				blocks[block.ID] = block
			}
			system := blocks["toolDiscoveryInstructions"].Included
			directive := blocks["toolDiscoveryDirective"].Included
			if system != tc.want || directive != tc.want {
				t.Fatalf("discovery gate mismatch: system=%v directive=%v want %v", system, directive, tc.want)
			}
		})
	}
}
