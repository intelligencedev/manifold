package imagetool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"

	"manifold/internal/llm"
	"manifold/internal/llm/openai"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
)

// ProviderFactory allows building a provider with an alternate base URL.
type ProviderFactory func(baseURL string) llm.Provider

type DescribeTool struct {
	Provider       llm.Provider
	Workdir        string
	DefaultModel   string
	DefaultBaseURL string
	NewWithBaseURL ProviderFactory
}

func NewDescribeTool(p llm.Provider, workdir, defaultModel, defaultBaseURL string, f ProviderFactory) *DescribeTool {
	return &DescribeTool{Provider: p, Workdir: workdir, DefaultModel: defaultModel, DefaultBaseURL: defaultBaseURL, NewWithBaseURL: f}
}

func (t *DescribeTool) Name() string { return "describe_image" }

func (t *DescribeTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Describe an image file. " + sandbox.SchemaPathHint() + " Send a PNG, JPEG or GIF to the configured vision model (first frame only, up to 16 MiB and 16 megapixels).",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "Path to an image file."},
				"prompt": map[string]any{"type": "string", "description": "Optional additional instruction or question about the image"},
			},
			"required": []string{"path"},
		},
	}
}

func (t *DescribeTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args describeImageArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}

	if args.BaseURL != "" || args.Model != "" {
		return map[string]any{"ok": false, "error": "Choose the image provider and model in Settings."}, nil
	}
	imageData, err := readDescribeImage(ctx, t.Workdir, args.Path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}

	sys := "You are a helpful image understanding assistant. Answer concisely and describe visual details, objects, colors, text, and any notable attributes."
	userContent := describeImagePrompt(args.Prompt)
	msgs := []llm.Message{{Role: "system", Content: sys}, {Role: "user", Content: userContent}}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := t.provider(ctx)
	if p == nil {
		return map[string]any{"ok": false, "error": "Check the image provider and its credential in Settings."}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(t.DefaultModel)
	if openaiClient, ok := p.(*openai.Client); ok {
		out, err := openaiClient.ChatWithImageAttachment(ctx, msgs, imageData.mime, imageData.base64, nil, model)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "output": out.Content}, nil
	}

	msgs[1].Content = userContent + "\n\n![image](data:" + imageData.mime + ";base64," + imageData.base64 + ")\n"
	out, err := p.Chat(ctx, msgs, nil, model)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	return map[string]any{"ok": true, "output": out.Content}, nil
}

type describeImageArgs struct {
	Path    string `json:"path"`
	Prompt  string `json:"prompt"`
	Model   string `json:"model"`
	BaseURL string `json:"base_url"`
}

type describeImageData struct {
	mime   string
	base64 string
}

func readDescribeImage(ctx context.Context, workdir, path string) (describeImageData, error) {
	base := sandbox.ResolveBaseDir(ctx, workdir)
	resolved, err := sandbox.ResolveToolPath(ctx, "", base, path, false)
	if err != nil {
		return describeImageData{}, err
	}
	content, mime, err := readImageFile(resolved.Full)
	if err != nil {
		return describeImageData{}, err
	}
	return describeImageData{mime: mime, base64: base64.StdEncoding.EncodeToString(content)}, nil
}

func readImageFile(full string) ([]byte, string, error) {
	const maxBytes = 16 << 20
	const maxPixels = 16_000_000
	info, err := os.Stat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, "", fmt.Errorf("choose a regular image file up to 16 MiB")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(content) > maxBytes {
		return nil, "", fmt.Errorf("cannot read image within the 16 MiB limit")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		return nil, "", fmt.Errorf("choose a valid PNG, JPEG or GIF image")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, "", fmt.Errorf("image exceeds 16 megapixels")
	}
	img, _, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, "", fmt.Errorf("cannot decode image")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 1 || h < 1 || w > maxPixels/h {
		return nil, "", fmt.Errorf("invalid image dimensions")
	}
	if width, height := describeImageTargetSize(w, h); width != w || height != h {
		dst := image.NewRGBA(image.Rect(0, 0, width, height))
		nearestNeighborScale(dst, img)
		img = dst
	}
	// Re-encode even small images. Never send source metadata or trailing bytes.
	var buf bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
		return buf.Bytes(), "image/jpeg", err
	}
	err = png.Encode(&buf, img)
	return buf.Bytes(), "image/png", err
}
func describeImageTargetSize(width, height int) (int, int) {
	scale := min(1.0, 512.0/float64(min(width, height)), 2048.0/float64(max(width, height)))
	return max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))
}

func describeImagePrompt(prompt string) string {
	if prompt != "" {
		return prompt + "\n\n"
	}
	return "Describe the image below in plain text. Include objects, colors, scene, and any readable text."
}

func (t *DescribeTool) provider(ctx context.Context) llm.Provider {
	if endpoint := strings.TrimSpace(t.DefaultBaseURL); endpoint != "" {
		if t.NewWithBaseURL == nil {
			return nil
		}
		return t.NewWithBaseURL(endpoint)
	}
	if p := tools.ProviderFromContext(ctx); p != nil {
		return p
	}
	return t.Provider
}

// nearestNeighborScale scales src into dst using nearest-neighbor sampling.
// dst must already be allocated with the target bounds.
func nearestNeighborScale(dst *image.RGBA, src image.Image) {
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()
	dw := dst.Bounds().Dx()
	dh := dst.Bounds().Dy()

	for y := range dh {
		// compute source y
		sy := int(float64(y) * float64(sh) / float64(dh))
		if sy >= sh {
			sy = sh - 1
		}
		for x := range dw {
			sx := int(float64(x) * float64(sw) / float64(dw))
			if sx >= sw {
				sx = sw - 1
			}
			c := src.At(src.Bounds().Min.X+sx, src.Bounds().Min.Y+sy)
			dst.Set(x+dst.Bounds().Min.X, y+dst.Bounds().Min.Y, c)
		}
	}
}
