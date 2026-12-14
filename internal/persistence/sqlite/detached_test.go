package sqlite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
	"github.com/stretchr/testify/require"
)

func TestInspectionFilesystemLifetime(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, true)
	name, release := inspectionVFS()
	defer release()
	fs := vfs.Find(name).(vfs.VFSFilename)
	require.ErrorIs(t, fs.Delete(path, false), sqlite3.READONLY)
	_, _, err := fs.OpenFilename(nil, vfs.OPEN_TEMP_DB|vfs.OPEN_CREATE)
	require.ErrorIs(t, err, sqlite3.READONLY)
	require.FileExists(t, path)
	release()
	require.Nil(t, vfs.Find(name))
}

func TestInspectRejectsInvalidLog(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, true)
	require.NoError(t, os.Mkdir(path+"-wal", 0700))
	result := Inspect(t.Context(), path)
	require.Equal(t, StateFailed, result.State)
	require.DirExists(t, path+"-wal")
	require.NoFileExists(t, path+"-shm")
}

func TestInspectionDetectsFileChanges(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "copy.db-wal")
	require.True(t, unchanged(path, nil))
	require.NoError(t, os.WriteFile(path, []byte("first"), 0600))
	require.False(t, unchanged(path, nil))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, unchanged(path, info))
	require.NoError(t, os.WriteFile(path, []byte("replacement"), 0600))
	require.False(t, unchanged(path, info))
	require.NoError(t, os.Rename(path, path+".old"))
	require.False(t, unchanged(path, info))
	require.NoError(t, os.WriteFile(path, []byte("first"), 0600))
	require.NoError(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	require.False(t, unchanged(path, info))
}
