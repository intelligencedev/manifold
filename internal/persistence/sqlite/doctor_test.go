package sqlite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoctorReportsWorkingDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "with space", "manifold.db")

	result := Doctor(t.Context(), Config{Path: path, WAL: true})

	assert.True(t, result.OK, result.Error)
	assert.Equal(t, path, result.Path)
	assert.Equal(t, "wal", result.JournalMode)
	assert.Equal(t, DefaultBusyTimeoutMs, result.BusyTimeoutMs)
	assert.Equal(t, DefaultMaxOpenConns, result.MaxOpenConns)
	assert.NotEmpty(t, result.Vec1InfoText)
	assert.False(t, result.CompletedAt.Before(result.StartedAt))
	assert.NoFileExists(t, path+"-wal", "the check must close the database")
}

func TestDoctorReportsDamagedDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.db")
	damaged := []byte("not a database, but the only copy of something")
	require.NoError(t, os.WriteFile(path, damaged, 0o600))

	result := Doctor(t.Context(), Config{Path: path, WAL: true})

	assert.False(t, result.OK)
	assert.NotEmpty(t, result.Error)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, damaged, after)
}
