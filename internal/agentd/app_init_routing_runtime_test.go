package agentd

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/mcpclient"
	"manifold/internal/tools"
)

// runtimeFixture is one simulated desktop runtime: its own workdir, MCP
// pool, registry and invalidation recorder.
type runtimeFixture struct {
	cancel      context.CancelFunc
	pool        *mcpclient.MCPServerPool
	project     string
	path        string
	mu          sync.Mutex
	invalidated []string
	changed     int
}

func newRuntimeFixture(t *testing.T, project string) (*runtimeFixture, func() error, func() error) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "users", "1", "projects", project)
	require.NoError(t, os.MkdirAll(path, 0o700))
	cfg := &config.Config{Workdir: root}
	cfg.Auth.Enabled = true
	// No command or URL: registration fails fast without starting a process,
	// but the pool still records the checkout and reports a tool change.
	cfg.MCP.Servers = []config.MCPServerConfig{{Name: "scoped", PathDependent: true}}
	ctx, cancel := context.WithCancel(t.Context())
	f := &runtimeFixture{cancel: cancel, pool: mcpclient.NewMCPServerPool(cfg), project: project, path: path}
	f.pool.SetToolRegistry(tools.NewRegistry())
	f.pool.SetToolsChangedCallback(func() {
		f.mu.Lock()
		f.changed++
		f.mu.Unlock()
	})
	mgr := newRuntimeWorkspaceManager(ctx, cfg, f.pool, func(key string) {
		f.mu.Lock()
		f.invalidated = append(f.invalidated, key)
		f.mu.Unlock()
	})
	checkoutCommit := func() error {
		ws, err := mgr.Checkout(context.Background(), 1, project, "s")
		if err != nil {
			return err
		}
		return mgr.Commit(context.Background(), ws)
	}
	shutdown := func() error {
		f.cancel()
		f.pool.Close()
		return nil
	}
	return f, checkoutCommit, shutdown
}

func (f *runtimeFixture) counts() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.invalidated...), f.changed
}

func TestRuntimeWorkspaceManagersStayIsolatedAcrossShutdown(t *testing.T) {
	t.Parallel()
	a, useA, stopA := newRuntimeFixture(t, "alpha")
	b, useB, _ := newRuntimeFixture(t, "beta")
	t.Cleanup(b.pool.Close)

	const rounds = 20
	var wg sync.WaitGroup
	for range rounds {
		wg.Go(func() { require.NoError(t, useA()) })
		wg.Go(func() { require.NoError(t, useB()) })
	}
	wg.Wait()

	invA, changedA := a.counts()
	invB, changedB := b.counts()
	require.Len(t, invA, 2*rounds)
	require.Len(t, invB, 2*rounds)
	for _, key := range invA {
		require.Contains(t, []string{"alpha", a.path}, key)
	}
	for _, key := range invB {
		require.Contains(t, []string{"beta", b.path}, key)
	}
	// The first checkout creates the session, later ones reuse it.
	require.Equal(t, 1, changedA)
	require.Equal(t, 1, changedB)

	// Shut A down while B keeps working: A's closures must go quiet.
	require.NoError(t, stopA())
	for range rounds {
		wg.Go(func() { require.NoError(t, useA()) })
		wg.Go(func() { require.NoError(t, useB()) })
	}
	wg.Wait()

	afterA, changedAfterA := a.counts()
	afterB, _ := b.counts()
	require.Equal(t, invA, afterA, "stopped runtime must not invalidate skills")
	require.Equal(t, changedA, changedAfterA, "closed pool must not open sessions")
	require.Len(t, afterB, 4*rounds)
}
