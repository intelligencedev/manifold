package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
)

func TestScreenshotRequestFormat(t *testing.T) {
	_, msgs, err := adaptMessages([]llm.Message{{Role: "tool", ToolID: "shot", Content: "metadata", Images: []llm.GeneratedImage{{Data: []byte{1, 2, 3}, MIMEType: "image/png"}}}}, config.AnthropicPromptCacheConfig{})
	require.NoError(t, err)
	wire, err := json.Marshal(msgs[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"user","content":[{"type":"tool_result","tool_use_id":"shot","is_error":false,"content":[{"type":"text","text":"metadata"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AQID"}}]}]}`, string(wire))
}
