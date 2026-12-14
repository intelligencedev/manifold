package databases

import (
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/persistence"
)

func TestSQLiteFileIndexLiteralFolders(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := NewSQLiteProjectsStore(openTestSQLite(t))
	p, err := store.Create(ctx, 0, "fixture")
	require.NoError(t, err)
	for _, dir := range []string{"a_b", "a%b", "aXb", "A_b", "雪"} {
		for _, name := range []string{"file", "d/other"} {
			f := persistence.ProjectFile{ProjectID: p.ID, Path: dir + "/" + name, Name: path.Base(name), Size: 3}
			require.NoError(t, store.IndexFile(ctx, f))
		}
	}
	for _, dir := range []string{"a_b", "a%b", "雪"} {
		files, err := store.ListFiles(ctx, p.ID, dir)
		require.NoError(t, err)
		if assert.Len(t, files, 1, dir) {
			assert.Equal(t, dir+"/file", files[0].Path)
		}
	}
	for _, dir := range []string{"a_b", "a%b"} {
		require.NoError(t, store.RemoveFileIndexPrefix(ctx, p.ID, dir+"/"))
		_, err := store.GetFile(ctx, p.ID, dir+"/d/other")
		require.ErrorIs(t, err, persistence.ErrNotFound)
		for _, untouched := range []string{"aXb/file", "A_b/d/other"} {
			f, err := store.GetFile(ctx, p.ID, untouched)
			assert.NoError(t, err, untouched)
			assert.Equal(t, untouched, f.Path)
		}
	}
	require.NoError(t, store.RemoveFileIndex(ctx, p.ID, "雪/file"))
	_, err = store.GetFile(ctx, p.ID, "雪/file")
	require.ErrorIs(t, err, persistence.ErrNotFound)
}

func TestSQLiteProjectOwnershipAndRevision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestSQLite(t)
	store := NewSQLiteProjectsStore(db)
	p, err := store.Create(ctx, 0, "")
	require.NoError(t, err)
	require.Equal(t, "Untitled", p.Name)
	_, err = store.Get(ctx, 5, p.ID)
	require.ErrorIs(t, err, persistence.ErrForbidden)
	require.ErrorIs(t, store.Delete(ctx, 5, p.ID), persistence.ErrForbidden)
	other := p
	other.UserID = 5
	other.Name = "other"
	_, err = store.Update(ctx, other)
	require.ErrorIs(t, err, persistence.ErrForbidden)
	p.Name = "renamed"
	next, err := store.Update(ctx, p)
	require.NoError(t, err)
	require.Equal(t, p.Revision+1, next.Revision)
	_, err = store.Update(ctx, p)
	require.ErrorIs(t, err, persistence.ErrRevisionConflict)
	require.NoError(t, store.UpdateStats(ctx, p.ID, 42, 2))
	all, err := store.List(ctx, 0)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, next.Name, all[0].Name)
	require.EqualValues(t, 42, all[0].Bytes)
	require.EqualValues(t, 2, all[0].FileCount)
	prefs := NewSQLiteUserPreferencesStore(db)
	require.NoError(t, prefs.SetActiveProject(ctx, 0, p.ID))
	saved, err := NewSQLiteUserPreferencesStore(db).Get(ctx, 0)
	require.NoError(t, err)
	require.Equal(t, p.ID, saved.ActiveProjectID)
	separate, err := prefs.Get(ctx, 5)
	require.NoError(t, err)
	require.Empty(t, separate.ActiveProjectID)
	require.NoError(t, prefs.SetActiveProject(ctx, 0, ""))
	saved, err = prefs.Get(ctx, 0)
	require.NoError(t, err)
	require.Empty(t, saved.ActiveProjectID)
	require.NoError(t, store.Delete(ctx, 0, p.ID))
	_, err = store.Update(ctx, next)
	require.ErrorIs(t, err, persistence.ErrNotFound)
	require.ErrorIs(t, store.UpdateStats(ctx, p.ID, 1, 1), persistence.ErrNotFound)
}
