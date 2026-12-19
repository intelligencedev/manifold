package tools

import (
	"context"
	"encoding/json"
	"slices"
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

// Allow-any: every local tool is loaded, so only the MCP population is left to
// publish, by name.
func TestAppendDiscoveryCatalog_AllowAnyPublishesMCPNamesOnly(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "local_tool", description: "Local tool"})
	reg.Register(promptCatalogTool{name: "remote_tool", description: "Remote tool", origin: ToolOriginMCP})

	prompt := AppendDiscoveryCatalog("base", reg, nil)
	if got := DiscoveryCatalogNames(prompt); len(got) != 1 || got[0] != "remote_tool" {
		t.Fatalf("want [remote_tool], got %v\n%s", got, prompt)
	}
	// Loaded tools carry their full definitions in the request's tool array;
	// repeating anything for them in the prompt is pure duplication. And for
	// unloaded tools, tool_search delivers the description and schema on
	// demand — the prompt carries names alone.
	if strings.Contains(prompt, "local_tool") {
		t.Fatalf("loaded tool must not appear in the prompt at all:\n%s", prompt)
	}
	if strings.Contains(prompt, "Remote tool") || strings.Contains(prompt, `"properties"`) {
		t.Fatalf("catalog must not inline descriptions or schemas:\n%s", prompt)
	}
}

// Allow-list: the enabled tools are loaded whatever their origin; everything
// else — including unlisted local tools — is published by name.
func TestAppendDiscoveryCatalog_AllowListPublishesEverythingElseByName(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "enabled_local", description: "Enabled local"})
	reg.Register(promptCatalogTool{name: "other_local", description: "Other local"})
	reg.Register(promptCatalogTool{name: "enabled_mcp", description: "Enabled remote", origin: ToolOriginMCP})
	reg.Register(promptCatalogTool{name: "other_mcp", description: "Other remote", origin: ToolOriginMCP})

	prompt := AppendDiscoveryCatalog("base", reg, []string{"enabled_local", "enabled_mcp"})
	if got := strings.Join(DiscoveryCatalogNames(prompt), ","); got != "other_local,other_mcp" {
		t.Fatalf("want the unlisted tools by name, got %q\n%s", got, prompt)
	}
	if strings.Contains(prompt, "enabled_local") || strings.Contains(prompt, "enabled_mcp") {
		t.Fatalf("allow-listed tools are loaded and must not appear in the prompt:\n%s", prompt)
	}
}

func TestAppendDiscoveryCatalog_OmitsBlockWhenEverythingIsLoaded(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "local_tool", description: "Local tool"})

	if prompt := AppendDiscoveryCatalog("base", reg, nil); prompt != "base" {
		t.Fatalf("nothing is discoverable, so no block should be added: %q", prompt)
	}
}

// Specialists carry a catalog baked into their stored system prompt, and the
// engine builders layer one on too. Without idempotency that agent would ship
// the block twice on every request.
func TestAppendDiscoveryCatalog_DoesNotAppendTwice(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "remote_tool", origin: ToolOriginMCP})

	once := AppendDiscoveryCatalog("base", reg, nil)
	if twice := AppendDiscoveryCatalog(once, reg, nil); twice != once {
		t.Fatalf("catalog appended a second time:\n%s", twice)
	}
}

// The [tool_discovery] block tells the model to read [available_tools], so the
// opening marker appears in instruction text on every tool-enabled run. Only an
// emitted catalog carries the closing marker, and detection must key on that or
// the catalog silently stops being published.
func TestAppendDiscoveryCatalog_MentionOfTheMarkerIsNotACatalog(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "remote_tool", origin: ToolOriginMCP})

	instructions := "[tool_discovery]\n- The " + DiscoveryCatalogMarker + " block lists unloaded tools.\n[/tool_discovery]"
	prompt := AppendDiscoveryCatalog(instructions, reg, nil)
	if got := DiscoveryCatalogNames(prompt); len(got) != 1 || got[0] != "remote_tool" {
		t.Fatalf("catalog was suppressed by a mention of its own marker: %v\n%s", got, prompt)
	}
}

func TestAppendDiscoveryCatalog_SortsNamesForCacheStability(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "zeta", origin: ToolOriginMCP})
	reg.Register(promptCatalogTool{name: "alpha", origin: ToolOriginMCP})

	prompt := AppendDiscoveryCatalog("base", reg, nil)
	if !strings.Contains(prompt, "alpha, zeta") {
		t.Fatalf("catalog names should be sorted: %q", prompt)
	}
}

func TestDiscoveryCatalogNames_ReturnsNilWithoutACatalog(t *testing.T) {
	t.Parallel()

	if got := DiscoveryCatalogNames("no catalog here"); got != nil {
		t.Fatalf("want nil, got %v", got)
	}
}

// The split feeds the Anthropic adapter's cache breakpoints: the stable
// instructions and the volatile catalog cache independently, so an MCP server
// connecting re-writes only the catalog segment.
func TestSplitAtDiscoveryCatalog(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	reg.Register(promptCatalogTool{name: "remote_tool", origin: ToolOriginMCP})

	instructions := "[tool_discovery]\n- Read " + DiscoveryCatalogMarker + " for unloaded tools.\n[/tool_discovery]"
	prompt := AppendDiscoveryCatalog(instructions, reg, nil)

	prefix, catalog := SplitAtDiscoveryCatalog(prompt)
	if prefix != instructions {
		t.Fatalf("prefix must be exactly the pre-catalog prompt:\n%q", prefix)
	}
	if !strings.HasPrefix(catalog, DiscoveryCatalogMarker) || !strings.Contains(catalog, "remote_tool") {
		t.Fatalf("catalog segment malformed:\n%q", catalog)
	}
	// A mention of the marker without a real catalog must not split: cutting
	// the prompt mid-instructions would put the boundary in different places
	// across runs and defeat the extra breakpoint entirely.
	if p, c := SplitAtDiscoveryCatalog(instructions); p != instructions || c != "" {
		t.Fatalf("split on a mere mention: %q / %q", p, c)
	}
}

func TestBrowserAllowed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		names []string
		want  bool
	}{{nil, true}, {[]string{"browser"}, true}, {[]string{"web_fetch"}, false}} {
		if got := BrowserAllowed(tc.names); got != tc.want {
			t.Errorf("BrowserAllowed(%v) = %v", tc.names, got)
		}
	}
}

type fakeActiveRegistry struct {
	Registry
	active map[string]bool
}

func (f fakeActiveRegistry) IsActive(name string) bool { return f.active[name] }

func TestAppendDiscoveryCatalogWithActiveExcludesLiveTools(t *testing.T) {
	t.Parallel()
	catalog := NewRegistry()
	catalog.Register(promptCatalogTool{name: "alpha"})
	catalog.Register(promptCatalogTool{name: "beta"})
	catalog.Register(promptCatalogTool{name: "gamma", origin: ToolOriginMCP})

	active := fakeActiveRegistry{Registry: catalog, active: map[string]bool{"beta": true, "gamma": true}}
	overlay := NewOverlayRegistry(active, promptCatalogTool{name: "alpha"})
	// Even though static selected list is empty, live active+overlay state excludes alpha, beta, and gamma.
	if prompt := AppendDiscoveryCatalogWithActive("base", catalog, overlay, []string{"only_other"}); prompt != "base" {
		t.Fatalf("expected all active/overlay tools excluded from catalog, got:\n%s", prompt)
	}

	// Only inactive tools appear when some are inactive.
	active2 := fakeActiveRegistry{Registry: catalog, active: map[string]bool{"beta": true}}
	prompt := AppendDiscoveryCatalogWithActive("base", catalog, active2, []string{"alpha", "beta", "gamma"})
	names := DiscoveryCatalogNames(prompt)
	if !slices.Equal(names, []string{"alpha", "gamma"}) {
		t.Fatalf("expected [alpha gamma], got %v", names)
	}
}
