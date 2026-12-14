package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"

	"github.com/stretchr/testify/require"
)

func TestBrowserSignals(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	rec := signalstest.New(t, nil)
	l.ctx = signals.WithRecorder(l.ctx, rec)
	_, err := l.run("forbidden", draft)
	require.ErrorIs(t, err, Denied)
	require.Empty(t, signalstest.Of[signals.ToolEnded](rec))
	l.f.answer.Text = strings.Repeat(canary, 2048)
	obs, err := l.run("read", read)
	require.NoError(t, err)
	require.True(t, obs.Partial)
	l.f.err = Stale
	_, err = l.run("moved", read)
	require.ErrorIs(t, err, Stale)
	l.f.err = nil
	l.approve(draft)
	_, err = l.run("first", draft)
	require.NoError(t, err)
	_, err = l.run("repeated", draft)
	require.NoError(t, err)
	counts := signalstest.Of[signals.ToolEnded](rec)
	require.Len(t, counts, 3)
	require.Equal(t, signals.ToolBrowser, counts[0].Class)
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 4)
	require.Equal(t, signals.BrowserCheck, events[0].Action)
	require.True(t, events[1].Partial)
	require.True(t, events[2].Stale)
	require.Equal(t, signals.BrowserEdit, events[3].Action)
	encoded, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), canary)
	require.NotContains(t, string(encoded), site)
}

func TestBrowserSignalsCancellation(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	rec := signalstest.New(t, nil)
	ctx, cancel := context.WithCancel(signals.WithRecorder(t.Context(), rec))
	defer cancel()
	l.f.entered = make(chan struct{})
	done := make(chan error, 1)
	go func() { _, err := l.svc.Run(ctx, l.b, "read", read); done <- err }()
	<-l.f.entered
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 1)
	require.Equal(t, signals.OutcomeCancelled, events[0].Outcome)
	require.Len(t, signalstest.Of[signals.ToolEnded](rec), 1)
}

func TestActiveGrants(t *testing.T) {
	t.Parallel()
	l := fixture(t)
	rec := signalstest.New(t, nil)
	l.svc.recorder = rec
	chat, err := NewChat(l.svc, []string{site})
	require.NoError(t, err)
	defer chat.Close()
	require.NoError(t, chat.Arm(1, "one", "p", site))
	require.NoError(t, chat.Arm(1, "two", "p", site))
	n, ok := ActiveGrants(chat, nil, nil)
	require.True(t, ok)
	require.Equal(t, 2, n)
	chat.mu.Lock()
	_, ok = ActiveGrants(chat, nil, nil)
	chat.mu.Unlock()
	require.False(t, ok)
	chat.StopOwner(1)
	n, ok = ActiveGrants(chat, nil, nil)
	require.True(t, ok)
	require.Zero(t, n)
	require.Len(t, signalstest.Of[signals.BrowserEnded](rec), 4)
}
