package chromebundle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInstall(t *testing.T) {
	root := t.TempDir()
	dir, err := Install(root)
	require.NoError(t, err)
	require.NotEmpty(t, Version())
	require.Equal(t, filepath.Join(root, "Manifold-for-Chrome-"+Version()), dir)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 7)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".DS_Store"), nil, 0600))
	again, err := Install(root)
	require.NoError(t, err)
	require.Equal(t, dir, again)
	file := filepath.Join(dir, "worker.js")
	require.NoError(t, os.WriteFile(file, []byte("personal edits"), 0600))
	_, err = Install(root)
	require.ErrorIs(t, err, os.ErrExist)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "personal edits", string(data))
}
