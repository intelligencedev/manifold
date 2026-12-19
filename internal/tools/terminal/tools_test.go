package terminal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/tools"
)

func TestTerminalToolsDriveOneSession(t *testing.T) {
	requireCommand(t, "cat")
	manager := NewManager(managerTestConfig(config.ExecConfig{}, "cat"), t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	ctx := testContext(t, "mine")
	reg := tools.NewRegistry()
	for _, tool := range []tools.Tool{NewStartTool(manager), NewReadTool(manager), NewWriteTool(manager), NewStopTool(manager), NewListTool(manager)} {
		reg.Register(tool)
	}
	call := func(session, name string, args map[string]any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		callCtx := ctx
		if session != "mine" {
			callCtx = testContext(t, session)
		}
		payload, err := reg.Dispatch(callCtx, name, raw)
		require.NoError(t, err)
		var out map[string]any
		require.NoError(t, json.Unmarshal(payload, &out))
		return out
	}

	started := call("mine", "terminal_start", map[string]any{"command": "cat", "name": "echo"})
	require.Equal(t, true, started["ok"], started)
	id := map[string]any{"terminal_id": started["terminal_id"]}
	listed := call("mine", "terminal_list", nil)["terminals"].([]any)
	require.Len(t, listed, 1)
	require.Equal(t, id["terminal_id"], listed[0].(map[string]any)["terminal_id"])

	// Another chat that learns the id still cannot see or drive the terminal.
	require.Empty(t, call("other", "terminal_list", nil)["terminals"])
	for name, args := range map[string]map[string]any{
		"terminal_read": id, "terminal_stop": id, "terminal_write": {"terminal_id": id["terminal_id"], "input": "x"},
	} {
		refused := call("other", name, args)
		require.Equal(t, false, refused["ok"], name)
		require.Equal(t, "terminal not found", refused["error"], name)
	}

	require.EqualValues(t, 6, call("mine", "terminal_write", map[string]any{"terminal_id": id["terminal_id"], "input": "hello\n"})["bytes_written"])
	waitUntil(t, func() bool {
		output, _ := call("mine", "terminal_read", id)["output"].(string)
		return strings.Contains(output, "hello")
	})
	require.Equal(t, true, call("mine", "terminal_stop", id)["stopped"])
	waitUntil(t, func() bool { return call("mine", "terminal_read", id)["running"] == false })
	require.Equal(t, false, call("mine", "terminal_stop", id)["stopped"], "an exited terminal is not stopped twice")
	require.Equal(t, "terminal has exited", call("mine", "terminal_write", map[string]any{"terminal_id": id["terminal_id"], "input": "x"})["error"])
}

func TestTerminalToolsReportBadArguments(t *testing.T) {
	t.Parallel()
	manager := NewManager(managerTestConfig(config.ExecConfig{}), t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	for want, tool := range map[string]tools.Tool{
		"command is required": NewStartTool(manager), "terminal_id is required": NewReadTool(manager),
		"terminal_id and input are required": NewWriteTool(manager), "terminal_id is required ": NewStopTool(manager),
	} {
		result, err := tool.Call(t.Context(), nil)
		require.NoError(t, err)
		payload, err := json.Marshal(result)
		require.NoError(t, err)
		require.Contains(t, string(payload), strings.TrimSpace(want))
		require.Contains(t, string(payload), `"ok":false`)
		_, err = tool.Call(t.Context(), json.RawMessage(`{"terminal_id":1,"command":1}`))
		require.ErrorContains(t, err, "invalid arguments")
	}
}

func TestTerminalReadWaitMSReturnsOnNewOutput(t *testing.T) {
	t.Parallel()
	manager := NewManager(managerTestConfig(config.ExecConfig{}, "sh"), t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	start, err := manager.Start(t.Context(), StartRequest{
		Command: "sh",
		Args:    []string{"-c", "sleep 0.5; echo ready"},
	})
	require.NoError(t, err)
	require.True(t, start.Running)

	res, err := manager.Read(t.Context(), ReadRequest{
		TerminalID: start.TerminalID,
		SinceSeq:   start.NextSeq - 1,
		WaitMS:     5000,
	})
	require.NoError(t, err)
	require.Contains(t, res.Output, "ready")
}
