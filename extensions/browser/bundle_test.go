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

func TestInstallRejectsInvalidLocations(t *testing.T) {
	t.Parallel()
	_, err := Install("relative")
	require.Error(t, err)
	root := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(root, []byte("preserve"), 0600))
	_, err = Install(root)
	require.Error(t, err)
	data, err := os.ReadFile(root)
	require.NoError(t, err)
	require.Equal(t, "preserve", string(data))
}

func TestInstallPreservesUnexpectedContents(t *testing.T) {
	t.Parallel()
	t.Run("occupied destination", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "Manifold-for-Chrome-"+Version())
		require.NoError(t, os.WriteFile(dir, []byte("preserve"), 0600))
		_, err := Install(root)
		require.ErrorIs(t, err, os.ErrExist)
		data, err := os.ReadFile(dir)
		require.NoError(t, err)
		require.Equal(t, "preserve", string(data))
	})
	t.Run("extra script", func(t *testing.T) {
		root := t.TempDir()
		dir, err := Install(root)
		require.NoError(t, err)
		script := filepath.Join(dir, "extra.js")
		require.NoError(t, os.WriteFile(script, nil, 0600))
		_, err = Install(root)
		require.ErrorIs(t, err, os.ErrExist)
		require.FileExists(t, script)
	})
	t.Run("directory instead of script", func(t *testing.T) {
		root := t.TempDir()
		dir, err := Install(root)
		require.NoError(t, err)
		worker := filepath.Join(dir, "worker.js")
		require.NoError(t, os.Rename(worker, filepath.Join(root, "backup.js")))
		require.NoError(t, os.Mkdir(worker, 0700))
		_, err = Install(root)
		require.ErrorIs(t, err, os.ErrExist)
		require.DirExists(t, worker)
	})
}
