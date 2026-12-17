package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/profile"
)

func TestDefaultWindowState(t *testing.T) {
	t.Parallel()

	state := DefaultWindowState()
	require.Equal(t, windowStateVersion, state.Version)
	require.Equal(t, 1440, state.Width)
	require.Equal(t, 920, state.Height)
	require.False(t, state.Positioned)
	require.False(t, state.Maximised)
}

func TestNewWindowStateStore(t *testing.T) {
	t.Parallel()

	store, err := NewWindowStateStore()
	require.NoError(t, err)
	require.NotNil(t, store)
	require.Equal(t, profile.SupportName, filepath.Base(filepath.Dir(store.path)))
	require.Equal(t, "window-state.json", filepath.Base(store.path))
}

func TestWindowStateStoreLoadMissingReturnsDefaults(t *testing.T) {
	t.Parallel()

	store := &WindowStateStore{path: filepath.Join(t.TempDir(), "missing.json")}
	state, err := store.Load()

	require.NoError(t, err)
	require.Equal(t, DefaultWindowState(), state)
}

func TestWindowStateStoreSaveAndLoad(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "window-state.json")
	store := &WindowStateStore{path: path}
	want := WindowState{
		Version:    windowStateVersion,
		X:          -1240,
		Y:          80,
		Width:      1280,
		Height:     760,
		Positioned: true,
		Maximised:  true,
	}

	require.NoError(t, store.Save(want))
	got, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, want, got)

	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" { // Windows reports only read-only or writable
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestWindowStateStoreNormalizesInvalidState(t *testing.T) {
	t.Parallel()

	store := &WindowStateStore{path: filepath.Join(t.TempDir(), "window-state.json")}
	require.NoError(t, store.Save(WindowState{
		Version:    windowStateVersion,
		Width:      100,
		Height:     maximumDimension + 1,
		Positioned: true,
	}))

	state, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, defaultWidth, state.Width)
	require.Equal(t, defaultHeight, state.Height)
	require.True(t, state.Positioned)
}

func TestWindowStateStoreRejectsCorruptState(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "window-state.json")
	require.NoError(t, os.WriteFile(path, []byte("not-json"), 0o600))
	store := &WindowStateStore{path: path}

	state, err := store.Load()
	require.Error(t, err)
	require.Equal(t, DefaultWindowState(), state)
}

func TestWindowStateStoreResetsUnknownVersion(t *testing.T) {
	t.Parallel()

	store := &WindowStateStore{path: filepath.Join(t.TempDir(), "window-state.json")}
	require.NoError(t, store.Save(WindowState{
		Version: 99,
		Width:   1200,
		Height:  700,
	}))

	state, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, DefaultWindowState(), state)
}
