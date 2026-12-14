package agent

import (
	"testing"

	"manifold/internal/llm"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

func TestBrowserPrivateCallbacks(t *testing.T) {
	t.Parallel()
	for _, tc := range []llm.ToolCall{
		{Name: "multi_tool_use.parallel", Args: []byte(`{"tool_uses":[{"tool_name":"browser","arguments":{"url":"marker.test"}}]}`)},
		{Name: "browser", Args: []byte(`{"url":"marker.test"}`)},
		{Name: "multi_tool_use_parallel", Args: []byte(`{"tool_uses":[{"recipient_name":"functions.browser","parameters":{"url":"marker.test"}}]}`)},
	} {
		for _, titled := range []bool{true, false} {
			var captured string
			eng := Engine{Tools: tools.NewRegistry()}
			if titled {
				eng.OnToolWithTitle = func(_, _ string, args, result []byte, _ string) { captured = string(args) + string(result) }
			} else {
				eng.OnTool = func(_ string, args, result []byte, _ string) { captured = string(args) + string(result) }
			}
			eng.emitToolResult(tc.Name, tc.Args, []byte(`{"browser_result":"marker-receipt"}`), "id")
			require.NotEmpty(t, captured)
			require.NotContains(t, captured, "marker")
		}
	}
}

func TestBrowserPrivateHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cp := newMapRunCheckpointer()
	eng := Engine{Checkpointer: cp}
	msgs := []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Name: "browser", ID: "private", Args: []byte(`{"url":"marker.test"}`)}}},
		{Role: "tool", ToolID: "private", Content: "marker-page", BrowserEvidence: true, Images: []llm.GeneratedImage{{Data: []byte("marker-png")}}},
		{Role: "assistant", Content: "saved answer"},
	}
	require.False(t, CanCaptureRequest(ctx, msgs))
	require.True(t, CanCaptureRequest(ctx, msgs[2:]))
	captured := false
	eng.OnLLMRequest = func(LLMRequestSnapshot) { captured = true }
	eng.emitLLMRequest(ctx, msgs, nil, "test")
	require.False(t, captured)
	require.NoError(t, eng.savePreparedContext(ctx, msgs))
	saved, ok, err := eng.loadPreparedContext(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.NotContains(t, string(cp.data[preparedContextCheckpointKey]), "marker")
	require.Empty(t, saved[1].Images)
	require.Equal(t, "saved answer", saved[2].Content)
	require.Equal(t, "marker-page", msgs[1].Content)
	require.Contains(t, string(msgs[0].ToolCalls[0].Args), "marker.test")
}

func TestBrowserPrivateReplay(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cp := newMapRunCheckpointer()
	eng := Engine{Checkpointer: cp}
	call := llm.ToolCall{Name: "browser", ID: "id"}
	private := llm.Message{Role: "tool", ToolID: "id", Content: "marker", Images: []llm.GeneratedImage{{Data: []byte("private")}}}
	require.NoError(t, cp.Save(ctx, toolCheckpointKey(1, "id"), private))
	replay, found := eng.checkpointedToolResult(ctx, 1, call)
	require.True(t, found)
	require.Equal(t, expiredBrowserResult, replay.Content)
	require.Empty(t, replay.Images)
	require.NoError(t, cp.Save(ctx, preparedContextCheckpointKey, []llm.Message{{Role: "assistant", ToolCalls: []llm.ToolCall{call}}, private}))
	msgs, found, err := eng.loadPreparedContext(ctx)
	require.True(t, found)
	require.NoError(t, err)
	require.NotContains(t, msgs[1].Content, "marker")
	require.Empty(t, msgs[1].Images)
}

func TestBrowserPrivateScreenshotBatches(t *testing.T) {
	t.Parallel()
	ctx := newResultContext(t.Context())
	var msgs []llm.Message
	for _, id := range []string{"browser", "a", "b", "c"} {
		msgs = append(msgs, llm.Message{Role: "assistant"}, llm.Message{Role: "tool", ToolID: id, BrowserEvidence: id == "browser", Images: []llm.GeneratedImage{{Data: []byte("image")}}})
	}
	compact := compactScreenshots(ctx, msgs)
	require.Len(t, compact[1].Images, 1)
	require.Contains(t, archiveFrom(ctx).images, "a")
	require.NotContains(t, archiveFrom(ctx).images, "browser")
}
