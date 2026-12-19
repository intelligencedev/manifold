package imagetool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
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
		// Bilinear sampling reads only four pixels, so past a 2x reduction it
		// would skip some. Halving first averages every pixel in.
		for w/2 >= width && h/2 >= height {
			w, h = w/2, h/2
			half := image.NewRGBA(image.Rect(0, 0, w, h))
			bilinearScale(half, img)
			img = half
		}
		dst := image.NewRGBA(image.Rect(0, 0, width, height))
		bilinearScale(dst, img)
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
	scale := min(1.0, 1024.0/float64(min(width, height)), 2048.0/float64(max(width, height)))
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

// bilinearScale scales src into dst using bilinear interpolation so text and
// edges stay legible when downscaling screenshots or diagrams.
func bilinearScale(dst *image.RGBA, src image.Image) {
	sb := src.Bounds()
	sw := sb.Dx()
	sh := sb.Dy()
	dw := dst.Bounds().Dx()
	dh := dst.Bounds().Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	xRatio := float64(sw) / float64(dw)
	yRatio := float64(sh) / float64(dh)
	for y := range dh {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := min(y0+1, sh-1)
		fy := sy - float64(y0)
		for x := range dw {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := min(x0+1, sw-1)
			fx := sx - float64(x0)

			c00 := colorRGBAFloat(src.At(sb.Min.X+x0, sb.Min.Y+y0))
			c10 := colorRGBAFloat(src.At(sb.Min.X+x1, sb.Min.Y+y0))
			c01 := colorRGBAFloat(src.At(sb.Min.X+x0, sb.Min.Y+y1))
			c11 := colorRGBAFloat(src.At(sb.Min.X+x1, sb.Min.Y+y1))

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			off := dst.PixOffset(x+dst.Bounds().Min.X, y+dst.Bounds().Min.Y)
			dst.Pix[off+0] = clampByte(c00[0]*w00 + c10[0]*w10 + c01[0]*w01 + c11[0]*w11)
			dst.Pix[off+1] = clampByte(c00[1]*w00 + c10[1]*w10 + c01[1]*w01 + c11[1]*w11)
			dst.Pix[off+2] = clampByte(c00[2]*w00 + c10[2]*w10 + c01[2]*w01 + c11[2]*w11)
			dst.Pix[off+3] = clampByte(c00[3]*w00 + c10[3]*w10 + c01[3]*w01 + c11[3]*w11)
		}
	}
}

func colorRGBAFloat(c color.Color) [4]float64 {
	r, g, b, a := c.RGBA()
	return [4]float64{float64(r >> 8), float64(g >> 8), float64(b >> 8), float64(a >> 8)}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
