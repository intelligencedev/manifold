package imagetool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/sandbox"

	"github.com/stretchr/testify/require"
)

func TestDescribeImageReadsOutsideOnlyInOffMode(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.png")
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	require.NoError(t, os.WriteFile(target, buf.Bytes(), 0600))
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		ctx := sandbox.WithSandboxMode(context.Background(), mode)
		data, err := readDescribeImage(ctx, base, target)
		if mode != config.SandboxModeOff {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "image/png", data.mime)
		require.NotEmpty(t, data.base64)
	}
}

func TestDescribeImageRejectsUntrustedInput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "tile.png")
	writeTestPNG(t, file)
	attempted := false
	tool := NewDescribeTool(nil, dir, "", "https://configured.example/v1", func(string) llm.Provider { attempted = true; return nil })
	require.NotContains(t, tool.JSONSchema()["parameters"].(map[string]any)["properties"], "base_url")
	for _, raw := range []string{`{"path":"tile.png","base_url":"https://other.invalid"}`, `{"path":"tile.png","model":"other"}`} {
		out, err := tool.Call(t.Context(), json.RawMessage(raw))
		require.NoError(t, err)
		require.Equal(t, false, out.(map[string]any)["ok"])
		require.False(t, attempted)
	}
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(content, []byte("private trailing data")...), 0600))
	got, err := readDescribeImage(t.Context(), dir, "tile.png")
	require.NoError(t, err)
	clean, err := base64.StdEncoding.DecodeString(got.base64)
	require.NoError(t, err)
	require.NotContains(t, string(clean), "private trailing data")
	for _, data := range [][]byte{[]byte("not an image"), content[:len(content)/2]} {
		require.NoError(t, os.WriteFile(file, data, 0600))
		_, err = readDescribeImage(t.Context(), dir, "tile.png")
		require.Error(t, err)
	}
	require.NoError(t, os.Truncate(file, 17<<20))
	_, err = readDescribeImage(t.Context(), dir, "tile.png")
	require.Error(t, err)
}
func TestDescribeImageDimensions(t *testing.T) {
	for _, tc := range [][4]int{{2, 3, 2, 3}, {4096, 2048, 2048, 1024}, {1, 100000, 1, 2048}, {100000, 1, 2048, 1}} {
		w, h := describeImageTargetSize(tc[0], tc[1])
		require.Equal(t, tc[2:], []int{w, h})
	}
}

// A thin line must fade when reduced 4x, not vanish between sampled pixels.
func TestDescribeImageDownscaleKeepsThinLines(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 4000, 4000))
	for y := range 4000 {
		src.SetGray(1000, y, color.Gray{Y: 255})
	}
	path := filepath.Join(t.TempDir(), "line.png")
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, png.Encode(f, src))
	require.NoError(t, f.Close())

	data, _, err := readImageFile(path)
	require.NoError(t, err)
	out, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 1024, out.Bounds().Dx())
	var total uint32
	for x := range out.Bounds().Dx() {
		r, _, _, _ := out.At(x, 500).RGBA()
		total += r >> 8
	}
	require.Greater(t, total, uint32(40))
}
