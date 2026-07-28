package agentd

import (
	"strings"
	"testing"

	"manifold/internal/agent/prompts"
	"manifold/internal/agentd/chat"
	"manifold/internal/config"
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
	// the engine builders use.
	a := previewApp(nil)
	layers := chat.PromptLayers{Memory: true, EnableTools: true, AutoDiscover: true, RequestInfo: true}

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
		cfg.AutoDiscover = false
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
	if blocks["toolDiscoveryInstructions"].Included || blocks["toolDiscoveryDirective"].Included {
		t.Fatalf("discovery blocks reported as included while auto-discovery is off")
	}
	if blocks["memoryInstructions"].Note == "" {
		t.Fatalf("excluded memory block should explain its gate")
	}
	if blocks["baseSystem"].Note != "" {
		t.Fatalf("included block should not carry a gate note: %q", blocks["baseSystem"].Note)
	}
	// The directive is a user-turn block; with discovery off it must be empty.
	if strings.TrimSpace(preview.UserTurnContext) != "" {
		t.Fatalf("user turn context should be empty with discovery off: %q", preview.UserTurnContext)
	}
	if !strings.Contains(preview.SystemPrompt, "Custom base rules.") {
		t.Fatalf("override text missing from the composed preview")
	}
	if strings.Contains(preview.SystemPrompt, "[memory]") {
		t.Fatalf("memory block present while memory is disabled")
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
		{"discovery off", true, false, false},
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
