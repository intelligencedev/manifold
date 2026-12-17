package agentd

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// runtimeFixture is one simulated desktop runtime: its own workdir and
// invalidation recorder.
type runtimeFixture struct {
	cancel      context.CancelFunc
	path        string
	mu          sync.Mutex
	invalidated []string
}

func newRuntimeFixture(t *testing.T, project string) (*runtimeFixture, func() error) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "users", "1", "projects", project)
	require.NoError(t, os.MkdirAll(path, 0o700))
	cfg := &config.Config{Workdir: root}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f := &runtimeFixture{cancel: cancel, path: path}
	mgr := newRuntimeWorkspaceManager(ctx, cfg, func(key string) {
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
	return f, checkoutCommit
}

func (f *runtimeFixture) counts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.invalidated...)
}

func TestRuntimeWorkspaceManagersStayIsolatedAcrossShutdown(t *testing.T) {
	t.Parallel()
	a, useA := newRuntimeFixture(t, "alpha")
	b, useB := newRuntimeFixture(t, "beta")

	const rounds = 20
	var wg sync.WaitGroup
	for range rounds {
		wg.Go(func() { require.NoError(t, useA()) })
		wg.Go(func() { require.NoError(t, useB()) })
	}
	wg.Wait()

	invA := a.counts()
	invB := b.counts()
	require.Len(t, invA, 2*rounds)
	require.Len(t, invB, 2*rounds)
	for _, key := range invA {
		require.Contains(t, []string{"alpha", a.path}, key)
	}
	for _, key := range invB {
		require.Contains(t, []string{"beta", b.path}, key)
	}

	// Shut A down while B keeps working: A's closures must go quiet.
	a.cancel()
	for range rounds {
		wg.Go(func() { require.NoError(t, useA()) })
		wg.Go(func() { require.NoError(t, useB()) })
	}
	wg.Wait()

	require.Equal(t, invA, a.counts(), "stopped runtime must not invalidate skills")
	require.Len(t, b.counts(), 4*rounds)
}
