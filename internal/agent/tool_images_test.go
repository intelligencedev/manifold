package agent

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent/skillstate"
	"manifold/internal/llm"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	"manifold/internal/tools/web"
)

func TestScreenshotSurvivesToolOutputBudget(t *testing.T) {
	data := bytes.Repeat([]byte("pixels"), 10000)
	payload, err := json.Marshal(map[string]any{"ok": true, "png_base64": data, "path": "shot.png"})
	require.NoError(t, err)
	engine := &Engine{ToolOutputTokenLimit: 100}
	call := llm.ToolCall{Name: "web_screenshot", ID: "shot"}
	msg := engine.toolResultMessage(t.Context(), call, payload)
	require.Equal(t, call.ID, msg.ToolID)
	require.JSONEq(t, `{"ok":true,"path":"shot.png"}`, msg.Content)
	require.Equal(t, []llm.GeneratedImage{{MIMEType: "image/png", Data: data}}, msg.Images)

	batch := []byte(`{"results":[{"tool_name":"lookup","payload":{"value":1}},{"tool_name":"web_screenshot","payload":` + string(payload) + `}]}`)
	msg = engine.toolResultMessage(t.Context(), llm.ToolCall{Name: "multi_tool_use_parallel"}, batch)
	require.JSONEq(t, `{"results":[{"tool_name":"lookup","payload":{"value":1}},{"tool_name":"web_screenshot","image_index":0,"payload":{"ok":true,"path":"shot.png"}}]}`, msg.Content)
	require.Equal(t, data, msg.Images[0].Data)
}

// Set MANIFOLD_TEST_BROWSER=1 to exercise the real Chrome capture path locally.
func TestBrowserScreenshotOnNextModelCall(t *testing.T) {
	if os.Getenv("MANIFOLD_TEST_BROWSER") != "1" {
		t.Skip("requires a local Chrome desktop")
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<body style="background:#2468ac"></body>`))
	}))
	defer page.Close()
	reg := tools.NewRegistry()
	reg.Register(web.NewScreenshotTool())
	args, err := json.Marshal(map[string]any{"url": page.URL, "full_page": false})
	require.NoError(t, err)
	provider := &harnessScriptedProvider{responses: []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "capture", Name: "web_screenshot", Args: args}}},
		{Role: "assistant", Content: "done"},
	}}
	engine := &Engine{LLM: provider, Tools: reg, MaxSteps: 3, ToolOutputTokenLimit: 100}
	_, err = engine.Run(sandbox.WithBaseDir(t.Context(), t.TempDir()), "Inspect the page", nil)
	require.NoError(t, err)
	require.Len(t, provider.calls, 2)
	for _, msg := range provider.calls[1] {
		if msg.Role != "tool" || msg.ToolID != "capture" {
			continue
		}
		require.Len(t, msg.Images, 1, msg.Content)
		require.NotContains(t, msg.Content, "png_base64")
		img, err := png.Decode(bytes.NewReader(msg.Images[0].Data))
		require.NoError(t, err)
		r, g, b, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
		require.Equal(t, []uint32{0x24, 0x68, 0xac}, []uint32{r >> 8, g >> 8, b >> 8})
		return
	}
	t.Fatal("second model request omitted capture result")
}

func TestSkillStateRestoresScreenshotForNextPrompt(t *testing.T) {
	provider := &harnessScriptedProvider{responses: []llm.Message{skillStateStepCall("done", `{"reasoning":"inspected","state_patch":{},"done":true,"result":"finished"}`)}}
	engine := newSkillStateEngine(t, provider, &warehouseTool{})
	engine.Checkpointer = newMemoryCheckpointer()
	observation := llm.Message{Content: "capture metadata", Images: []llm.GeneratedImage{{MIMEType: "image/png", Data: []byte{1, 2, 3}}}}
	err := engine.saveSkillStateCheckpoint(t.Context(), 0, skillstate.NewState(engine.SkillStateSpec.InitialState), observation, false, "")
	require.NoError(t, err)
	_, err = engine.Run(t.Context(), "inspect", nil)
	require.NoError(t, err)
	require.Len(t, provider.calls, 1)
	prompt := provider.calls[0]
	require.Equal(t, observation.Images, prompt[len(prompt)-1].Images)
}
