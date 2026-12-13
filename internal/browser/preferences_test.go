package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreferences(t *testing.T) {
	l := fixture(t)
	a, e := NewChat(l.svc, []string{site})
	require.NoError(t, e)
	defer a.Close()
	require.NoError(t, a.Arm(1, "a", "p", site))
	require.NoError(t, a.Arm(2, "b", "p", site))
	require.NoError(t, a.Update(l.ctx, 1, Preferences{TextOnly: true}))
	require.ErrorIs(t, a.Update(l.ctx, 1, Preferences{}), Stale)
	require.Empty(t, a.Status(1, "a", "p").Origin)
	require.Equal(t, site, a.Status(2, "b", "p").Origin)
	require.NoError(t, a.Arm(1, "a", "p", site))
	ctx, finish := StartTurn(l.ctx, 1, "a", "p", "orchestrator")
	_, e = a.Call(WithCall(ctx, "cap"), []byte(`{"action":"capture"}`))
	require.ErrorIs(t, e, Denied)
	require.Empty(t, l.f.calls)
	finish()
	require.NoError(t, a.Update(l.ctx, 1, Preferences{Paused: true, Revision: 1}))
	require.ErrorIs(t, a.Arm(1, "a", "p", site), Denied)
	a.Close()
	l.restart()
	next, e := NewChat(l.svc, []string{site})
	require.NoError(t, e)
	defer next.Close()
	p, e := next.Preferences(l.ctx, 1)
	require.NoError(t, e)
	require.True(t, p.Paused)
	require.EqualValues(t, 2, p.Revision)
}
