package realtime

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Session represents one live connection to an upstream realtime model.
type Session interface {
	// Send writes one multimodal input chunk to the upstream model.
	Send(ctx context.Context, chunk InputChunk) error
	// SendToolResult returns a completed Manifold tool execution to the upstream model.
	SendToolResult(ctx context.Context, result ToolOutput) error
	// Interrupt requests cancellation of the active spoken response when supported.
	Interrupt(ctx context.Context) error
	// Events returns the normalized stream of events from the upstream model.
	// The channel is closed when the session terminates.
	Events() <-chan Event
	// Close gracefully shuts down the upstream session and releases resources.
	Close(ctx context.Context) error
}

// Adapter implements protocol-specific connectivity for one realtime backend family.
type Adapter interface {
	Descriptor() AdapterDescriptor
	Validate(cfg SessionConfig) error
	Probe(ctx context.Context, cfg SessionConfig) (ProbeResult, error)
	Open(ctx context.Context, cfg SessionConfig) (Session, error)
}

// Registry stores registered realtime protocol adapters.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

// NewRegistry builds an empty adapter registry.
func NewRegistry(adapters ...Adapter) *Registry {
	r := &Registry{
		adapters: make(map[string]Adapter, len(adapters)),
	}
	for _, a := range adapters {
		if a != nil {
			r.Register(a)
		}
	}
	return r
}

// Register adds or replaces an adapter by its descriptor ID.
func (r *Registry) Register(a Adapter) {
	if a == nil {
		return
	}
	desc := a.Descriptor()
	r.mu.Lock()
	r.adapters[desc.ID] = a
	r.mu.Unlock()
}

// Get returns the adapter registered under id.
func (r *Registry) Get(id string) (Adapter, bool) {
	r.mu.RLock()
	a, ok := r.adapters[id]
	r.mu.RUnlock()
	return a, ok
}

// Descriptors returns all registered adapter descriptors in stable order.
func (r *Registry) Descriptors() []AdapterDescriptor {
	r.mu.RLock()
	out := make([]AdapterDescriptor, 0, len(r.adapters))
	for _, a := range r.adapters {
		out = append(out, a.Descriptor())
	}
	r.mu.RUnlock()
	order := map[string]int{
		AdapterLlamaCPPOmni: 0,
		AdapterOpenAI:       1,
		AdapterOpenRouter:   2,
		AdapterGeminiLive:   3,
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oki := order[out[i].ID]
		oj, okj := order[out[j].ID]
		if oki && okj && oi != oj {
			return oi < oj
		}
		if oki != okj {
			return oki
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Validate dispatches validation to the matching registered adapter.
func (r *Registry) Validate(cfg SessionConfig) error {
	a, ok := r.Get(cfg.Adapter)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownAdapter, cfg.Adapter)
	}
	return a.Validate(cfg)
}
