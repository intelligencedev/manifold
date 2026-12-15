package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// snapshot returns the size and digest of every file in dir. Windows locks
// part of the shared-memory index while a connection holds it open, so there
// an unreadable index is recorded by size alone.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	files := map[string]string{}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil && runtime.GOOS == "windows" && strings.HasSuffix(entry.Name(), "-shm") {
			info, statErr := entry.Info()
			require.NoError(t, statErr)
			files[entry.Name()] = fmt.Sprintf("%d bytes, held open", info.Size())
			continue
		}
		require.NoError(t, err)
		files[entry.Name()] = fmt.Sprintf("%d bytes, sha256 %x", len(content), sha256.Sum256(content))
	}
	return files
}

// profileCopy makes a closed Manifold database and returns its path.
func profileCopy(t *testing.T, wal bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "copy of manifold.db")
	db, err := Open(t.Context(), Config{Path: path, WAL: wal})
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE notes(body TEXT); INSERT INTO notes VALUES ('private text')`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	return path
}

func TestInspectLeavesFilesAlone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		write func(t *testing.T, path string)
		want  State
	}{
		{"missing", func(*testing.T, string) {}, StateMissing},
		{"folder", func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o700)) }, StateIncompatible},
		{"empty", func(t *testing.T, path string) { require.NoError(t, os.WriteFile(path, nil, 0o600)) }, StateIncompatible},
		{"other format", func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte("PK\x03\x04 the only copy of something"), 0o600))
		}, StateIncompatible},
		{"header only", func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte(fileHeader+"then nothing a database needs"), 0o600))
		}, StateIncompatible},
		{"another program's database", func(t *testing.T, path string) {
			db, err := Open(t.Context(), Config{Path: path})
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), `DROP TABLE manifold_schema_migrations`)
			require.NoError(t, err)
			require.NoError(t, db.Close())
		}, StateIncompatible},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "manifold.db")
			test.write(t, path)
			var before map[string]string
			if test.name != "folder" {
				before = snapshot(t, dir)
			}

			result := Inspect(t.Context(), path)

			assert.Equal(t, test.want, result.State, result.Detail)
			assert.NotEmpty(t, result.Detail)
			assert.Equal(t, path, result.Path)
			if before != nil {
				assert.Equal(t, before, snapshot(t, dir), "inspection must not create or change files")
			}
		})
	}
}

func TestInspectReadsAClosedCopy(t *testing.T) {
	t.Parallel()
	for _, wal := range []bool{true, false} {
		path := profileCopy(t, wal)
		before := snapshot(t, filepath.Dir(path))

		result := Inspect(t.Context(), path)

		require.Equal(t, StateOK, result.State, result.Detail)
		assert.Empty(t, result.Detail)
		assert.Equal(t, map[bool]string{true: "wal", false: "delete"}[wal], result.JournalMode)
		assert.Positive(t, result.SizeBytes)
		assert.Equal(t, 2, result.Tables)
		assert.True(t, result.TextSearch)
		assert.True(t, result.Vectors)
		assert.False(t, result.CompletedAt.Before(result.StartedAt))
		assert.Equal(t, before, snapshot(t, filepath.Dir(path)), "inspection must not create or change files")
	}
}

func TestInspectReadsTheDatabaseInUse(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.db")
	db, err := Open(t.Context(), Config{Path: path, WAL: true})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback()) }()
	_, err = tx.ExecContext(t.Context(), `CREATE TABLE draft(body TEXT)`)
	require.NoError(t, err)

	before := snapshot(t, filepath.Dir(path))
	result := Inspect(t.Context(), path)
	require.Equal(t, before, snapshot(t, filepath.Dir(path)))
	require.Equal(t, StateOK, result.State, result.Detail)
	assert.Equal(t, 1, result.Tables, "an open write must neither block the check nor show in it")
}

func TestInspectReportsALockedFile(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, false)
	other, err := Open(t.Context(), Config{Path: path})
	require.NoError(t, err)
	defer func() { require.NoError(t, other.Close()) }()
	conn, err := other.Conn(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	_, err = conn.ExecContext(t.Context(), `BEGIN EXCLUSIVE`)
	require.NoError(t, err)
	defer func() { _, _ = conn.ExecContext(context.Background(), `ROLLBACK`) }()

	started := time.Now()
	result := Inspect(t.Context(), path)

	assert.Equal(t, StateLocked, result.State, result.Detail)
	assert.GreaterOrEqual(t, time.Since(started), inspectBusyTimeout, "it waits for a short lock")
	assert.Less(t, time.Since(started), 4*inspectBusyTimeout)
}

func TestInspectReportsDamage(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, false)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	// Overwrite the second page, which holds table data, and keep the header.
	for i := 4096; i < 8192 && i < len(content); i++ {
		content[i] = 0xff
	}
	require.NoError(t, os.WriteFile(path, content, 0o600))

	result := Inspect(t.Context(), path)

	assert.Equal(t, StateDamaged, result.State, result.Detail)
	assert.NotContains(t, result.Detail, "private text")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, content, after)
}

func TestInspectReadsThroughALeftoverLog(t *testing.T) {
	t.Parallel()
	// A copy taken while Manifold ran: the newest table is only in the log.
	live := filepath.Join(t.TempDir(), "manifold.db")
	db, err := Open(t.Context(), Config{Path: live, WAL: true})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	_, err = db.ExecContext(t.Context(), `CREATE TABLE notes(body TEXT)`)
	require.NoError(t, err)
	copied := filepath.Join(t.TempDir(), "manifold.db")
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(live + suffix)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(copied+suffix, content, 0o600))
	}
	before := snapshot(t, filepath.Dir(copied))
	require.ErrorContains(t, CheckLocalOwners(t.Context(), copied), "detached")
	require.Equal(t, before, snapshot(t, filepath.Dir(copied)))

	result := Inspect(t.Context(), copied)

	require.Equal(t, StateOK, result.State, result.Detail)
	assert.Equal(t, 2, result.Tables)
	assert.Equal(t, before, snapshot(t, filepath.Dir(copied)))
	data, err := os.ReadFile(live + "-shm")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(copied+"-shm", data, 0600))
	before = snapshot(t, filepath.Dir(copied))
	result = Inspect(t.Context(), copied)
	require.Equal(t, StateOK, result.State, result.Detail)
	require.Equal(t, 2, result.Tables)
	assert.Equal(t, before, snapshot(t, filepath.Dir(copied)))
}

func TestInspectStopsWhenTimeRunsOut(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	result := Inspect(ctx, path)

	assert.Equal(t, StateTimeout, result.State, result.Detail)
}

func TestInspectNeedsAnAbsolutePath(t *testing.T) {
	t.Parallel()
	result := Inspect(t.Context(), "manifold.db")
	assert.Equal(t, StateFailed, result.State)
	assert.NoFileExists(t, "manifold.db")
}

func TestCheckContentsRejectsInvalidRowsPrivately(t *testing.T) {
	t.Parallel()
	path := profileCopy(t, false)
	db, err := Open(t.Context(), Config{Path: path})
	require.NoError(t, err)
	require.NoError(t, CheckContents(t.Context(), db))
	_, err = db.ExecContext(t.Context(), "CREATE TABLE private_table_marker(n INTEGER CHECK(n>0)); PRAGMA ignore_check_constraints=ON; INSERT INTO private_table_marker VALUES(0); PRAGMA ignore_check_constraints=OFF")
	require.NoError(t, err)
	err = CheckContents(t.Context(), db)
	require.ErrorIs(t, err, errDamaged)
	require.NotContains(t, err.Error(), "private_table_marker")
	require.Equal(t, StateDamaged, classify(t.Context(), err))
	require.NoError(t, db.Close())
	require.Error(t, CheckContents(t.Context(), db))
	before := snapshot(t, filepath.Dir(path))
	result := Inspect(t.Context(), path)
	require.NotContains(t, result.Detail, "private_table_marker")
	require.Equal(t, before, snapshot(t, filepath.Dir(path)))
}
