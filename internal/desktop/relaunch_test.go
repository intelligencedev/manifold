package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelaunchTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bundled := filepath.Join(dir, "Manifold Refactor.app", "Contents", "MacOS", "manifold-desktop")
	require.NoError(t, os.MkdirAll(filepath.Dir(bundled), 0o755))
	require.NoError(t, os.WriteFile(bundled, nil, 0o755))
	loose := filepath.Join(dir, "bin", "manifold-desktop")
	require.NoError(t, os.MkdirAll(filepath.Dir(loose), 0o755))
	require.NoError(t, os.WriteFile(loose, nil, 0o755))
	resolvedDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)

	tests := []struct {
		name, exe, opener, target string
	}{
		{"bundle opens through Launch Services", bundled, "/usr/bin/open", filepath.Join(resolvedDir, "Manifold Refactor.app")},
		{"loose binary runs directly", loose, "/usr/bin/env", filepath.Join(resolvedDir, "bin", "manifold-desktop")},
		{"Contents without .app is not a bundle", filepath.Join(dir, "x", "Contents", "MacOS", "m"), "/usr/bin/env", filepath.Join(dir, "x", "Contents", "MacOS", "m")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opener, target := relaunchTarget(tc.exe)
			assert.Equal(t, tc.opener, opener)
			assert.Equal(t, tc.target, target)
		})
	}
}

func TestRelaunchRestart(t *testing.T) {
	t.Parallel()
	type call struct {
		name string
		args []string
	}
	newRelaunch := func(goos string, startErr, exeErr error) (*Relaunch, *[]call, *int) {
		var calls []call
		quits := 0
		return &Relaunch{
			goos:       goos,
			pid:        4242,
			executable: func() (string, error) { return "/Applications/Manifold.app/Contents/MacOS/manifold-desktop", exeErr },
			start: func(name string, args ...string) error {
				calls = append(calls, call{name, args})
				return startErr
			},
			quit: func() { quits++ },
		}, &calls, &quits
	}

	t.Run("macOS starts the helper, then quits", func(t *testing.T) {
		t.Parallel()
		r, calls, quits := newRelaunch("darwin", nil, nil)
		require.True(t, r.Available())
		require.NoError(t, r.Restart())
		require.Len(t, *calls, 1)
		c := (*calls)[0]
		assert.Equal(t, "/bin/sh", c.name)
		assert.Equal(t, []string{"-c", relaunchScript, "manifold-relaunch", "4242", "/usr/bin/open", filepath.FromSlash("/Applications/Manifold.app")}, c.args)
		assert.Equal(t, 1, *quits)
	})
	t.Run("helper failure keeps the app running", func(t *testing.T) {
		t.Parallel()
		r, _, quits := newRelaunch("darwin", errors.New("fork failed"), nil)
		assert.ErrorIs(t, r.Restart(), errRelaunchUnavailable)
		assert.Zero(t, *quits)
	})
	t.Run("unknown executable keeps the app running", func(t *testing.T) {
		t.Parallel()
		r, calls, quits := newRelaunch("darwin", nil, errors.New("no path"))
		assert.ErrorIs(t, r.Restart(), errRelaunchUnavailable)
		assert.Empty(t, *calls)
		assert.Zero(t, *quits)
	})
	t.Run("other platforms decline without side effects", func(t *testing.T) {
		t.Parallel()
		for _, goos := range []string{"windows", "linux"} {
			r, calls, quits := newRelaunch(goos, nil, nil)
			assert.False(t, r.Available())
			assert.ErrorIs(t, r.Restart(), errRelaunchUnavailable)
			assert.Empty(t, *calls)
			assert.Zero(t, *quits)
		}
	})
}
