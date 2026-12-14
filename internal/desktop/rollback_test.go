package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"

	"github.com/stretchr/testify/require"
)

func TestRestorePinsOriginalConfiguredDatabase(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	ctx := t.Context()
	claim := func() *profile.Lock {
		lock, err := profile.Claim(ctx, filepath.Join(root, "run"))
		require.NoError(t, err)
		require.NoError(t, lock.ActivateDesktop())
		t.Cleanup(func() { require.NoError(t, lock.Release()) })
		return lock
	}
	lock := claim()
	legacy := func(path string) {
		data := fmt.Sprintf("databases:\n  sqlite:\n    path: %q\n", path)
		require.NoError(t, os.WriteFile(config.DefaultConfigPath(), []byte(data), 0600))
	}
	create := func() string {
		path := filepath.Join(t.TempDir(), "local.db")
		db, err := sqlite.Open(ctx, sqlite.Config{Path: path})
		require.NoError(t, err)
		_, err = db.Exec("CREATE TABLE note(value TEXT)")
		require.NoError(t, err)
		require.NoError(t, db.Close())
		return path
	}
	original, other := create(), create()
	legacy(original)
	raw := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32))
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.key"), []byte(raw), 0600))
	archive := filepath.Join(t.TempDir(), "test.manifold")
	pick := func() (string, error) { return archive, nil }
	approved := true
	b := Backups{save: pick, choose: pick, ask: func(context.Context, string) bool { return approved }}
	status, err := b.Status()
	require.NoError(t, err)
	require.Equal(t, original, status.Database)
	ok, err := b.Rollback(ctx)
	require.ErrorIs(t, err, errLocation)
	require.False(t, ok)
	b.save = func() (string, error) { return "", nil }
	ok, err = b.Backup(ctx)
	require.NoError(t, err)
	require.False(t, ok)
	b.save = func() (string, error) { return archive + ".txt", nil }
	ok, err = b.Backup(ctx)
	require.ErrorIs(t, err, errBackup)
	require.False(t, ok)
	require.NoFileExists(t, archive+".txt")
	b.save = pick
	ok, err = b.Backup(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = b.Restore(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	// A pending restore can be cancelled without switching generations.
	approved = false
	ok, err = b.Rollback(ctx)
	require.NoError(t, err)
	require.False(t, ok)
	approved = true
	ok, err = b.Rollback(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	pending, err := profile.NextLocations()
	require.NoError(t, err)
	require.Equal(t, profile.ActiveLocations(), pending)
	ok, err = b.Restore(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, lock.Release())
	lock = claim()
	current := profile.ActiveLocations()
	require.NotEmpty(t, current.Database)
	legacy(other)
	ok, err = b.Rollback(ctx)
	require.Error(t, err)
	require.False(t, ok)
	next, err := profile.NextLocations()
	require.NoError(t, err)
	require.Equal(t, current, next)
	legacy(original)
	ok, err = b.Rollback(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	// A path change between confirmation and launch cannot switch storage.
	legacy(other)
	require.NoError(t, lock.Release())
	claim()
	_, err = config.Load()
	require.Error(t, err)
	legacy(original)
	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, original, cfg.Databases.SQLite.Path)
	require.NoError(t, os.Rename(original, original+".moved"))
	_, err = config.Load()
	require.Error(t, err)
	require.NoFileExists(t, original)
	require.FileExists(t, filepath.Join(root, current.Database))
	// A failed launch of the legacy database must not strand the restored copy.
	ok, err = b.Rollback(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	next, err = profile.NextLocations()
	require.NoError(t, err)
	require.Equal(t, current.Database, next.Database)
	require.Empty(t, next.ConfiguredPath)
}

func TestStorageActionsRefuseOverlappingDialogs(t *testing.T) {
	t.Parallel()
	b := NewBackups(nil)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, action := range []func(context.Context) (bool, error){b.Backup, b.Restore, b.Rollback, b.ChooseWorkspace} {
		ok, err := action(t.Context())
		require.ErrorIs(t, err, profile.ErrBusy)
		require.False(t, ok)
	}
}
