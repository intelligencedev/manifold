package agentd

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"manifold/internal/agent"
	"manifold/internal/computeruse/controller"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
)

func TestDesktopNativeScope(t *testing.T) {
	var h desktopHost
	h.current.Store(&controller.Desktop{})
	var req chatRunRequest
	require.NoError(t, json.Unmarshal([]byte(`{"session_id":"a","DesktopLocal":true,"desktop_ticket":"fake"}`), &req))
	require.Empty(t, h.issue(req))
	req.DesktopLocal = true
	require.False(t, h.claim(h.issue(req), "other"))
	id := h.issue(req)
	require.True(t, h.claim(id, "a"))
	require.False(t, h.claim(id, "a"))
	base := tools.NewRegistry()
	base.Register(&desktopTestBase{})
	eng := &agent.Engine{Tools: base}
	req.ChromeOnly = true
	h.attach(eng, req)
	require.NotContains(t, tools.SchemaNames(eng.Tools), "desktop_control")
	req.ChromeOnly = false
	h.attach(eng, req)
	require.Contains(t, tools.SchemaNames(eng.Tools), "desktop_control")
	require.NotContains(t, tools.SchemaNames(base), "desktop_control")
}

type desktopTestBase struct{ desktopTool }

func (*desktopTestBase) Name() string { return "base" }

func TestDesktopNativeCall(t *testing.T) {
	ctx := sandbox.WithSessionID(t.Context(), "chat")
	calls := 0
	tool := &desktopTool{chat: "chat", model: "run-model", run: func(ctx context.Context, chat, model, goal string) (controller.Status, error) {
		calls++
		require.Equal(t, "run-model", model)
		require.Equal(t, "Calculator: Calculate five plus two", goal)
		return controller.Status{Phase: "denied"}, nil
	}}
	raw := json.RawMessage(`{"app":"Calculator","task":"Calculate five plus two"}`)
	_, e := tool.Call(t.Context(), raw)
	require.Error(t, e)
	_, e = tool.Call(ctx, json.RawMessage(`{"app":"x","task":"send","approved":true}`))
	require.Error(t, e)
	_, e = tool.Call(ctx, raw)
	require.NoError(t, e)
	_, e = tool.Call(ctx, json.RawMessage(`{"app":"x","task":"retry"}`))
	require.Error(t, e)
	require.Equal(t, 1, calls)
}

func TestDesktopDuplicateGuardScopedToDispatchedTask(t *testing.T) {
	ctx := sandbox.WithSessionID(t.Context(), "chat")
	calls := 0
	tool := &desktopTool{chat: "chat", model: "m", run: func(ctx context.Context, chat, model, goal string) (controller.Status, error) {
		calls++
		return controller.Status{
			Bundle:            "com.apple.Safari",
			Phase:             "verified",
			Verified:          true,
			Case:              "ok",
			DispatchedEffects: []controller.DispatchedEffect{{Step: 1, Action: "click", Tool: "click", Effect: "ok"}},
		}, nil
	}}
	sameTask := json.RawMessage(`{"app":"com.apple.Safari","task":"Submit form A"}`)
	otherTask := json.RawMessage(`{"app":"com.apple.Safari","task":"Read page B"}`)
	_, err := tool.Call(ctx, sameTask)
	require.NoError(t, err)
	res, err := tool.Call(ctx, sameTask)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Contains(t, res.(map[string]any)["status"], "No new action")

	// A different task in the same app is allowed.
	_, err = tool.Call(ctx, otherTask)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}
