package imagetool

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/llm"
	"manifold/internal/tools"

	"github.com/stretchr/testify/require"
)

type imageProvider struct {
	llm.Provider
	model  string
	calls  int
	prompt string
}

func (p *imageProvider) Chat(_ context.Context, messages []llm.Message, _ []llm.ToolSchema, model string) (llm.Message, error) {
	p.model = model
	p.calls++
	p.prompt = messages[1].Content
	return llm.Message{Content: "a blue square"}, nil
}

func TestImageProviderSelectionAndCancellation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTestPNG(t, filepath.Join(dir, "tile.png"))
	preferred, fallback, scoped := &imageProvider{}, &imageProvider{}, &imageProvider{}
	ctx := tools.WithProvider(t.Context(), scoped)
	tool := NewDescribeTool(fallback, dir, " vision ", " https://configured.invalid/v1 ", func(endpoint string) llm.Provider {
		require.Equal(t, "https://configured.invalid/v1", endpoint)
		return preferred
	})
	req := json.RawMessage(`{"path":"tile.png","prompt":"Colour?"}`)
	result, err := tool.Call(ctx, req)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"ok": true, "output": "a blue square"}, result)
	require.Equal(t, "vision", preferred.model)
	require.Contains(t, preferred.prompt, "Colour?")
	require.Contains(t, preferred.prompt, "data:image/png;base64,")
	require.Zero(t, fallback.calls)
	require.Zero(t, scoped.calls)
	tool.NewWithBaseURL = nil
	result, err = tool.Call(ctx, req)
	require.NoError(t, err)
	require.Equal(t, false, result.(map[string]any)["ok"])
	require.Zero(t, scoped.calls)
	tool.DefaultBaseURL = ""
	_, err = tool.Call(ctx, req)
	require.NoError(t, err)
	require.Equal(t, 1, scoped.calls)
	_, err = tool.Call(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, 1, fallback.calls)
	_, err = tool.Call(ctx, json.RawMessage("{"))
	require.Error(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = tool.Call(canceled, req)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, scoped.calls)
}

func TestImageResizePreservesAspectAndFormat(t *testing.T) {
	t.Parallel()
	src := image.NewRGBA(image.Rect(20, 30, 4116, 94))
	var encoded bytes.Buffer
	require.NoError(t, jpeg.Encode(&encoded, src, nil))
	path := filepath.Join(t.TempDir(), "wide.jpg")
	require.NoError(t, os.WriteFile(path, encoded.Bytes(), 0600))
	data, mime, err := readImageFile(path)
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", mime)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 2048, cfg.Width)
	require.Equal(t, 32, cfg.Height)
}
