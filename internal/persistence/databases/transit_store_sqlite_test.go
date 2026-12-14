package databases

import (
	"errors"
	"manifold/internal/persistence"
	"manifold/internal/transit"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTransitPrefixScope(t *testing.T) {
	for name, store := range map[string]transit.Store{
		"memory": NewMemoryTransitStore(),
		"sqlite": NewSQLiteTransitStore(openTestSQLite(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			keys := []string{"test_a", "test%a", "testXa", "Test_a"}
			for _, key := range keys {
				_, err := store.Create(ctx, 1, 1, []transit.CreateMemoryItem{{KeyName: key, Value: "sample"}})
				require.NoError(t, err)
			}
			_, err := store.Create(ctx, 2, 2, []transit.CreateMemoryItem{{KeyName: keys[0], Value: "other"}})
			require.NoError(t, err)
			for _, prefix := range []string{"test_", "test%"} {
				req := transit.ListRequest{Prefix: prefix, Limit: 10}
				listed, err := store.ListKeys(ctx, 1, req)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				require.Equal(t, prefix+"a", listed[0].KeyName)
				recent, err := store.ListRecent(ctx, 1, req)
				require.NoError(t, err)
				require.Equal(t, listed, recent)
				hits, err := store.SearchText(ctx, 1, transit.SearchRequest{Query: "sample", Prefix: prefix, Limit: 10})
				require.NoError(t, err)
				require.Len(t, hits, 1)
				require.Equal(t, listed[0].KeyName, hits[0].Record.KeyName)
			}
			require.NoError(t, store.Delete(ctx, 1, keys))
			remaining, err := store.Get(ctx, 2, keys[:1])
			require.NoError(t, err)
			require.Len(t, remaining, 1)
			require.Equal(t, "other", remaining[0].Value)
		})
	}
}

func TestSQLiteTransitCompareAndSet(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := NewSQLiteTransitStore(openTestSQLite(t))
	_, err := store.Create(ctx, 0, 2, []transit.CreateMemoryItem{{KeyName: "shared", Value: "first", EmbedSource: "description"}})
	require.NoError(t, err)
	_, err = store.Create(ctx, 0, 2, []transit.CreateMemoryItem{{KeyName: "orphan"}, {KeyName: "shared"}})
	require.ErrorIs(t, err, persistence.ErrRevisionConflict)
	extra, err := store.Get(ctx, 0, []string{"orphan"})
	require.NoError(t, err)
	require.Empty(t, extra)
	const n = 16
	start := make(chan struct{})
	results := make(chan error, n)
	for i := range n {
		go func() {
			<-start
			_, err := store.Update(ctx, 0, int64(i), transit.UpdateMemoryRequest{KeyName: "shared", Value: "second", IfVersion: 1})
			results <- err
		}()
	}
	close(start)
	var successes int
	for range n {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, persistence.ErrRevisionConflict):
		default:
			t.Errorf("unexpected write result: %v", err)
		}
	}
	require.Equal(t, 1, successes)
	_, err = store.Update(ctx, 5, 2, transit.UpdateMemoryRequest{KeyName: "shared", IfVersion: 2})
	require.ErrorIs(t, err, persistence.ErrNotFound)
	updated, err := store.Update(ctx, 0, 5, transit.UpdateMemoryRequest{KeyName: "shared", Value: "third", Embed: new(false)})
	require.NoError(t, err)
	require.EqualValues(t, 3, updated.Version)
	require.Equal(t, "description", updated.EmbedSource)
	require.False(t, updated.Embed)
	require.EqualValues(t, 5, updated.UpdatedBy)
}
