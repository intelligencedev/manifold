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

func TestBrowserToolContractAndPreviewLifetime(t *testing.T) {
	l := fixture(t)
	for _, sites := range [][]string{nil, {"http://fixture.invalid"}, {"https://localhost"}, {site + "/path"}} {
		_, err := NewManagedChat(l.svc, sites, true)
		require.ErrorIs(t, err, Invalid)
	}
	for _, edits := range []bool{true, false} {
		a, err := NewManagedChat(l.svc, []string{site}, edits)
		require.NoError(t, err)
		schema := a.JSONSchema()
		require.Equal(t, "browser", a.Name())
		require.Equal(t, a.Name(), schema["name"])
		action := schema["parameters"].(map[string]any)["properties"].(map[string]any)["action"].(map[string]any)
		actions := action["enum"].([]string)
		require.Contains(t, actions, "observe")
		if edits {
			require.Contains(t, actions, "fill")
			require.Contains(t, actions, "select")
			require.Contains(t, schema["description"], "review")
			a.Close()
			continue
		}
		defer a.Close()
		require.NotContains(t, actions, "fill")
		require.NotContains(t, actions, "select")
		require.NoError(t, a.Arm(1, "chat", "project", site))
		ctx, finish := StartTurn(l.ctx, 1, "chat", "project", "orchestrator")
		defer finish()
		_, err = a.Call(ctx, []byte(`{"action":"observe"}`))
		require.ErrorIs(t, err, Denied)
		l.f.answer = Output{PNG: []byte("fixture preview")}
		_, err = a.Call(WithCall(ctx, "fixture"), []byte(`{"action":"capture"}`))
		require.NoError(t, err)
		id := a.Status(1, "chat", "project").Preview
		require.NotEmpty(t, id)
		data, err := a.Preview(ctx, 1, "chat", "project", id)
		require.NoError(t, err)
		require.Equal(t, "fixture preview", string(data))
		for _, project := range []string{"other", "project"} {
			if project == "project" {
				a.Stop(1, "chat")
			}
			data, err := a.Preview(ctx, 1, "chat", project, id)
			require.ErrorIs(t, err, Denied)
			require.Empty(t, data)
		}
	}
}

func TestChromeFailureCategories(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"missing", "reference", "timeout", "capacity"} {
		e := chromeFailures[name]
		require.NotEmpty(t, e.Error(), name)
		if name == "missing" || name == "reference" {
			require.ErrorIs(t, e, Stale)
		} else {
			require.NotErrorIs(t, e, Stale)
		}
		require.NotErrorIs(t, e, Denied)
	}
}

func TestSuspendInvalidatesBrowserTurns(t *testing.T) {
	l := fixture(t)
	a, err := NewChat(l.svc, []string{site})
	require.NoError(t, err)
	defer a.Close()
	require.NoError(t, a.Arm(1, "chat", "p", site))
	ctx, end := StartTurn(l.ctx, 1, "chat", "p", "orchestrator")
	defer end()
	_, err = a.Call(WithCall(ctx, "initial"), []byte(`{"action":"observe"}`))
	require.NoError(t, err)
	a.SetSleeping(true)
	require.ErrorIs(t, a.Arm(1, "chat", "p", site), Denied)
	a.SetSleeping(false)
	_, err = a.Call(WithCall(ctx, "after"), []byte(`{"action":"observe"}`))
	require.ErrorIs(t, err, Denied)
	require.NoError(t, a.Arm(1, "chat", "p", site))
	a.Close()
	a.SetSleeping(false)
	require.ErrorIs(t, a.Arm(1, "chat", "p", site), Denied)
}
