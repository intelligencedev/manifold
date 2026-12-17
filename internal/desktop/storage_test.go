package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/sqlite"
	"manifold/internal/profile"
)

// storageFixture is a check wired to a temporary home instead of dialogs.
type storageFixture struct {
	*StorageCheck
	home   string
	chosen string // the file the "dialog" returns
	saved  string // where the "save dialog" points
}

func newStorageFixture(t *testing.T) *storageFixture {
	t.Helper()
	f := &storageFixture{home: t.TempDir()}
	f.StorageCheck = &StorageCheck{
		profile: func() (string, error) { return filepath.Join(f.home, profile.DirectoryName, "manifold.db"), nil },
		choose:  func() (string, error) { return f.chosen, nil },
		saveAs:  func(string) (string, error) { return f.saved, nil },
		home:    func() (string, error) { return f.home, nil },
		timeout: time.Minute,
	}
	return f
}

func createDatabase(t *testing.T, path string) {
	t.Helper()
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: path, WAL: true})
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

func TestStorageCheckProfile(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)

	missing, err := f.CheckProfile(t.Context())
	require.NoError(t, err)
	assert.Equal(t, sqlite.StateMissing, missing.State)
	assert.NoDirExists(t, filepath.Join(f.home, profile.DirectoryName), "checking must not create a profile")

	createDatabase(t, filepath.Join(f.home, profile.DirectoryName, "manifold.db"))
	ok, err := f.CheckProfile(t.Context())
	require.NoError(t, err)
	assert.Equal(t, sqlite.StateOK, ok.State, ok.Detail)

	f.profile = func() (string, error) { return "", errors.New("no home") }
	_, err = f.CheckProfile(t.Context())
	assert.ErrorContains(t, err, "no home")
}

func TestStorageCheckCopy(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)

	none, err := f.CheckCopy(t.Context())
	require.NoError(t, err)
	assert.Nil(t, none, "closing the dialog checks nothing")

	f.chosen = filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(f.chosen, []byte("not a database"), 0o600))
	result, err := f.CheckCopy(t.Context())
	require.NoError(t, err)
	assert.Equal(t, sqlite.StateIncompatible, result.State)
	assert.Equal(t, f.chosen, result.Path)

	f.choose = func() (string, error) { return "", errors.New("dialog failed") }
	_, err = f.CheckCopy(t.Context())
	assert.ErrorContains(t, err, "dialog failed")
}

func TestStorageCheckStopsAtItsTimeLimit(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)
	createDatabase(t, filepath.Join(f.home, profile.DirectoryName, "manifold.db"))
	// Already expired, so the result does not depend on timer resolution.
	f.timeout = -time.Second

	result, err := f.CheckProfile(context.Background())
	require.NoError(t, err)
	assert.Equal(t, sqlite.StateTimeout, result.State, result.Detail)
}

func TestStorageCheckSaveReport(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)
	_, err := f.SaveReport()
	require.ErrorContains(t, err, "check storage before saving")

	createDatabase(t, filepath.Join(f.home, profile.DirectoryName, "manifold.db"))
	_, err = f.CheckProfile(t.Context())
	require.NoError(t, err)

	path, err := f.SaveReport()
	require.NoError(t, err)
	assert.Empty(t, path, "cancelling the dialog saves nothing")

	dir := t.TempDir()
	f.saved = filepath.Join(dir, "report.json")
	require.NoError(t, os.WriteFile(f.saved, []byte("an older report"), 0o600))
	path, err = f.SaveReport()
	require.NoError(t, err)
	assert.Equal(t, f.saved, path)

	content, err := os.ReadFile(f.saved)
	require.NoError(t, err)
	assert.NotContains(t, string(content), f.home, "the report must not name the home folder")
	var report sqlite.Inspection
	require.NoError(t, json.Unmarshal(content, &report))
	assert.Equal(t, sqlite.StateOK, report.State)
	assert.Equal(t, filepath.Join("~", profile.DirectoryName, "manifold.db"), report.Path)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left behind")

	// A folder that cannot take the file leaves the old report alone.
	f.saved = filepath.Join(dir, "missing", "report.json")
	_, err = f.SaveReport()
	require.Error(t, err)
	kept, err := os.ReadFile(filepath.Join(dir, "report.json"))
	require.NoError(t, err)
	assert.Equal(t, content, kept)
}

func TestStorageCheckProtectsDatabaseFiles(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)
	profile := filepath.Join(f.home, "profile.json")
	f.profile = func() (string, error) { return profile, nil }
	f.chosen = filepath.Join(f.home, "copy.json")
	for _, path := range []string{profile, f.chosen} {
		createDatabase(t, path)
	}
	inspection, err := f.CheckCopy(t.Context())
	require.NoError(t, err)
	require.Equal(t, sqlite.StateOK, inspection.State)
	alias := filepath.Join(f.home, "alias.json")
	require.NoError(t, os.Link(f.chosen, alias))
	for _, path := range []string{profile, f.chosen, alias, profile + "-wal", f.chosen + "-shm"} {
		f.saved = path
		name, err := f.SaveReport()
		assert.Error(t, err)
		assert.Empty(t, name)
	}
	for _, path := range []string{profile, f.chosen, alias} {
		assert.Equal(t, sqlite.StateOK, sqlite.Inspect(t.Context(), path).State)
	}
	assert.NoFileExists(t, profile+"-wal")
	assert.NoFileExists(t, f.chosen+"-shm")
}

func TestStorageCheckRedactsExport(t *testing.T) {
	t.Parallel()
	f := newStorageFixture(t)
	for _, root := range []string{f.home, t.TempDir()} {
		path := filepath.Join(root, "private-marker", "copy.db")
		f.last = &sqlite.Inspection{
			State: sqlite.StateFailed, Path: path, Detail: "read " + path + ": private-error",
		}
		f.saved = filepath.Join(f.home, "report.json")
		_, err := f.SaveReport()
		require.NoError(t, err)
		content, err := os.ReadFile(f.saved)
		require.NoError(t, err)
		assert.NotContains(t, string(content), "private-")
		assert.NotContains(t, string(content), root)
		var report sqlite.Inspection
		require.NoError(t, json.Unmarshal(content, &report))
		assert.Equal(t, sqlite.StateFailed, report.State)
		assert.Equal(t, path, f.last.Path)
		assert.NotEmpty(t, f.last.Detail)
	}
}

func TestStorageCheckResolvesActiveLocationOnEveryInspection(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fresh.db")
	var issue error
	check := NewStorageCheck(nil, func() (string, error) { return path, issue })
	got, err := check.CheckProfile(t.Context())
	require.NoError(t, err)
	require.Equal(t, sqlite.StateMissing, got.State)
	require.NoFileExists(t, path)
	path = filepath.Join(t.TempDir(), "active.db")
	createDatabase(t, path)
	got, err = check.CheckProfile(t.Context())
	require.NoError(t, err)
	require.Equal(t, sqlite.StateOK, got.State)
	issue = os.ErrPermission
	_, err = check.CheckProfile(t.Context())
	require.ErrorIs(t, err, issue)
}
