package databases

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	persist "manifold/internal/persistence"
)

// studioStoreSuite runs the same conformance checks against every
// StudioProjectStore implementation. The memory store exists so handler and
// service tests need no database; if it drifts from sqlite the tests that use
// it stop being evidence about production behavior, so both run this suite.
func studioStoreSuite(t *testing.T, newStore func(t *testing.T) persist.StudioProjectStore) {
	ctx := context.Background()
	doc := func(name string) json.RawMessage {
		return json.RawMessage(`{"schema":1,"name":"` + name + `"}`)
	}
	record := func(id, name string) persist.StudioProject {
		return persist.StudioProject{
			ProjectID:         id,
			Name:              name,
			ManifoldProjectID: "manifold-" + id,
			Document:          doc(name),
		}
	}

	t.Run("init is idempotent", func(t *testing.T) {
		store := newStore(t)
		require.NoError(t, store.Init(ctx))
		require.NoError(t, store.Init(ctx))
	})

	t.Run("create then get", func(t *testing.T) {
		store := newStore(t)
		created, err := store.CreateProject(ctx, 1, record("song-1", "Song One"))
		require.NoError(t, err)
		require.Equal(t, int64(1), created.Version, "a new project starts at version 1")
		require.False(t, created.CreatedAt.IsZero())
		require.False(t, created.UpdatedAt.IsZero())

		got, ok, err := store.GetProject(ctx, 1, "song-1")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "Song One", got.Name)
		require.Equal(t, "manifold-song-1", got.ManifoldProjectID)
		require.JSONEq(t, string(doc("Song One")), string(got.Document))
	})

	t.Run("get missing", func(t *testing.T) {
		store := newStore(t)
		_, ok, err := store.GetProject(ctx, 1, "nope")
		require.NoError(t, err, "a missing project is not an error")
		require.False(t, ok)
	})

	t.Run("duplicate id rejected", func(t *testing.T) {
		store := newStore(t)
		_, err := store.CreateProject(ctx, 1, record("song-1", "One"))
		require.NoError(t, err)
		_, err = store.CreateProject(ctx, 1, record("song-1", "Again"))
		require.Error(t, err)
	})

	t.Run("list is scoped to the user", func(t *testing.T) {
		store := newStore(t)
		_, err := store.CreateProject(ctx, 1, record("a", "A"))
		require.NoError(t, err)
		_, err = store.CreateProject(ctx, 1, record("b", "B"))
		require.NoError(t, err)
		_, err = store.CreateProject(ctx, 2, record("c", "C"))
		require.NoError(t, err)

		mine, err := store.ListProjects(ctx, 1)
		require.NoError(t, err)
		require.Len(t, mine, 2)

		theirs, err := store.ListProjects(ctx, 2)
		require.NoError(t, err)
		require.Len(t, theirs, 1)
		require.Equal(t, "c", theirs[0].ProjectID)
	})

	t.Run("another user cannot read or delete", func(t *testing.T) {
		store := newStore(t)
		_, err := store.CreateProject(ctx, 1, record("secret", "Secret"))
		require.NoError(t, err)

		_, ok, err := store.GetProject(ctx, 2, "secret")
		require.NoError(t, err)
		require.False(t, ok)

		deleted, err := store.DeleteProject(ctx, 2, "secret")
		require.NoError(t, err)
		require.False(t, deleted)

		_, ok, err = store.GetProject(ctx, 1, "secret")
		require.NoError(t, err)
		require.True(t, ok, "the owner's project must survive another user's delete")
	})

	t.Run("replace bumps version", func(t *testing.T) {
		store := newStore(t)
		created, err := store.CreateProject(ctx, 1, record("song-1", "One"))
		require.NoError(t, err)

		next := created
		next.Name = "Renamed"
		next.Document = doc("Renamed")
		updated, err := store.ReplaceProject(ctx, 1, next, created.Version)
		require.NoError(t, err)
		require.Equal(t, created.Version+1, updated.Version)
		require.Equal(t, "Renamed", updated.Name)
		require.Equal(t, created.CreatedAt.UTC(), updated.CreatedAt.UTC(), "created_at must not move")
	})

	t.Run("replace with stale version conflicts", func(t *testing.T) {
		store := newStore(t)
		created, err := store.CreateProject(ctx, 1, record("song-1", "One"))
		require.NoError(t, err)

		next := created
		next.Document = doc("Second")
		_, err = store.ReplaceProject(ctx, 1, next, created.Version)
		require.NoError(t, err)

		// Same base version again: a second client that never refetched.
		next.Document = doc("Third")
		_, err = store.ReplaceProject(ctx, 1, next, created.Version)
		require.ErrorIs(t, err, persist.ErrStudioVersionConflict)

		got, ok, err := store.GetProject(ctx, 1, "song-1")
		require.NoError(t, err)
		require.True(t, ok)
		require.JSONEq(t, string(doc("Second")), string(got.Document),
			"a conflicting write must not modify the stored document")
	})

	t.Run("replace missing project", func(t *testing.T) {
		store := newStore(t)
		_, err := store.ReplaceProject(ctx, 1, record("ghost", "Ghost"), 1)
		require.Error(t, err)
	})

	t.Run("delete", func(t *testing.T) {
		store := newStore(t)
		_, err := store.CreateProject(ctx, 1, record("song-1", "One"))
		require.NoError(t, err)

		deleted, err := store.DeleteProject(ctx, 1, "song-1")
		require.NoError(t, err)
		require.True(t, deleted)

		deleted, err = store.DeleteProject(ctx, 1, "song-1")
		require.NoError(t, err)
		require.False(t, deleted, "deleting twice is not an error")

		_, ok, err := store.GetProject(ctx, 1, "song-1")
		require.NoError(t, err)
		require.False(t, ok)
	})

	t.Run("timestamps advance on replace", func(t *testing.T) {
		store := newStore(t)
		created, err := store.CreateProject(ctx, 1, record("song-1", "One"))
		require.NoError(t, err)

		time.Sleep(2 * time.Millisecond)
		next := created
		next.Document = doc("Two")
		updated, err := store.ReplaceProject(ctx, 1, next, created.Version)
		require.NoError(t, err)
		require.False(t, updated.UpdatedAt.Before(created.UpdatedAt))
	})
}

func TestMemoryStudioStore(t *testing.T) {
	t.Parallel()
	studioStoreSuite(t, func(t *testing.T) persist.StudioProjectStore {
		store := NewMemoryStudioStore()
		require.NoError(t, store.Init(context.Background()))
		return store
	})
}

func TestSQLiteStudioStore(t *testing.T) {
	t.Parallel()
	studioStoreSuite(t, func(t *testing.T) persist.StudioProjectStore {
		store := NewSQLiteStudioStore(openTestSQLite(t))
		require.NoError(t, store.Init(context.Background()))
		return store
	})
}
