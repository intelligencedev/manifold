package constitution

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestActivateOnlyExistingVersion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc := NewService(NewStore(nil))
	require.NoError(t, svc.Init(ctx))
	_, ok, err := svc.GetActive(ctx)
	require.NoError(t, err)
	require.False(t, ok)
	first, err := svc.Create(ctx, "first", 1)
	require.NoError(t, err)
	second, err := svc.Create(ctx, "second", 2)
	require.NoError(t, err)
	require.Equal(t, first.Version+1, second.Version)
	require.NotEqual(t, first.ID, second.ID)
	for _, v := range []Version{first, second} {
		active, err := svc.Activate(ctx, v.ID)
		require.NoError(t, err)
		require.True(t, active.Active)
		require.Equal(t, v.Body, active.Body)
	}
	_, err = svc.Activate(ctx, "missing")
	require.ErrorIs(t, err, ErrVersionNotFound)
	got, ok, err := svc.GetActive(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, second.ID, got.ID)
	list, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.False(t, list[0].Active)
	require.True(t, list[1].Active)
}
