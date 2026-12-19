package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/tools"
)

const defaultMaxDiscoveredTools = 20

type DiscoverableRegistry struct {
	base           tools.Registry
	index          *ToolIndex
	searchTool     tools.Tool
	maxDiscovered  int
	browserAllowed bool

	mu       sync.RWMutex
	active   map[string]bool
	promoted map[string]bool
}

func NewDiscoverableRegistry(base tools.Registry, index *ToolIndex, bootstrapNames []string, maxDiscovered int) *DiscoverableRegistry {
	if maxDiscovered <= 0 {
		maxDiscovered = defaultMaxDiscoveredTools
	}
	reg := &DiscoverableRegistry{
		base:           base,
		index:          index,
		maxDiscovered:  maxDiscovered,
		browserAllowed: tools.BrowserAllowed(bootstrapNames),
		active:         make(map[string]bool, len(bootstrapNames)),
		promoted:       make(map[string]bool),
	}
	if index != nil {
		if len(bootstrapNames) == 0 {
			for _, schema := range base.Schemas() {
				if tools.Origin(base, schema.Name) != tools.ToolOriginMCP {
					reg.active[schema.Name] = true
				}
			}
		} else {
			for _, name := range bootstrapNames {
				// Saved allow-lists may still hold a legacy alias.
				if result, ok := index.Lookup(tools.ResolveToolName(base, name)); ok {
					reg.active[result.Name] = true
				}
			}
		}
	}
	reg.searchTool = NewSearchTool(index, reg)
	return reg
}

// ForRun shares the immutable index and underlying tools while isolating
// promotion state from other chat turns using the same cached registry.
func (r *DiscoverableRegistry) ForRun() tools.Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fresh := &DiscoverableRegistry{
		base: r.base, index: r.index, maxDiscovered: r.maxDiscovered, browserAllowed: r.browserAllowed,
		active: make(map[string]bool, len(r.active)), promoted: make(map[string]bool),
	}
	fresh.searchTool = NewSearchTool(fresh.index, fresh)
	for name := range r.active {
		if !r.promoted[name] {
			fresh.active[name] = true
		}
	}
	return fresh
}

func (r *DiscoverableRegistry) Register(t tools.Tool) {
	r.base.Register(t)
}

func (r *DiscoverableRegistry) Unregister(name string) {
	name = r.ResolveToolName(name)
	r.base.Unregister(name)
	r.mu.Lock()
	delete(r.active, name)
	delete(r.promoted, name)
	r.mu.Unlock()
}

func (r *DiscoverableRegistry) Schemas() []llm.ToolSchema {
	baseSchemas := r.base.Schemas()
	r.mu.RLock()
	out := make([]llm.ToolSchema, 0, len(baseSchemas)+1)
	for _, schema := range baseSchemas {
		if r.active[schema.Name] {
			out = append(out, schema)
		}
	}
	r.mu.RUnlock()
	searchSchema := tools.EnsureToolSchemaTitle(r.searchTool.JSONSchema(), r.searchTool.Name())
	out = append(out, llm.ToolSchema{
		Name:        r.searchTool.Name(),
		Title:       schemaString(searchSchema["title"]),
		Description: schemaString(searchSchema["description"]),
		Parameters:  schemaMap(searchSchema["parameters"]),
	})
	return out
}

func (r *DiscoverableRegistry) ToolTitle(name string) string {
	if name == r.searchTool.Name() {
		return schemaString(tools.EnsureToolSchemaTitle(r.searchTool.JSONSchema(), name)["title"])
	}
	if !r.IsActive(name) {
		return ""
	}
	return tools.ToolTitle(r.base, name)
}

func (r *DiscoverableRegistry) ToolOrigin(name string) tools.ToolOrigin {
	if name == r.searchTool.Name() {
		return ""
	}
	return tools.Origin(r.base, name)
}

func (r *DiscoverableRegistry) Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error) {
	ctx = tools.WithDispatchRegistry(ctx, r)
	if name == r.searchTool.Name() {
		result, err := tools.Call(ctx, r.searchTool, raw)
		if err != nil {
			if errors.Is(err, durable.ErrSuspended) {
				return nil, err
			}
			payload, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			return payload, nil
		}
		payload, _ := json.Marshal(result)
		return payload, nil
	}
	canonical := r.ResolveToolName(name)
	if !r.canDiscover(canonical) {
		return []byte(`{"error":"tool not allowed"}`), nil
	}
	if (canonical == "ask_agent" || canonical == "agent_call" || canonical == "delegate_to_team") && !r.IsActive(canonical) {
		if r.index != nil {
			if _, ok := r.index.Lookup(canonical); ok {
				payload, _ := json.Marshal(map[string]any{
					"error": "tool not active; call tool_search with names: [\"" + canonical + "\"] to load it first",
				})
				return payload, nil
			}
		}
		return []byte(`{"error":"tool not allowed"}`), nil
	}
	return r.base.Dispatch(ctx, canonical, raw)
}

func (r *DiscoverableRegistry) ResolveToolName(name string) string {
	return tools.ResolveToolName(r.base, name)
}

func (r *DiscoverableRegistry) canDiscover(name string) bool {
	return name != "browser" || r.browserAllowed
}

func (r *DiscoverableRegistry) Promote(names []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	promoted := make([]string, 0, len(names))
	for _, name := range names {
		name = tools.ResolveToolName(r.base, name)
		if !r.canDiscover(name) {
			continue
		}
		if r.index != nil {
			if _, ok := r.index.Lookup(name); !ok {
				continue
			}
		}
		if r.active[name] {
			promoted = append(promoted, name)
			continue
		}
		if len(r.promoted) >= r.maxDiscovered {
			observability.LoggerWithTrace(context.Background()).Warn().Int("maxDiscovered", r.maxDiscovered).Str("tool", name).Msg("tool_discovery_cap_reached")
			continue
		}
		r.active[name] = true
		r.promoted[name] = true
		promoted = append(promoted, name)
	}
	if len(promoted) > 0 {
		observability.LoggerWithTrace(context.Background()).Info().Strs("tools", promoted).Msg("tool_promoted")
	}
	return promoted
}

// IsActive reports whether name, or the tool a legacy alias names, is loaded.
func (r *DiscoverableRegistry) IsActive(name string) bool {
	name = r.ResolveToolName(name)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if name == r.searchTool.Name() {
		return true
	}
	return r.active[name]
}

func schemaString(value any) string {
	text, _ := value.(string)
	return text
}

func schemaMap(value any) map[string]any {
	m, _ := value.(map[string]any)
	return m
}
