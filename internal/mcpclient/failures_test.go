package mcpclient

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/tools"
)

func TestRegisterFromConfigRecordsFailures(t *testing.T) {
	m := NewManager()
	reg := tools.NewRegistry()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg := config.MCPConfig{Servers: []config.MCPServerConfig{
		{Name: "broken", Command: "manifold-nonexistent-binary"},
	}}
	err := m.RegisterFromConfig(ctx, reg, cfg)
	require.NoError(t, err) // registration is non-fatal

	failures := m.Failures()
	require.Contains(t, failures, "broken")
	require.NotEmpty(t, failures["broken"])
}

func TestRegisterOneRecordsAndClearsFailures(t *testing.T) {
	t.Parallel()
	m := NewManager()
	reg := tools.NewRegistry()
	// Neither command nor URL fails before any process or socket starts.
	require.Error(t, m.RegisterOne(t.Context(), reg, config.MCPServerConfig{Name: "persisted"}))
	require.Contains(t, m.Failures(), "persisted")
	// The returned map is a copy.
	m.Failures()["other"] = "x"
	require.NotContains(t, m.Failures(), "other")
	m.RemoveOne("persisted", reg)
	require.Empty(t, m.Failures())
	require.Error(t, m.RegisterOne(t.Context(), reg, config.MCPServerConfig{Name: ""}))
	require.Empty(t, m.Failures(), "a nameless server has no row to mark")
	var nilManager *Manager
	require.Empty(t, nilManager.Failures())
}

func TestPoolReportsSharedFailures(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.MCP.Servers = []config.MCPServerConfig{{Name: "configured"}}
	pool := NewMCPServerPool(cfg)
	t.Cleanup(pool.Close)
	require.NoError(t, pool.RegisterFromConfig(t.Context(), tools.NewRegistry()))
	require.Contains(t, pool.Failures(), "configured")
}

func TestManagerConcurrentRegisterAndRemove(t *testing.T) {
	t.Parallel()
	m := NewManager()
	reg := tools.NewRegistry()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = m.RegisterOne(t.Context(), reg, config.MCPServerConfig{Name: "s"}) })
		wg.Go(func() { m.RemoveOne("s", reg) })
		wg.Go(func() { _ = m.Failures(); _ = m.ToolNames("s") })
	}
	wg.Wait()
	m.Close()
}
