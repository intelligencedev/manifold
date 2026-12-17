package mcpclient

import (
	"context"
	"sync"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	"manifold/internal/tools"
)

// MCPServerPool manages the profile's configured MCP server sessions. The
// profile has one local owner, so every server is shared.
type MCPServerPool struct {
	closeOnce sync.Once
	closed    bool
	sharedMu  sync.Mutex
	mu        sync.RWMutex
	cfg       *config.Config

	// shared holds the profile's MCP sessions
	shared *Manager

	// sharedToolNames tracks tools registered from shared servers (for cleanup)
	sharedToolNames map[string][]string
}

// NewMCPServerPool creates a new MCP server pool.
func NewMCPServerPool(cfg *config.Config) *MCPServerPool {
	return &MCPServerPool{
		cfg:             cfg,
		shared:          NewManager(),
		sharedToolNames: make(map[string][]string),
	}
}

// RegisterFromConfig connects to configured MCP servers and registers tools
// with the shared manager.
func (p *MCPServerPool) RegisterFromConfig(ctx context.Context, reg tools.Registry) error {
	p.sharedMu.Lock()
	defer p.sharedMu.Unlock()
	p.mu.RLock()
	closed := p.closed
	p.mu.RUnlock()
	if closed {
		return context.Canceled
	}
	for _, srv := range p.cfg.MCP.Servers {
		if err := p.shared.RegisterOne(ctx, reg, srv); err != nil {
			log.Warn().Err(err).Str("server", srv.Name).Msg("shared_mcp_register_failed")
			continue
		}

		// Track tool names for this server
		p.mu.Lock()
		p.sharedToolNames[srv.Name] = p.shared.ToolNames(srv.Name)
		p.mu.Unlock()
	}
	return nil
}

// Close prevents further registration and releases the runtime's sessions.
// Session shutdown can call external code.
func (p *MCPServerPool) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.sharedMu.Lock()
		defer p.sharedMu.Unlock()
		p.shared.Close()
	})
}

// Failures reports the shared servers whose most recent registration failed.
func (p *MCPServerPool) Failures() map[string]string {
	p.sharedMu.Lock()
	defer p.sharedMu.Unlock()
	return p.shared.Failures()
}
