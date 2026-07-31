package anthropic

import (
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/tools"
)

const cachedSystemWithCatalog = "[rules]\n- Be helpful.\n[/rules]\n\n[tool_discovery]\n- Read [available_tools] for unloaded tools.\n[/tool_discovery]\n\n[available_tools]\nTools that exist but are not loaded.\nmcp__gh__issue, mcp__slack__send\n[/available_tools]"

// The [available_tools] suffix is the only part of the system prompt derived
// from live registry state. Splitting it into its own cached block means an MCP
// server connecting re-writes just that segment while the instruction prefix
// keeps hitting the cache.
func TestAdaptMessagesSplitsTheCatalogIntoItsOwnCacheSegment(t *testing.T) {
	t.Parallel()

	system, _, err := adaptMessages(
		[]llm.Message{
			{Role: "system", Content: cachedSystemWithCatalog},
			{Role: "user", Content: "hi"},
		},
		config.AnthropicPromptCacheConfig{Enabled: true, CacheSystem: true},
	)
	if err != nil {
		t.Fatalf("adaptMessages error: %v", err)
	}
	if len(system) != 2 {
		t.Fatalf("want 2 system blocks, got %d: %#v", len(system), system)
	}
	prefix, catalog := system[0], system[1]
	if tools.DiscoveryCatalogNames(prefix.Text) != nil {
		t.Fatalf("catalog names leaked into the stable prefix block: %q", prefix.Text)
	}
	if got := tools.DiscoveryCatalogNames(catalog.Text); len(got) != 2 {
		t.Fatalf("catalog block should carry the names, got %v", got)
	}
	// Both blocks need a breakpoint: the prefix one is what survives a catalog
	// change, the catalog one extends the cache when nothing changed.
	if prefix.CacheControl.TTL == "" || catalog.CacheControl.TTL == "" {
		t.Fatalf("both system blocks need cache_control, got %#v / %#v", prefix.CacheControl, catalog.CacheControl)
	}
}

// A prompt whose instructions merely mention the marker has no catalog to
// isolate and must stay a single block, keeping the breakpoint budget for
// conversations that need it.
func TestAdaptMessagesDoesNotSplitWithoutACatalog(t *testing.T) {
	t.Parallel()

	system, _, err := adaptMessages(
		[]llm.Message{
			{Role: "system", Content: "[tool_discovery]\n- Read [available_tools] for unloaded tools.\n[/tool_discovery]"},
			{Role: "user", Content: "hi"},
		},
		config.AnthropicPromptCacheConfig{Enabled: true, CacheSystem: true},
	)
	if err != nil {
		t.Fatalf("adaptMessages error: %v", err)
	}
	if len(system) != 1 {
		t.Fatalf("want 1 system block, got %d: %#v", len(system), system)
	}
	if system[0].CacheControl.TTL == "" {
		t.Fatalf("single system block still needs its breakpoint: %#v", system[0])
	}
}

// With caching off the split is pointless; the prompt should pass through as
// one block exactly as before.
func TestAdaptMessagesKeepsOneBlockWhenCachingIsOff(t *testing.T) {
	t.Parallel()

	system, _, err := adaptMessages(
		[]llm.Message{
			{Role: "system", Content: cachedSystemWithCatalog},
			{Role: "user", Content: "hi"},
		},
		config.AnthropicPromptCacheConfig{},
	)
	if err != nil {
		t.Fatalf("adaptMessages error: %v", err)
	}
	if len(system) != 1 {
		t.Fatalf("want 1 system block without caching, got %d", len(system))
	}
}
