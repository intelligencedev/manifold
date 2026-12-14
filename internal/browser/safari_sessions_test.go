package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestSafariSessionCounts(t *testing.T) {
	rec := signalstest.New(t, nil)
	ctx := signals.WithRecorder(t.Context(), rec)
	s := NewSafariSessions()
	var token string
	s.transport = func(_ context.Context, line string) string {
		fields := strings.Fields(line)
		require.Len(t, fields, 3)
		if fields[0] == "grant" {
			token = fields[1]
			require.Len(t, token, 64)
			return "granted\n"
		}
		require.Equal(t, token, fields[1])
		return "count 12\n"
	}
	tool := BrowserTool{Safari: s}
	require.Equal(t, "browser", tool.Name())
	require.Contains(t, tool.JSONSchema(), "parameters")
	require.Error(t, s.Arm(ctx, 1, "chat", "project", ""))
	require.NoError(t, s.Arm(ctx, 1, "chat", "project", "12345678"))
	require.True(t, s.Active(1, "chat", "project"))
	count, ok := ActiveGrants(nil, nil, s)
	require.True(t, ok)
	require.Equal(t, 1, count)
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 2)
	require.Equal(t, signals.BrowserGrant, events[1].Action)
	require.Equal(t, signals.OutcomeSuccess, events[1].Outcome)
	raw := json.RawMessage(`{"action":"safari_count_tabs"}`)
	for _, scope := range []Scope{{User: 2, Chat: "chat", Project: "project", Agent: "orchestrator"}, {User: 1, Chat: "other", Project: "project", Agent: "orchestrator"}, {User: 1, Chat: "chat", Project: "other", Agent: "orchestrator"}, {User: 1, Chat: "chat", Project: "project", Agent: "delegated"}} {
		bad, finish := s.StartTurn(ctx, scope.User, scope.Chat, scope.Project, scope.Agent)
		_, err := tool.Call(WithCall(bad, "1"), raw)
		require.ErrorIs(t, err, Denied)
		finish()
	}
	turn, finish := s.StartTurn(ctx, 1, "chat", "project", "orchestrator")
	defer finish()
	_, err := tool.Call(WithCall(turn, "1"), json.RawMessage(`{"action":"safari_count_tabs","url":"https://invalid.test"}`))
	require.ErrorIs(t, err, Invalid)
	result, err := tool.Call(WithCall(turn, "1"), raw)
	require.NoError(t, err)
	require.True(t, Used(turn))
	b, _ := json.Marshal(result)
	require.NotContains(t, string(b), token)
	got, _ := TakeResult(turn, b)
	require.JSONEq(t, `{"action":"safari_count_tabs","count":12}`, string(got))
	got, _ = TakeResult(turn, b)
	require.Contains(t, string(got), "stale")
	_, err = tool.Call(WithCall(turn, "1"), raw)
	require.ErrorIs(t, err, Denied)
	other, end := s.StartTurn(ctx, 1, "chat", "project", "orchestrator")
	defer end()
	_, err = tool.Call(WithCall(other, "2"), raw)
	require.ErrorIs(t, err, Denied)
	result, err = tool.Call(WithCall(turn, "2"), json.RawMessage(`{"action":"safari_count_windows"}`))
	require.NoError(t, err)
	b, _ = json.Marshal(result)
	s.Stop(1, "chat")
	got, _ = TakeResult(turn, b)
	require.Contains(t, string(got), "stale")
	require.NoError(t, s.Arm(ctx, 1, "chat", "project", "12345678"))
	finish()
	require.True(t, s.Active(1, "chat", "project"))
	_, err = tool.Call(WithCall(other, "3"), raw)
	require.ErrorIs(t, err, Denied)
	fresh, done := s.StartTurn(ctx, 1, "chat", "project", "orchestrator")
	_, err = tool.Call(WithCall(fresh, "4"), raw)
	require.NoError(t, err)
	done()
	require.False(t, s.Active(1, "chat", "project"))
}

func TestSafariRevokedInFlight(t *testing.T) {
	s := NewSafariSessions()
	started := make(chan struct{})
	s.transport = func(ctx context.Context, line string) string {
		if strings.HasPrefix(line, "grant ") {
			return "granted\n"
		}
		close(started)
		<-ctx.Done()
		return "count 1\n"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "12345678"))
	turn, finish := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	defer finish()
	errCh := make(chan error, 1)
	go func() { _, err := s.call(WithCall(turn, "a"), "safari_count_tabs"); errCh <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.Stop(1, "c")
	require.ErrorIs(t, <-errCh, Unavailable)
}

func TestSafariRequestLimits(t *testing.T) {
	s := NewSafariSessions()
	s.transport = func(ctx context.Context, line string) string {
		if strings.HasPrefix(line, "grant ") {
			return "granted\n"
		}
		return "count 0\n"
	}
	ctx := t.Context()
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "12345678"))
	turn, finish := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	defer finish()
	for i := range 16 {
		_, err := s.call(WithCall(turn, string(rune('a'+i))), "safari_count_tabs")
		require.NoError(t, err)
	}
	_, err := s.call(WithCall(turn, "limit"), "safari_count_tabs")
	require.ErrorIs(t, err, Denied)
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "87654321"))
	turn, expire := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	defer expire()
	s.mu.Lock()
	s.grant.until = time.Now().Add(-time.Second)
	s.mu.Unlock()
	_, err = s.call(WithCall(turn, "expired"), "safari_count_tabs")
	require.ErrorIs(t, err, Denied)
	s.Stop(1, "c")
}

func TestSafariUnusedRunAndShutdown(t *testing.T) {
	s := NewSafariSessions()
	ctx := t.Context()
	s.transport = func(context.Context, string) string { return "granted\n" }
	early, done := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	defer done()
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "12345678"))
	_, err := s.call(WithCall(early, "early"), "safari_count_tabs")
	require.ErrorIs(t, err, Denied)
	_, end := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	end()
	require.False(t, s.Active(1, "c", "p"))
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "12345678"))
	s.Close()
	require.False(t, s.Active(1, "c", "p"))
	require.ErrorIs(t, s.Arm(ctx, 1, "c", "p", "12345678"), Denied)
}

func TestSafariParallelDispatch(t *testing.T) {
	s := NewSafariSessions()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	entered := make(chan string, 2)
	unblock := make(chan struct{})
	s.transport = func(ctx context.Context, line string) string {
		fields := strings.Fields(line)
		if fields[0] == "grant" {
			return "granted\n"
		}
		entered <- fields[2]
		select {
		case <-unblock:
		case <-ctx.Done():
		}
		return "count 2\n"
	}
	require.NoError(t, s.Arm(ctx, 1, "c", "p", "12345678"))
	run, done := s.StartTurn(ctx, 1, "c", "p", "orchestrator")
	defer done()
	results := make(chan error, 2)
	call := func(op string) { _, err := s.call(WithCall(run, op), op); results <- err }
	go call("safari_count_tabs")
	select {
	case n := <-entered:
		require.Equal(t, "1", n)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go call("safari_count_windows")
	select {
	case <-entered:
		t.Fatal("second request overtook first")
	case <-time.After(50 * time.Millisecond):
	}
	close(unblock)
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	require.Equal(t, "2", <-entered)
}

func TestSuspendInvalidatesSafariGrant(t *testing.T) {
	s := NewSafariSessions()
	defer s.Close()
	s.transport = func(context.Context, string) string { return "granted\n" }
	arm := func() error { return s.Arm(t.Context(), 1, "chat", "p", "12345678") }
	require.NoError(t, arm())
	s.SetSleeping(true)
	require.ErrorIs(t, arm(), Denied)
	s.SetSleeping(false)
	require.False(t, s.Active(1, "chat", "p"))
	require.NoError(t, arm())
	s.Close()
	s.SetSleeping(false)
	require.ErrorIs(t, arm(), Denied)
}
