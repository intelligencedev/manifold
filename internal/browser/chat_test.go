package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatAccess(t *testing.T) {
	l := fixture(t)
	a, e := NewChat(l.svc, []string{site})
	require.NoError(t, e)
	defer a.Close()
	require.Error(t, a.Arm(1, "chat", "p", "https://not-authorized.invalid"))
	require.NoError(t, a.Arm(1, "chat", "p", site))
	for _, s := range []Scope{{2, "chat", "p", "", "orchestrator"}, {1, "chat", "p", "", "other"}, {1, "chat", "q", "", "orchestrator"}, {1, "another", "p", "", "orchestrator"}} {
		ctx, finish := StartTurn(l.ctx, s.User, s.Chat, s.Project, s.Agent)
		_, e = a.Call(WithCall(ctx, "a"), []byte(`{"action":"observe"}`))
		require.ErrorIs(t, e, Denied)
		finish()
	}
	require.Empty(t, l.f.calls)
	ctx, end := StartTurn(l.ctx, 1, "chat", "p", "orchestrator")
	defer end()
	_, e = a.Call(WithCall(ctx, "a"), []byte(`{"action":"observe"}`))
	require.NoError(t, e)
	other, end2 := StartTurn(l.ctx, 1, "chat", "p", "orchestrator")
	defer end2()
	_, e = a.Call(WithCall(other, "a"), []byte(`{"action":"observe"}`))
	require.ErrorIs(t, e, Denied)
	a.Stop(1, "chat")
	_, e = a.Call(WithCall(ctx, "a"), []byte(`{"action":"observe"}`))
	require.ErrorIs(t, e, Denied)
	require.Len(t, l.f.calls, 1)
}
