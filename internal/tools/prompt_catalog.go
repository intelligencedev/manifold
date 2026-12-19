package tools

import (
	"slices"
	"sort"
	"strings"
)

// DiscoveryCatalogMarker opens the block AppendDiscoveryCatalog writes. It is
// exported so instruction text, the Anthropic cache splitter, the settings
// preview, and the context minifier can all name the same section.
const DiscoveryCatalogMarker = "[available_tools]"

// discoveryCatalogClose closes the block, and is what presence checks key on.
// The [tool_discovery] instructions refer to the section by its opening marker,
// so only the closing form is unique to an actually emitted catalog.
const discoveryCatalogClose = "[/available_tools]"

// discoveryCatalogPreface tells the model what the bare name list is for.
// Without it the block reads as an unexplained blob of identifiers.
const discoveryCatalogPreface = "Tools that exist but are not loaded, and so are not callable yet. Pass an exact name to tool_search to load one: it returns that tool's description and schema and makes it callable for the rest of the run."

// BrowserAllowed applies the browser opt-out before discovery. Other bootstrap
// entries control initial visibility, including tools that can be loaded later.
func BrowserAllowed(selected []string) bool {
	return len(selected) == 0 || slices.Contains(selected, "browser")
}

// AppendDiscoveryCatalog publishes, by name alone, the tools an agent can reach
// through tool_search but that are not in its tool list, so the model treats a
// missing capability as one call away rather than unavailable.
//
// Names only, deliberately. Loaded tools already carry their complete
// definitions in the request's tool array, so inlining anything for them is
// duplication; and for unloaded tools, tool_search returns the description and
// schema at the moment they are actually needed. The name list is the entire
// residue that belongs in the prompt.
//
// The block sits at the end of the system prompt. It is the only part derived
// from live registry state, so everything before it stays byte-identical when
// the MCP population changes; the Anthropic adapter additionally gives the
// stable prefix its own cache breakpoint at this marker so a catalog change
// never invalidates it, and providers with implicit prefix caching get the
// same protection from the ordering alone.
//
// Which tools count as loaded mirrors discovery.DiscoverableRegistry's
// bootstrap set: the named tools when selected is non-empty, otherwise every
// local and workflow tool, leaving MCP tools discoverable. Names are sorted so
// registration order cannot churn the block.
//
// Appending is idempotent: a prompt that already carries a catalog is returned
// unchanged.
func AppendDiscoveryCatalog(systemPrompt string, registry Registry, selected []string) string {
	return AppendDiscoveryCatalogWithActive(systemPrompt, registry, nil, selected)
}

// AppendDiscoveryCatalogWithActive behaves like AppendDiscoveryCatalog, except
// that when active implements IsActive(string) bool (or registry itself does),
// it excludes tools that are currently active in that registry rather than
// relying only on the static selected allow-list.
func AppendDiscoveryCatalogWithActive(systemPrompt string, registry Registry, active Registry, selected []string) string {
	if registry == nil || strings.Contains(systemPrompt, discoveryCatalogClose) {
		return systemPrompt
	}

	selectedNames := make(map[string]bool, len(selected))
	for _, name := range selected {
		selectedNames[normalizeToolName(name)] = true
	}
	allowAny := len(selectedNames) == 0
	browserAllowed := BrowserAllowed(selected)

	checker := activeChecker(active)
	if checker == nil {
		checker = activeChecker(registry)
	}

	undiscovered := make([]string, 0)
	for _, schema := range registry.Schemas() {
		name := strings.TrimSpace(schema.Name)
		if name == "" || (name == "browser" && !browserAllowed) {
			continue
		}
		if checker != nil {
			if checker(name) {
				continue
			}
		} else if selectedNames[normalizeToolName(name)] || (allowAny && Origin(registry, name) != ToolOriginMCP) {
			continue
		}
		undiscovered = append(undiscovered, name)
	}
	if len(undiscovered) == 0 {
		return systemPrompt
	}
	sort.Strings(undiscovered)

	catalog := DiscoveryCatalogMarker + "\n" +
		discoveryCatalogPreface + "\n" +
		strings.Join(undiscovered, ", ") + "\n" +
		discoveryCatalogClose

	base := strings.TrimSpace(systemPrompt)
	if base == "" {
		return catalog
	}
	return base + "\n\n" + catalog
}

func activeChecker(reg Registry) func(string) bool {
	if reg == nil {
		return nil
	}
	switch r := reg.(type) {
	case interface{ IsActive(string) bool }:
		return r.IsActive
	case *overlayRegistry:
		base := activeChecker(r.base)
		if base == nil {
			return nil
		}
		return func(name string) bool {
			if r.extra[name] != nil {
				return true
			}
			return base(name)
		}
	case *filteredRegistry:
		base := activeChecker(r.base)
		if base == nil {
			return nil
		}
		return func(name string) bool {
			return r.allowed(normalizeToolName(name)) && base(name)
		}
	default:
		return nil
	}
}

// DiscoveryCatalogNames reads the published names back out of a composed
// prompt, returning nil when no catalog is present. It lives beside the writer
// so the settings preview reports what the model was actually handed instead of
// recomputing the set and risking a different answer.
func DiscoveryCatalogNames(prompt string) []string {
	head, _, found := strings.Cut(prompt, discoveryCatalogClose)
	if !found {
		return nil
	}
	// The writer puts every name on the single line before the close marker.
	lines := strings.Split(strings.TrimRight(head, "\n"), "\n")
	names := make([]string, 0)
	for _, name := range strings.Split(lines[len(lines)-1], ",") {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	return names
}

// SplitAtDiscoveryCatalog cuts a system prompt into its stable prefix and the
// catalog suffix, so providers with explicit cache breakpoints can cache the
// two independently. The suffix is empty when no catalog was emitted. The split
// keys on the opening marker of a real catalog block (an instruction block that
// merely mentions the marker never carries the closing form), so the prefix is
// everything composed before the catalog was appended.
func SplitAtDiscoveryCatalog(systemPrompt string) (prefix, catalog string) {
	if !strings.Contains(systemPrompt, discoveryCatalogClose) {
		return systemPrompt, ""
	}
	idx := strings.LastIndex(systemPrompt, DiscoveryCatalogMarker)
	if idx < 0 {
		return systemPrompt, ""
	}
	return strings.TrimRight(systemPrompt[:idx], "\n"), systemPrompt[idx:]
}
