package trust

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBudgetIsolationAndRefill(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := NewStore(nil)
	svc := NewService(store)
	require.NoError(t, svc.Init(ctx))
	_, found, err := svc.Get(ctx, "research")
	require.NoError(t, err)
	require.False(t, found)
	saved, err := store.Upsert(ctx, Budget{Name: "research", Quota: 20})
	require.NoError(t, err)
	require.False(t, saved.UpdatedAt.IsZero())
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := svc.Spend(ctx, "research", 1); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	spent, found, err := svc.Get(ctx, "research")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, 20, spent.Spent)
	before, err := svc.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []Budget{spent}, before)
	after, err := svc.Refill(ctx, "research", 10)
	require.NoError(t, err)
	require.Zero(t, after.Spent)
	require.Equal(t, 10, after.Quota)
	require.False(t, after.RefilledAt.IsZero())
	require.Equal(t, 20, before[0].Spent)
}
