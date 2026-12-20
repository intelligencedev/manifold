package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// VisionProbeResult records whether an endpoint genuinely read a randomized
// synthetic image whose marker was absent from the text prompt.
type VisionProbeResult struct {
	Supported bool   `json:"supported"`
	Model     string `json:"model"`
	Expected  string `json:"expectedDigest,omitempty"`
	Matched   bool   `json:"matched"`
	Reason    string `json:"reason,omitempty"`
}

// VisionChallenge holds a freshly generated marker image for probing.
// The marker text must never be included in the prompt text.
type VisionChallenge struct {
	Marker string
	PNG    []byte
}

// NewVisionChallenge generates a randomized 6-character marker and renders it
// into a high-contrast synthetic PNG using a pure-Go bitmap font.
func NewVisionChallenge() (VisionChallenge, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return VisionChallenge{}, err
	}
	marker := make([]byte, len(buf))
	for i, b := range buf {
		marker[i] = alphabet[int(b)%len(alphabet)]
	}
	pngBytes, err := RenderMarkerPNG(string(marker))
	if err != nil {
		return VisionChallenge{}, err
	}
	return VisionChallenge{Marker: string(marker), PNG: pngBytes}, nil
}

// ProbeVisionSupport sends ch.PNG using default loopback-only egress rules with
// a prompt that omits ch.Marker and checks that the model returns the exact marker.
func ProbeVisionSupport(ctx context.Context, client OpenAICompat, model string, ch VisionChallenge) (VisionProbeResult, error) {
	return ProbeVisionSupportWithEgress(ctx, client, model, ch, nil)
}

// ProbeVisionSupportWithEgress runs the synthetic image challenge with an
// explicit egress context (requiring DataClassPixels for non-loopback endpoints).
func ProbeVisionSupportWithEgress(ctx context.Context, client OpenAICompat, model string, ch VisionChallenge, egress *EgressContext) (VisionProbeResult, error) {
	return ProbeVisionWithLimit(ctx, client, model, ch, egress, 32)
}

// ProbeVisionWithLimit lets the desktop planner retry a truncated challenge
// without changing the marker or sending desktop content.
func ProbeVisionWithLimit(ctx context.Context, client OpenAICompat, model string, ch VisionChallenge, egress *EgressContext, limit int) (VisionProbeResult, error) {
	if model == "" {
		model = client.DefaultModel
	}
	res := VisionProbeResult{Model: model}
	if ch.Marker == "" || len(ch.PNG) == 0 {
		return res, errors.New("provider: empty vision challenge")
	}
	prompt := "Read the 6-character uppercase code shown in the image. Reply with only the 6 characters and nothing else."
	if strings.Contains(strings.ToUpper(prompt), strings.ToUpper(ch.Marker)) {
		return res, errors.New("provider: vision challenge marker leaked into prompt")
	}
	var effEgress EgressContext
	if egress != nil {
		effEgress = *egress
	}
	effEgress.Classes = append(append([]DataClass(nil), effEgress.Classes...), DataClassPixels)
	resp, err := client.CompleteStructured(ctx, StructuredRequest{
		Model: model,
		Messages: []MultimodalMessage{
			{
				Role: "user",
				Parts: []ContentPart{
					TextPart(prompt),
					PNGImagePart(ch.PNG, "high"),
				},
			},
		},
		MaxTokens: limit,
		Egress:    &effEgress,
	})
	if err != nil {
		res.Reason = "request_failed"
		return res, err
	}
	got := strings.ToUpper(strings.TrimSpace(resp.Content))
	// Accept exact match only; reject explanations or guessed text.
	if got == strings.ToUpper(ch.Marker) {
		res.Supported = true
		res.Matched = true
		return res, nil
	}
	res.Reason = "marker_mismatch"
	return res, nil
}

// RenderMarkerPNG renders an uppercase ASCII marker onto a high-contrast PNG.
func RenderMarkerPNG(marker string) ([]byte, error) {
	if marker == "" {
		return nil, errors.New("provider: empty marker")
	}
	const (
		scale  = 5
		charW  = 5
		charH  = 7
		gap    = 2
		padX   = 16
		padY   = 18
		height = padY*2 + charH*scale
	)
	width := padX*2 + len(marker)*(charW+gap)*scale - gap*scale
	if width < 80 {
		width = 80
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	bg := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	fg := color.RGBA{R: 15, G: 23, B: 42, A: 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	cursorX := padX
	for _, r := range strings.ToUpper(marker) {
		glyph, ok := font5x7[r]
		if !ok {
			return nil, fmt.Errorf("provider: unsupported marker rune %q", r)
		}
		for row, bits := range glyph {
			for col := 0; col < charW; col++ {
				if (bits & (1 << (charW - 1 - col))) == 0 {
					continue
				}
				for sy := 0; sy < scale; sy++ {
					for sx := 0; sx < scale; sx++ {
						img.SetRGBA(cursorX+col*scale+sx, padY+row*scale+sy, fg)
					}
				}
			}
		}
		cursorX += (charW + gap) * scale
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// font5x7 covers A-Z (minus O/I) and 2-9 (5-bit wide rows, 7 rows tall).
var font5x7 = map[rune][7]uint8{
	'A': {0b01110, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'B': {0b11110, 0b10001, 0b10001, 0b11110, 0b10001, 0b10001, 0b11110},
	'C': {0b01110, 0b10001, 0b10000, 0b10000, 0b10000, 0b10001, 0b01110},
	'D': {0b11100, 0b10010, 0b10001, 0b10001, 0b10001, 0b10010, 0b11100},
	'E': {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b11111},
	'F': {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b10000},
	'G': {0b01110, 0b10001, 0b10000, 0b10111, 0b10001, 0b10001, 0b01110},
	'H': {0b10001, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'J': {0b00111, 0b00010, 0b00010, 0b00010, 0b10010, 0b10010, 0b01100},
	'K': {0b10001, 0b10010, 0b10100, 0b11000, 0b10100, 0b10010, 0b10001},
	'L': {0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b11111},
	'M': {0b10001, 0b11011, 0b10101, 0b10101, 0b10001, 0b10001, 0b10001},
	'N': {0b10001, 0b11001, 0b10101, 0b10011, 0b10001, 0b10001, 0b10001},
	'P': {0b11110, 0b10001, 0b10001, 0b11110, 0b10000, 0b10000, 0b10000},
	'Q': {0b01110, 0b10001, 0b10001, 0b10001, 0b10101, 0b10010, 0b01101},
	'R': {0b11110, 0b10001, 0b10001, 0b11110, 0b10100, 0b10010, 0b10001},
	'S': {0b01111, 0b10000, 0b10000, 0b01110, 0b00001, 0b00001, 0b11110},
	'T': {0b11111, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100},
	'U': {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110},
	'V': {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01010, 0b00100},
	'W': {0b10001, 0b10001, 0b10001, 0b10101, 0b10101, 0b11011, 0b10001},
	'X': {0b10001, 0b10001, 0b01010, 0b00100, 0b01010, 0b10001, 0b10001},
	'Y': {0b10001, 0b10001, 0b01010, 0b00100, 0b00100, 0b00100, 0b00100},
	'Z': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b10000, 0b11111},
	'2': {0b01110, 0b10001, 0b00001, 0b00110, 0b01000, 0b10000, 0b11111},
	'3': {0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	'4': {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5': {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	'6': {0b01110, 0b10000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110},
	'7': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8': {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9': {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00010, 0b11100},
}
