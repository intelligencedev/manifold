package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func (f *fake) Describe(_ Binding, _ Command) (string, error) { return "City", nil }
func TestReview(t *testing.T) {
	l := fixture(t)
	rec := signalstest.New(t, nil)
	l.ctx = signals.WithRecorder(l.ctx, rec)
	chat, e := NewManagedChat(l.svc, []string{site}, true)
	require.NoError(t, e)
	defer chat.Close()
	require.NoError(t, chat.Arm(0, "chat", "p", site))
	ctx, finish := StartTurn(l.ctx, 0, "chat", "p", "orchestrator")
	defer finish()
	for _, accept := range []bool{false, true} {
		done := make(chan error, 1)
		go func() {
			_, e := chat.Call(WithCall(ctx, "write"), []byte(`{"action":"fill","document":"d","ref":"f","values":["Paris"]}`))
			done <- e
		}()
		var r *Review
		require.Eventually(t, func() bool { r = chat.Status(0, "chat", "p").Review; return r != nil }, time.Second, time.Millisecond)
		require.Equal(t, "City", r.Label)
		require.Equal(t, "Paris", r.Value)
		require.Nil(t, chat.Status(1, "chat", "p").Review)
		require.Error(t, chat.Decide(1, "chat", "p", r.ID, true))
		require.Error(t, chat.Decide(0, "chat", "previous", r.ID, true))
		require.Error(t, chat.Decide(0, "chat", "p", "not-current", true))
		require.NoError(t, chat.Decide(0, "chat", "p", r.ID, accept))
		require.Error(t, chat.Decide(0, "chat", "p", r.ID, true))
		if accept {
			require.NoError(t, <-done)
			require.Len(t, l.f.calls, 1)
		} else {
			require.ErrorIs(t, <-done, Denied)
			require.Empty(t, l.f.calls)
		}
	}
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 3)
	require.Equal(t, signals.BrowserReview, events[0].Action)
	require.Equal(t, signals.OutcomeCancelled, events[0].Outcome)
	require.Equal(t, signals.OutcomeSuccess, events[1].Outcome)
	require.Equal(t, signals.BrowserEdit, events[2].Action)
	require.Len(t, signalstest.Of[signals.ToolEnded](rec), 1)
}

func TestStopDuringReviewRejectsLateApproval(t *testing.T) {
	l := fixture(t)
	chat, err := NewManagedChat(l.svc, []string{site}, true)
	require.NoError(t, err)
	defer chat.Close()
	require.NoError(t, chat.Arm(0, "chat", "p", site))
	ctx, end := StartTurn(t.Context(), 0, "chat", "p", "orchestrator")
	defer end()
	done := make(chan error, 1)
	go func() {
		_, err := chat.Call(WithCall(ctx, "draft"), []byte(`{"action":"fill","document":"d","ref":"f","values":["Paris"]}`))
		done <- err
	}()
	var pending *Review
	require.Eventually(t, func() bool { pending = chat.Status(0, "chat", "p").Review; return pending != nil }, time.Second, time.Millisecond)
	chat.Stop(0, "chat")
	require.Error(t, chat.Decide(0, "chat", "p", pending.ID, true))
	select {
	case err := <-done:
		require.ErrorIs(t, err, Stale)
	case <-time.After(time.Second):
		t.Fatal("stop did not release pending review")
	}
	require.Empty(t, l.f.calls)
	require.Nil(t, chat.Status(0, "chat", "p").Review)
}
