package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBackupAndRecover(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	claim := func() *profile.Lock {
		l, err := profile.Claim(t.Context(), filepath.Join(dir, "run"))
		require.NoError(t, err)
		require.NoError(t, l.ActivateDesktop())
		t.Cleanup(func() { require.NoError(t, l.Release()) })
		return l
	}
	owner := claim()
	path := filepath.Join(dir, "manifold.db")
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: path, WAL: true})
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE notes(value TEXT);INSERT INTO notes VALUES('private-marker')")
	require.NoError(t, err)
	defer db.Close()
	archive := filepath.Join(t.TempDir(), "file.manifold")
	key := filepath.Join(dir, "secret.key")
	rawKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	require.NoError(t, os.WriteFile(key, []byte(rawKey), 0600))
	b := NewBackups(nil)
	choose := func() (string, error) { return archive, nil }
	b.choose = choose
	b.save = choose
	status, err := b.Status()
	require.NoError(t, err)
	require.Equal(t, path, status.Database)
	require.Positive(t, status.FreeBytes)
	ok, err := b.Backup(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	data, err := os.ReadFile(archive)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-marker")
	_, err = b.Backup(t.Context())
	require.Error(t, err)
	_, err = db.Exec("INSERT INTO notes VALUES('later')")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(archive, data[:len(data)-1], 0600))
	_, err = b.Restore(t.Context())
	require.Error(t, err)
	require.NoError(t, os.WriteFile(archive, data, 0600))
	require.NoError(t, os.WriteFile(key, []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32))), 0600))
	_, err = b.Restore(t.Context())
	require.Error(t, err)
	require.NoError(t, os.WriteFile(key, []byte(rawKey), 0600))
	accepted := false
	b.ask = func(_ context.Context, message string) bool {
		require.NotContains(t, message, "private-marker")
		require.Contains(t, message, "next launch")
		return accepted
	}
	ok, err = b.Restore(t.Context())
	require.NoError(t, err)
	require.False(t, ok)
	matches, err := filepath.Glob(filepath.Join(dir, "restored*"))
	require.NoError(t, err)
	require.Empty(t, matches)
	accepted = true
	ok, err = b.Restore(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, profile.ActiveLocations())
	status, err = b.Status()
	require.NoError(t, err)
	require.True(t, status.Pending)
	require.NoError(t, db.Close())
	require.NoError(t, owner.Release())
	claim()
	status, err = b.Status()
	require.NoError(t, err)
	require.True(t, status.CanRollback)
	for name, want := range map[string]int{status.Database: 1, path: 2} {
		reader, err := sqlite.Open(t.Context(), sqlite.Config{Path: name})
		require.NoError(t, err)
		var n int
		require.NoError(t, reader.QueryRow("SELECT COUNT(*) FROM notes").Scan(&n))
		require.Equal(t, want, n)
		require.NoError(t, reader.Close())
	}
	ok, err = b.Rollback(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	folder, err := filepath.EvalSymlinks(t.TempDir()) // macOS links its temp directory.
	require.NoError(t, err)
	b.folder = func() (string, error) { return folder, nil }
	ok, err = b.ChooseWorkspace(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	next, err := profile.NextLocations()
	require.NoError(t, err)
	require.Equal(t, "manifold.db", next.Database)
	require.Equal(t, folder, next.Workdir)
	b.folder = func() (string, error) { return dir, nil }
	_, err = b.ChooseWorkspace(t.Context())
	require.Error(t, err)
}
