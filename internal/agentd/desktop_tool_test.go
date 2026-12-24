package agentd

import (
	"context"
	"encoding/json"
	"testing"

	"manifold/internal/agent"
	"manifold/internal/computeruse/controller"
	"manifold/internal/sandbox"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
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
	tool := &desktopTool{chat: "chat", model: "run-model", stops: neverStopped, run: func(ctx context.Context, chat, model, goal string, _ uint64) (controller.Status, error) {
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
	tool := &desktopTool{chat: "chat", model: "m", stops: neverStopped, run: func(ctx context.Context, chat, model, goal string, _ uint64) (controller.Status, error) {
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

func TestDesktopResultDoesNotRepeatUnconfirmedWork(t *testing.T) {
	for phase, retry := range map[string]bool{"unverified": false, "previewed": false, "step limit": true} {
		result := desktopResult(controller.Status{Phase: phase}, false)
		require.Equal(t, retry, result["retry"], phase)
		require.Equal(t, !retry, result["instruction"] != nil, phase)
	}
	result := desktopResult(controller.Status{Phase: "unverified"}, false)
	require.Contains(t, result["instruction"], "No action was sent")
	result = desktopResult(controller.Status{Phase: "unverified", Actions: 2}, false)
	require.Contains(t, result["instruction"], "no picture")
	require.Equal(t, 2, result["actions_sent"])
}

func neverStopped() uint64 { return 0 }

func TestDesktopStopHoldsUntilTheNextMessage(t *testing.T) {
	ctx := sandbox.WithSessionID(t.Context(), "chat")
	calls, stops := 0, uint64(3)
	during := func(context.Context, string, string, string, uint64) (controller.Status, error) {
		calls++
		stops++
		return controller.Status{Bundle: "com.apple.Safari", Phase: "stopped", Case: "context canceled", Step: 1}, nil
	}
	count := func() uint64 { return stops }
	tool := &desktopTool{chat: "chat", stops: count, seen: stops, run: during}
	raw := json.RawMessage(`{"app":"Safari","task":"Open the Moon article"}`)
	res, err := tool.Call(ctx, raw)
	require.NoError(t, err)
	result := res.(map[string]any)
	require.Equal(t, true, result["stopped_by_user"])
	require.Equal(t, false, result["retry"])
	require.Equal(t, 1, result["steps"])
	require.Equal(t, "The user stopped this task before it finished.", result["summary"])
	require.Contains(t, result["instruction"], "until their next message")

	_, err = tool.Call(ctx, json.RawMessage(`{"app":"Safari","task":"Another way"}`))
	require.ErrorContains(t, err, "The user stopped desktop control")
	require.Equal(t, 1, calls)

	// The next message gets a new tool.
	next := &desktopTool{chat: "chat", stops: count, seen: stops, run: during}
	_, err = next.Call(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, 2, calls)

	// Pressed between two tasks, with none running.
	idle := &desktopTool{chat: "chat", stops: count, seen: stops, run: during}
	stops++
	_, err = idle.Call(ctx, raw)
	require.ErrorContains(t, err, "The user stopped desktop control")
	require.Equal(t, 2, calls)
}

func TestDesktopFinishShowsTheChatOnceAfterUse(t *testing.T) {
	ctx := sandbox.WithSessionID(t.Context(), "chat")
	var shown []string
	show := func(chat string) { shown = append(shown, chat) }
	tool := &desktopTool{chat: "chat", stops: neverStopped, run: func(context.Context, string, string, string, uint64) (controller.Status, error) {
		return controller.Status{Phase: "blocked"}, nil
	}}
	tool.finish(show)
	require.Empty(t, shown, "an answer without another app moves nothing")
	for _, task := range []string{"one", "two"} {
		_, err := tool.Call(ctx, json.RawMessage(`{"app":"Safari","task":"`+task+`"}`))
		require.NoError(t, err)
	}
	require.Empty(t, shown, "not between two tasks")
	tool.finish(show)
	tool.finish(show)
	require.Equal(t, []string{"chat"}, shown)
}
