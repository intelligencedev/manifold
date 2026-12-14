package agentd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabasePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(home)
	settings := filepath.Join(home, "config.yaml")
	t.Setenv("MANIFOLD_CONFIG", settings)

	path, err := DatabasePath()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".manifold", "manifold.db"), path, "the default location")

	custom := filepath.Join(home, "data", "chosen.db")
	require.NoError(t, os.WriteFile(settings, []byte("databases:\n  sqlite:\n    path: \""+filepath.ToSlash(custom)+"\"\n"), 0o600))
	path, err = DatabasePath()
	require.NoError(t, err)
	assert.Equal(t, filepath.ToSlash(custom), filepath.ToSlash(path), "the configured location")

	require.NoError(t, os.WriteFile(settings, []byte("databases: [unreadable\n"), 0o600))
	path, err = DatabasePath()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".manifold", "manifold.db"), path, "unreadable settings must not stop a storage check")
	assert.NoFileExists(t, path)
}
