package llm

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

// EstimateImageTokens budgets one token per 16x16 patch, plus framing.
// Processors resize and tile differently. This is a local budgeting estimate,
// never a replacement for a provider's measured usage.
func EstimateImageTokens(images []GeneratedImage) int {
	total := 0
	for _, img := range images {
		if len(img.Data) == 0 {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(img.Data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			total += 4096
			continue
		}
		cols := (min(cfg.Width, 65536) + 15) / 16
		rows := (min(cfg.Height, 65536) + 15) / 16
		total += 32 + cols*rows
	}
	return total
}

type overflowRecoveryKey struct{}

// WithOverflowRecovery delegates retries to a caller that can summarize history.
func WithOverflowRecovery(ctx context.Context) context.Context {
	return context.WithValue(ctx, overflowRecoveryKey{}, true)
}
func HasOverflowRecovery(ctx context.Context) bool {
	return ctx.Value(overflowRecoveryKey{}) == true
}

func IsContextOverflow(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "context_length_exceeded") ||
		strings.Contains(s, "context length exceeded") ||
		strings.Contains(s, "request exceeds the context window") ||
		strings.Contains(s, "input is too long") ||
		strings.Contains(s, "maximum context length")
}
