package openai

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func TestScreenshotRequestFormats(t *testing.T) {
	msgs := []llm.Message{{Role: "user", Content: "inspect"}, {Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "shot", Name: "web_screenshot", Args: json.RawMessage("{}")}, {ID: "other", Name: "lookup", Args: json.RawMessage("{}")}}},
		{Role: "tool", ToolID: "shot", Content: "metadata", Images: []llm.GeneratedImage{{Data: []byte{1, 2, 3}, MIMEType: "image/png"}}}, {Role: "tool", ToolID: "other", Content: "done"}}
	items, _ := adaptResponsesInputWithLimit(msgs, 1000)
	wire, err := json.Marshal(items[len(items)-2])
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"function_call_output","call_id":"shot","output":[{"type":"input_text","text":"metadata"},{"type":"input_image","image_url":"data:image/png;base64,AQID","detail":"auto"}]}`, string(wire))
	chat := adaptMessagesWithUserImages("", msgs, []ImageAttachment{{MimeType: "image/jpeg", Base64Data: "BAUG"}})
	require.Len(t, chat, 5)
	require.Equal(t, "shot", chat[2].OfTool.ToolCallID)
	require.Equal(t, "other", chat[3].OfTool.ToolCallID)
	require.Equal(t, "data:image/jpeg;base64,BAUG", chat[0].OfUser.Content.OfArrayOfContentParts[1].OfImageURL.ImageURL.URL)
	wire, err = json.Marshal(chat[4])
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"user","content":[{"type":"text","text":"Images from tool call shot"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AQID","detail":"auto"}}]}`, string(wire))
}
