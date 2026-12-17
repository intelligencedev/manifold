package profile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDesktopSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, DirectoryName)
	check := func(path string, isolated bool) {
		got, err := Directory()
		require.NoError(t, err)
		require.Equal(t, path, got)
		require.Equal(t, isolated, Isolated())
	}
	check(root, false)
	claim := func() *Lock {
		l, err := Claim(t.Context(), filepath.Join(root, "run"))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, l.Release()) })
		return l
	}
	require.False(t, DesktopActive())
	first := claim()
	require.NoError(t, first.ActivateDesktop())
	require.True(t, DesktopActive())
	check(root, false)
	require.NoError(t, os.WriteFile(filepath.Join(root, "credentials.json"), []byte("synthetic"), 0600))
	require.NoError(t, first.CreateLocal())
	require.Error(t, first.CreateLocal())
	check(root, false)
	require.NoError(t, first.Release())
	require.Error(t, first.CreateLocal())
	require.Error(t, first.ActivateDesktop())
	next := claim()
	require.NoError(t, next.ActivateDesktop())
	path := filepath.Join(root, "local-profile-v1")
	check(path, true)
	require.True(t, DesktopActive())
	require.NoFileExists(t, filepath.Join(path, "credentials.json"))
	require.Error(t, next.CreateLocal())
	require.NoError(t, next.Release())
	require.False(t, DesktopActive())
	check(root, false)
	require.NoError(t, os.WriteFile(filepath.Join(path, "profile-version"), []byte("future"), 0600))
	require.Error(t, claim().ActivateDesktop())
}
func TestDesktopSelectionRejectsUnexpectedPath(t *testing.T) {
	root := t.TempDir()
	l, err := Claim(t.Context(), filepath.Join(root, "run"))
	require.NoError(t, err)
	defer l.Release()
	path := filepath.Join(root, "local-profile-v1")
	require.NoError(t, os.WriteFile(path, []byte("keep"), 0600))
	require.Error(t, l.ActivateDesktop())
	require.Error(t, l.CreateLocal())
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "keep", string(raw))
}
