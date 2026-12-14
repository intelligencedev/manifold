package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSnapshotCopiesCommittedWALOnly(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, true)
	db, err := Open(t.Context(), Config{Path: path, WAL: true})
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("INSERT INTO notes VALUES ('committed')")
	require.NoError(t, err)
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO notes VALUES ('draft')")
	require.NoError(t, err)
	dst := filepath.Join(t.TempDir(), "backup #1.db")
	require.NoError(t, Snapshot(t.Context(), path, dst))
	require.Error(t, Snapshot(t.Context(), path, dst))
	require.Equal(t, StateOK, Inspect(t.Context(), dst).State)
	copyDB, err := Open(t.Context(), Config{Path: dst})
	require.NoError(t, err)
	defer copyDB.Close()
	var contents string
	require.NoError(t, copyDB.QueryRow("SELECT group_concat(body) FROM notes").Scan(&contents))
	require.Equal(t, "private text,committed", contents)
	require.NoError(t, tx.Rollback())
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM notes").Scan(&n))
	require.Equal(t, 2, n)
}
func TestSnapshotRejectsUnsafeSources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dst := filepath.Join(dir, "copy.db")
	path := profileCopy(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, Snapshot(ctx, path, dst), context.Canceled)
	require.Error(t, Snapshot(t.Context(), "relative.db", dst))
	require.Error(t, Snapshot(t.Context(), path, "relative.db"))
	require.Error(t, CheckLocalOwners(t.Context(), dir))
	require.Error(t, Snapshot(t.Context(), filepath.Join(dir, "missing.db"), dst))
	db, err := Open(t.Context(), Config{Path: path})
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE foreign_notes(user_id INTEGER); INSERT INTO foreign_notes VALUES(9)")
	require.NoError(t, err)
	require.NoError(t, db.Close())
	require.ErrorIs(t, Snapshot(t.Context(), path, dst), ErrSharedProfile)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}
