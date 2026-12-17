package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/profile"
)

func TestBrowserPreparesOnlyBundledChrome(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var shown []string
	b := NewBrowser(nil)
	b.configDir = func() (string, error) { return root, nil }
	b.reveal = func(path string) { shown = append(shown, path) }
	version := b.ChromeExtensionVersion()
	require.NotEmpty(t, version)
	folder := filepath.Join(root, profile.SupportName, "Extensions", "Manifold-for-Chrome-"+version)
	for range 2 {
		path, err := b.InstallChromeExtension()
		require.NoError(t, err)
		require.Equal(t, folder, path)
	}
	script := filepath.Join(folder, "worker.js")
	require.NoError(t, os.WriteFile(script, []byte("my edits"), 0600))
	_, err := b.InstallChromeExtension()
	require.ErrorIs(t, err, os.ErrExist)
	b.configDir = func() (string, error) { return "", os.ErrPermission }
	_, err = b.InstallChromeExtension()
	require.ErrorIs(t, err, os.ErrPermission)
	require.Equal(t, []string{folder, folder}, shown)
	data, err := os.ReadFile(script)
	require.NoError(t, err)
	require.Equal(t, "my edits", string(data))
}
