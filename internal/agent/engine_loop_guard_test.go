package agent

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
	"manifold/internal/tools"
	"manifold/internal/tools/discovery"
)

func TestIsToolErrorPayload(t *testing.T) {
	require.True(t, isToolErrorPayload(`{"error":"boom"}`))
	require.False(t, isToolErrorPayload(`{"result":"ok"}`))
	require.False(t, isToolErrorPayload(`not json`))
	require.False(t, isToolErrorPayload(`{"error":""}`))
}

func TestRepeatedToolErrorLimit(t *testing.T) {
	require.Equal(t, defaultMaxRepeatedToolErrors, (&Engine{}).repeatedToolErrorLimit())
	require.Equal(t, 3, (&Engine{MaxRepeatedToolErrors: 3}).repeatedToolErrorLimit())
	require.Equal(t, 0, (&Engine{MaxRepeatedToolErrors: -1}).repeatedToolErrorLimit()) // disabled
}

func TestRepeatedToolErrorErrorMessage(t *testing.T) {
	err := RepeatedToolErrorError{Tool: "brave_web_search", Count: 6, LastError: "401"}
	require.Contains(t, err.Error(), "brave_web_search")
	require.ErrorIs(t, err, ErrRepeatedToolErrors)
}

func TestRecordToolOutcomeTripsAfterLimit(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: 3}
	tc := llm.ToolCall{Name: "brave_web_search", Args: []byte(`{"q":"x"}`)}
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"401"}`))                        // streak 1
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"401"}`))                        // streak 2
	require.ErrorIs(t, e.recordToolOutcome(tc, `{"error":"401"}`), ErrRepeatedToolErrors) // streak 3 trips
}

func TestRecordToolOutcomeResetsOnSuccess(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: 2}
	tc := llm.ToolCall{Name: "t", Args: []byte(`{}`)}
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))                        // streak 1
	require.NoError(t, e.recordToolOutcome(tc, `{"ok":true}`))                          // success resets streak to 0
	require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))                        // streak 1 after reset
	require.ErrorIs(t, e.recordToolOutcome(tc, `{"error":"x"}`), ErrRepeatedToolErrors) // streak 2 trips
}

func TestRepeatedToolGuardDisabled(t *testing.T) {
	e := &Engine{MaxRepeatedToolErrors: -1}
	tc := llm.ToolCall{Name: "t", Args: []byte(`{}`)}
	for range 20 {
		require.NoError(t, e.recordToolOutcome(tc, `{"error":"x"}`))
	}
}

func TestEmptyToolSearchTripsGuard(t *testing.T) {
	reg := discovery.NewDiscoverableRegistry(tools.NewRegistry(), nil, nil, 10)
	e := &Engine{Tools: reg, MaxRepeatedToolErrors: 2}
	calls := []llm.ToolCall{{Name: "tool_search", ID: "first", Args: []byte("{}")}}
	msgs, err := e.dispatchToolsAtStep(t.Context(), nil, calls, -1)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Contains(t, msgs[0].Content, "requires a nonempty query")
	calls[0].ID = "second"
	_, err = e.dispatchToolsAtStep(t.Context(), msgs, calls, -1)
	require.ErrorIs(t, err, ErrRepeatedToolErrors)
}

func TestClippedSearchResumesWithLoadedTools(t *testing.T) {
	idx := discovery.NewToolIndex([]llm.ToolSchema{{Name: "create_tab", Description: strings.Repeat("open tab ", 1000)}})
	reg := discovery.NewDiscoverableRegistry(tools.NewRegistry(), idx, []string{"bootstrap"}, 10)
	e := &Engine{Tools: reg, ToolOutputTokenLimit: 128, Checkpointer: newMapRunCheckpointer()}
	call := llm.ToolCall{ID: "search", Name: "tool_search", Args: []byte(`{"names":["create_tab"]}`)}
	msg, err := e.executeToolCallForStep(t.Context(), call, 0)
	require.NoError(t, err)
	require.True(t, reg.IsActive("create_tab"))
	require.Nil(t, tools.LoadedToolNames([]byte(msg.Content)))
	fresh := reg.ForRun().(*discovery.DiscoverableRegistry)
	require.False(t, fresh.IsActive("create_tab"))
	e.Tools = fresh
	_, found := e.checkpointedToolResult(t.Context(), 0, call)
	require.True(t, found)
	require.True(t, fresh.IsActive("create_tab"))
}

func TestRecordRepeatedToolResultNudgesAtThreshold(t *testing.T) {
	e := &Engine{}
	tc := llm.ToolCall{Name: "terminal", Args: []byte(`{"command":"ls","timeout_seconds":10}`)}
	res := `{"ok":true,"exit_code":0,"stdout":"README.md\n"}`

	require.Empty(t, e.recordRepeatedToolResult(tc, res))
	require.Empty(t, e.recordRepeatedToolResult(tc, res))
	note := e.recordRepeatedToolResult(tc, res)
	require.Contains(t, note, "Loop detected")
	require.Contains(t, note, "terminal")
	require.Contains(t, note, "3 times")

	// Changing output does not trigger the identical-result nudge on call 4 until args threshold is hit.
	e2 := &Engine{}
	imgCall := llm.ToolCall{Name: "describe_image", Args: []byte(`{"path":"shot.png"}`)}
	require.Empty(t, e2.recordRepeatedToolResult(imgCall, `{"description":"v1"}`))
	require.Empty(t, e2.recordRepeatedToolResult(imgCall, `{"description":"v2"}`))
	require.Empty(t, e2.recordRepeatedToolResult(imgCall, `{"description":"v3"}`))
	argNote := e2.recordRepeatedToolResult(imgCall, `{"description":"v4"}`)
	require.Contains(t, argNote, "Loop detected")
	require.Contains(t, argNote, "describe_image")
	require.Contains(t, argNote, "4 times")

	// Error payloads are handled by recordToolOutcome, not the success nudge.
	require.Empty(t, e.recordRepeatedToolResult(tc, `{"error":"boom"}`))
}
