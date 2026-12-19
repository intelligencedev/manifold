package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"

	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/signals"
)

// Tool is an executable capability the agent can call.
type Tool interface {
	Name() string
	JSONSchema() map[string]any
	Call(ctx context.Context, raw json.RawMessage) (any, error)
}

// Call invokes t and converts a panic into an error, so one faulty tool fails
// its own call instead of crashing the process. Registries call tools only
// through this function.
func Call(ctx context.Context, t Tool, raw json.RawMessage) (val any, err error) {
	if c := signals.CorrelationFrom(ctx); c.RunID != "" {
		ctx = signals.WithCorrelation(ctx, c.ChildSpan())
	}
	if finish := observeDispatch(ctx, t); finish != nil {
		defer func() { finish(err) }()
	}
	defer func() {
		if r := recover(); r != nil {
			observability.LoggerWithTrace(ctx).Error().Str("tool", t.Name()).Interface("panic", r).Str("stack", string(debug.Stack())).Msg("tool_panic")
			err = fmt.Errorf("tool %s panicked: %v", t.Name(), r)
		}
	}()
	return t.Call(ctx, raw)
}

// Registry keeps track of tools and dispatches calls by name.
type Registry interface {
	Schemas() []llm.ToolSchema
	Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error)
	Register(t Tool)
	Unregister(name string)
}

type dispatchRegistryContextKey struct{}
type nestedToolDispatcherContextKey struct{}

// NestedToolDispatcher can handle a tool call launched from inside another
// tool. It returns handled=false when the caller should fall back to normal
// registry dispatch.
type NestedToolDispatcher func(ctx context.Context, name string, raw json.RawMessage, toolCallID string) (payload []byte, handled bool)

// ToolTitleResolver can resolve optional human-readable display titles for registered tools.
type ToolTitleResolver interface {
	ToolTitle(name string) string
}

// ToolOrigin identifies where a tool implementation came from. Origins let
// prompt construction keep remote MCP tools discoverable without inlining
// their full schemas.
type ToolOrigin string

const ToolOriginMCP ToolOrigin = "mcp"

// ToolOriginProvider is implemented by tools that need a non-default origin.
type ToolOriginProvider interface {
	ToolOrigin() ToolOrigin
}

// ToolOriginResolver resolves a tool's origin from a registry.
type ToolOriginResolver interface {
	ToolOrigin(name string) ToolOrigin
}

// ToolAliasProvider is implemented by tools that should remain callable and
// allow-listable under legacy names without emitting duplicate schemas.
type ToolAliasProvider interface {
	Aliases() []string
}

// HiddenTool is implemented by legacy tools kept callable for backwards
// compatibility without emitting duplicate schemas to models or search indices.
type HiddenTool interface {
	HiddenFromSchemas() bool
}

func isHiddenTool(t Tool) bool {
	h, ok := t.(HiddenTool)
	return ok && h.HiddenFromSchemas()
}

// ToolNameResolver maps a tool name or legacy alias to its canonical name.
type ToolNameResolver interface {
	ResolveToolName(name string) string
}

// ResolveToolName resolves a tool name or legacy alias against reg.
func ResolveToolName(reg Registry, name string) string {
	name = normalizeToolName(name)
	if reg == nil {
		return name
	}
	if resolver, ok := reg.(ToolNameResolver); ok {
		return resolver.ResolveToolName(name)
	}
	return name
}

// ToolLookup is implemented by registries that can return a registered tool.
type ToolLookup interface {
	LookupTool(name string) (Tool, bool)
}

// LookupTool returns the tool that owns name, whether as its canonical name or
// as a legacy alias. Hidden tools are included.
func LookupTool(reg Registry, name string) (Tool, bool) {
	if lookup, ok := reg.(ToolLookup); ok {
		return lookup.LookupTool(name)
	}
	return nil, false
}

// Origin returns a tool's origin, or the empty value for built-in and
// workflow tools.
func Origin(reg Registry, name string) ToolOrigin {
	if reg == nil {
		return ""
	}
	if resolver, ok := reg.(ToolOriginResolver); ok {
		return resolver.ToolOrigin(name)
	}
	return ""
}

// WithDispatchRegistry records the active registry view for composite tools
// that dispatch other tools internally.
func WithDispatchRegistry(ctx context.Context, reg Registry) context.Context {
	if ctx == nil || reg == nil {
		return ctx
	}
	return context.WithValue(ctx, dispatchRegistryContextKey{}, reg)
}

// DispatchRegistryFromContext returns the active registry view, if one was
// attached by a Registry implementation during Dispatch.
func DispatchRegistryFromContext(ctx context.Context) Registry {
	if ctx == nil {
		return nil
	}
	reg, _ := ctx.Value(dispatchRegistryContextKey{}).(Registry)
	return reg
}

// WithNestedToolDispatcher records a dispatcher used by composite tools that
// need engine-level handling for nested calls such as agent delegation.
func WithNestedToolDispatcher(ctx context.Context, dispatcher NestedToolDispatcher) context.Context {
	if ctx == nil || dispatcher == nil {
		return ctx
	}
	return context.WithValue(ctx, nestedToolDispatcherContextKey{}, dispatcher)
}

// NestedToolDispatcherFromContext returns the active nested dispatcher, if any.
func NestedToolDispatcherFromContext(ctx context.Context) NestedToolDispatcher {
	if ctx == nil {
		return nil
	}
	dispatcher, _ := ctx.Value(nestedToolDispatcherContextKey{}).(NestedToolDispatcher)
	return dispatcher
}

type defaultRegistry struct {
	mu      sync.RWMutex
	byName  map[string]Tool
	aliases map[string]string
	origins map[string]ToolOrigin
	order   []string
}

// filteredRegistry wraps an existing Registry and exposes only a subset of tools
// specified by allowList. If allowList is empty, all tools from the wrapped
// registry are exposed.
type filteredRegistry struct {
	base  Registry
	allow map[string]bool
}

// NewFilteredRegistry builds a Registry that only exposes tool schemas and
// allows dispatch for tools listed in allowList. If allowList is empty, the
// returned registry behaves like the provided base registry.
func NewFilteredRegistry(base Registry, allowList []string) Registry {
	allow := make(map[string]bool, len(allowList))
	for _, n := range allowList {
		allow[normalizeToolName(n)] = true
	}
	return &filteredRegistry{base: base, allow: allow}
}

func normalizeToolName(name string) string {
	switch name {
	case "multi_tool_use.parallel":
		return "multi_tool_use_parallel"
	default:
		return name
	}
}

// NewRegistry returns a basic in-memory registry.
func NewRegistry() Registry {
	return &defaultRegistry{
		byName:  make(map[string]Tool),
		aliases: make(map[string]string),
		origins: make(map[string]ToolOrigin),
		order:   make([]string, 0, 64),
	}
}

// ApplyTopLevelPolicy returns the registry view exposed to the orchestrator
// after applying the top-level enabled flag and optional allow list.
func ApplyTopLevelPolicy(base Registry, enableTools bool, allowList []string) Registry {
	if !enableTools {
		return NewRegistry()
	}
	if len(allowList) == 0 {
		return base
	}
	return NewFilteredRegistry(base, append([]string(nil), allowList...))
}

// SchemaNames returns the currently exposed tool schema names.
func SchemaNames(reg Registry) []string {
	if reg == nil {
		return nil
	}
	schemas := reg.Schemas()
	out := make([]string, 0, len(schemas))
	for _, schema := range schemas {
		out = append(out, schema.Name)
	}
	return out
}

// ToolTitle returns a human-readable display title for a tool, if one is available.
func ToolTitle(reg Registry, name string) string {
	if reg == nil {
		return ""
	}
	if resolver, ok := reg.(ToolTitleResolver); ok {
		return resolver.ToolTitle(name)
	}
	name = normalizeToolName(name)
	for _, schema := range reg.Schemas() {
		if schema.Name == name {
			return schema.Title
		}
	}
	return ""
}

func (r *defaultRegistry) Register(t Tool) {
	name := normalizeToolName(t.Name())
	var origin ToolOrigin
	if provider, ok := t.(ToolOriginProvider); ok {
		origin = provider.ToolOrigin()
	}
	var aliases []string
	if provider, ok := t.(ToolAliasProvider); ok {
		aliases = provider.Aliases()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byName[name]; !exists {
		r.order = append(r.order, name)
	} else {
		r.deleteAliasesLocked(name)
	}
	r.byName[name] = t
	r.origins[name] = origin
	delete(r.aliases, name)
	for _, rawAlias := range aliases {
		alias := normalizeToolName(rawAlias)
		if alias == "" || alias == name {
			continue
		}
		if _, isCanonical := r.byName[alias]; isCanonical {
			continue
		}
		r.aliases[alias] = name
	}
}

func (r *defaultRegistry) deleteAliasesLocked(canonical string) {
	for alias, target := range r.aliases {
		if target == canonical {
			delete(r.aliases, alias)
		}
	}
}

func (r *defaultRegistry) resolveLocked(name string) string {
	name = normalizeToolName(name)
	if _, ok := r.byName[name]; ok {
		return name
	}
	if canonical, ok := r.aliases[name]; ok {
		return canonical
	}
	return name
}

func (r *defaultRegistry) ResolveToolName(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.resolveLocked(name)
}

func (r *defaultRegistry) ToolOrigin(name string) ToolOrigin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.origins[r.resolveLocked(name)]
}

func (r *defaultRegistry) lookup(name string) Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byName[r.resolveLocked(name)]
}

// LookupTool returns the tool registered under name or a legacy alias of it.
func (r *defaultRegistry) LookupTool(name string) (Tool, bool) {
	tool := r.lookup(name)
	return tool, tool != nil
}

func (r *defaultRegistry) ToolTitle(name string) string {
	r.mu.RLock()
	resolved := r.resolveLocked(name)
	tool := r.byName[resolved]
	r.mu.RUnlock()
	if tool == nil {
		return ""
	}
	return strFrom(EnsureToolSchemaTitle(tool.JSONSchema(), resolved)["title"])
}

func (r *defaultRegistry) Unregister(name string) {
	name = normalizeToolName(name)
	r.mu.Lock()
	defer r.mu.Unlock()
	resolved := r.resolveLocked(name)
	if _, exists := r.byName[resolved]; exists {
		delete(r.byName, resolved)
		delete(r.origins, resolved)
		r.deleteAliasesLocked(resolved)
		r.order = slices.DeleteFunc(r.order, func(entry string) bool { return entry == resolved })
	}
}

// A refresh can replace or remove tools as the client asks for schemas.
// Capture one generation, then call tool code without holding the lock.
func (r *defaultRegistry) Schemas() []llm.ToolSchema {
	const maxToolSchemas = 1000
	type entry struct {
		name string
		tool Tool
	}
	r.mu.RLock()
	total := len(r.order)
	n := min(total, maxToolSchemas)
	snapshot := make([]entry, n)
	for i, name := range r.order[:n] {
		snapshot[i] = entry{name, r.byName[name]}
	}
	r.mu.RUnlock()
	if total > n {
		observability.LoggerWithTrace(context.Background()).Warn().Int("total", total).Int("using", n).Msg("tool_schemas_trimmed_for_model_limit")
	}
	out := make([]llm.ToolSchema, 0, n)
	for _, item := range snapshot {
		name, t := item.name, item.tool
		if isHiddenTool(t) {
			continue
		}
		schema := EnsureToolSchemaTitle(t.JSONSchema(), name)
		out = append(out, llm.ToolSchema{
			Name:        name,
			Title:       strFrom(schema["title"]),
			Description: strFrom(schema["description"]),
			Parameters:  mapFrom(schema["parameters"]),
		})
	}
	return out
}

func (f *filteredRegistry) Register(t Tool) {
	f.base.Register(t)
}

func (f *filteredRegistry) Unregister(name string) {
	f.base.Unregister(name)
}

func (f *filteredRegistry) allowed(name string) bool {
	if len(f.allow) == 0 {
		return true
	}
	canonical := ResolveToolName(f.base, name)
	if f.allow[name] || f.allow[canonical] {
		return true
	}
	for entry := range f.allow {
		if ResolveToolName(f.base, entry) == canonical {
			return true
		}
	}
	return false
}

func (f *filteredRegistry) ResolveToolName(name string) string {
	return ResolveToolName(f.base, name)
}

func (f *filteredRegistry) Schemas() []llm.ToolSchema {
	// If allow map is empty, expose all
	if len(f.allow) == 0 {
		return f.base.Schemas()
	}
	src := f.base.Schemas()
	out := make([]llm.ToolSchema, 0, len(src))
	for _, s := range src {
		if f.allowed(s.Name) {
			out = append(out, s)
		}
	}
	return out
}

func (f *filteredRegistry) ToolTitle(name string) string {
	name = normalizeToolName(name)
	if !f.allowed(name) {
		return ""
	}
	return ToolTitle(f.base, name)
}

func (f *filteredRegistry) ToolOrigin(name string) ToolOrigin {
	name = normalizeToolName(name)
	if !f.allowed(name) {
		return ""
	}
	return Origin(f.base, name)
}

func (f *filteredRegistry) Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error) {
	name = normalizeToolName(name)
	if !f.allowed(name) {
		observability.LoggerWithTrace(ctx).Error().Str("tool", name).Msg("tool_not_allowed")
		return []byte(`{"error":"tool not allowed"}`), nil
	}
	return f.base.Dispatch(WithDispatchRegistry(ctx, f), ResolveToolName(f.base, name), raw)
}

func (r *defaultRegistry) Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error) {
	name = normalizeToolName(name)
	t := r.lookup(name)
	if t == nil {
		observability.LoggerWithTrace(ctx).Error().Str("tool", name).Msg("tool_not_found")
		return []byte(`{"error":"tool not found"}`), nil
	}
	val, err := Call(ctx, t, raw)
	if err != nil {
		if errors.Is(err, durable.ErrSuspended) {
			return nil, err
		}
		b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		observability.LoggerWithTrace(ctx).Error().Str("tool", name).Err(err).Msg("tool_error")
		return b, nil
	}
	b, _ := json.Marshal(val)
	return b, nil
}

func strFrom(v any) string         { s, _ := v.(string); return s }
func mapFrom(v any) map[string]any { m, _ := v.(map[string]any); return m }

// Context helpers for propagating an llm.Provider to tools dispatched from
// within a specialist/agent context. Tools may choose to prefer the provider
// found in context when executing (so they use the same model/baseURL/apiKey
// as the invoking agent).
type providerCtxKey struct{}

// WithProvider returns a derived context that carries the given provider.
func WithProvider(ctx context.Context, p llm.Provider) context.Context {
	return context.WithValue(ctx, providerCtxKey{}, p)
}

// ProviderFromContext extracts a provider previously set with WithProvider,
// or nil if none was set.
func ProviderFromContext(ctx context.Context) llm.Provider {
	if ctx == nil {
		return nil
	}
	if v := ctx.Value(providerCtxKey{}); v != nil {
		if p, ok := v.(llm.Provider); ok {
			return p
		}
	}
	return nil
}

// AllowsDelegation checks restrictions the engine would otherwise bypass
// when it intercepts an agent call before Registry.Dispatch.
func AllowsDelegation(reg Registry, name string) bool {
	name = normalizeToolName(name)
	for {
		switch r := reg.(type) {
		case *filteredRegistry:
			if !r.allowed(name) {
				return false
			}
			reg = r.base
		case *overlayRegistry:
			reg = r.base
		case interface{ IsActive(string) bool }:
			return r.IsActive(name)
		default:
			// Agent tools can be engine capabilities without a backing
			// registry entry, including in engines built by embedders.
			return true
		}
	}
}
