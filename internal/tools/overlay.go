package tools

import (
	"context"
	"encoding/json"
	"errors"

	"manifold/internal/durable"
	"manifold/internal/llm"
	"manifold/internal/observability"
)

type overlayRegistry struct {
	base  Registry
	extra map[string]Tool
	order []string
}

// NewOverlayRegistry exposes the base registry plus additional ad hoc tools
// scoped to the current engine/run.
func NewOverlayRegistry(base Registry, extras ...Tool) Registry {
	reg := &overlayRegistry{
		base:  base,
		extra: make(map[string]Tool, len(extras)),
		order: make([]string, 0, len(extras)),
	}
	for _, extra := range extras {
		if extra == nil {
			continue
		}
		name := extra.Name()
		if name == "" {
			continue
		}
		if _, exists := reg.extra[name]; !exists {
			reg.order = append(reg.order, name)
		}
		reg.extra[name] = extra
	}
	return reg
}

func ForRun(reg Registry) Registry {
	if scoped, ok := reg.(interface{ ForRun() Registry }); ok {
		return scoped.ForRun()
	}
	return reg
}

func (r *overlayRegistry) ForRun() Registry {
	extras := make([]Tool, 0, len(r.order))
	for _, name := range r.order {
		extras = append(extras, r.extra[name])
	}
	return NewOverlayRegistry(ForRun(r.base), extras...)
}

// RestoreDiscovery reinstates only tools actually loaded by a checkpointed
// search. Re-running the search could change its ranking or consume new slots.
func RestoreDiscovery(reg Registry, names []string) {
	for {
		overlay, ok := reg.(*overlayRegistry)
		if !ok {
			break
		}
		reg = overlay.base
	}
	promoter, ok := reg.(interface{ Promote([]string) []string })
	if !ok {
		return
	}
	promoter.Promote(names)
}

// LoadedToolNames extracts the active matches before a tool result is clipped.
func LoadedToolNames(payload []byte) []string {
	var results []struct {
		Name   string
		Loaded bool
	}
	if json.Unmarshal(payload, &results) != nil {
		return nil
	}
	var names []string
	for _, result := range results {
		if result.Loaded {
			names = append(names, result.Name)
		}
	}
	return names
}

func (r *overlayRegistry) Schemas() []llm.ToolSchema {
	baseSchemas := r.base.Schemas()
	known := make(map[string]bool, len(baseSchemas)+len(r.extra))
	out := make([]llm.ToolSchema, 0, len(baseSchemas)+len(r.extra))
	for _, schema := range baseSchemas {
		known[schema.Name] = true
		out = append(out, schema)
	}
	for _, name := range r.order {
		extra := r.extra[name]
		if extra == nil || known[name] {
			continue
		}
		schema := EnsureToolSchemaTitle(extra.JSONSchema(), name)
		schema = addCommonWarppIO(schema)
		out = append(out, llm.ToolSchema{
			Name:        name,
			Title:       strFrom(schema["title"]),
			Description: strFrom(schema["description"]),
			Parameters:  mapFrom(schema["parameters"]),
		})
	}
	return out
}

func (r *overlayRegistry) ToolTitle(name string) string {
	if extra := r.extra[name]; extra != nil {
		return strFrom(EnsureToolSchemaTitle(extra.JSONSchema(), name)["title"])
	}
	return ToolTitle(r.base, name)
}

func (r *overlayRegistry) ToolOrigin(name string) ToolOrigin {
	if extra := r.extra[name]; extra != nil {
		if provider, ok := extra.(ToolOriginProvider); ok {
			return provider.ToolOrigin()
		}
		return ""
	}
	return Origin(r.base, name)
}

func (r *overlayRegistry) Dispatch(ctx context.Context, name string, raw json.RawMessage) ([]byte, error) {
	ctx = WithDispatchRegistry(ctx, r)
	if extra := r.extra[name]; extra != nil {
		val, err := Call(ctx, extra, raw)
		if err != nil {
			if errors.Is(err, durable.ErrSuspended) {
				return nil, err
			}
			payload, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			observability.LoggerWithTrace(ctx).Error().Str("tool", name).Err(err).Msg("tool_error")
			return payload, nil
		}
		payload, _ := json.Marshal(val)
		return payload, nil
	}
	return r.base.Dispatch(ctx, name, raw)
}

func (r *overlayRegistry) Register(t Tool) {
	r.base.Register(t)
}

func (r *overlayRegistry) Unregister(name string) {
	r.base.Unregister(name)
	if _, exists := r.extra[name]; !exists {
		return
	}
	delete(r.extra, name)
	filtered := make([]string, 0, len(r.order))
	for _, existing := range r.order {
		if existing != name {
			filtered = append(filtered, existing)
		}
	}
	r.order = filtered
}
