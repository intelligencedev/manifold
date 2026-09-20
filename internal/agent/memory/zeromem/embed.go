package zeromem

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// maxEmbeddingChunkBytes keeps each remote embedding request comfortably
// below common 8K-token context limits, even for text with an unfavorable
// byte-to-token ratio. Chunks are submitted separately because some embedding
// servers apply the context limit to the whole input batch.
const maxEmbeddingChunkBytes = 6 * 1024

// Embedder produces dense vectors for indexing and query anchoring. These
// representations support seeding and scoring only; they never generate or
// rewrite memory content, so the pipeline stays token-free.
type Embedder interface {
	// ID is the cache namespace; changing it invalidates stored vectors.
	ID() string
	Dim() int
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

func cosine(a, b []float32) float32 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var sum float32
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}

func l2Normalize(v []float32) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm <= 0 {
		return
	}
	inv := float32(1 / math.Sqrt(norm))
	for i := range v {
		v[i] *= inv
	}
}

func embedTurnText(ctx context.Context, embedder Embedder, text string) ([]float32, error) {
	chunks := splitEmbeddingText(text, maxEmbeddingChunkBytes)
	var combined []float32
	for _, chunk := range chunks {
		vectors, err := embedder.Embed(ctx, []string{chunk})
		if err != nil {
			return nil, err
		}
		if len(vectors) != 1 || len(vectors[0]) == 0 {
			return nil, fmt.Errorf("zeromem: embedding returned %d vectors for one text chunk", len(vectors))
		}
		if combined == nil {
			combined = make([]float32, len(vectors[0]))
		} else if len(combined) != len(vectors[0]) {
			return nil, fmt.Errorf("zeromem: embedding dimension changed from %d to %d", len(combined), len(vectors[0]))
		}
		for i, value := range vectors[0] {
			combined[i] += value
		}
	}
	if len(combined) == 0 {
		return nil, fmt.Errorf("zeromem: embedding text is empty")
	}
	l2Normalize(combined)
	return combined, nil
}

func splitEmbeddingText(text string, maxBytes int) []string {
	remaining := strings.TrimSpace(text)
	if remaining == "" || maxBytes <= 0 {
		return nil
	}
	chunks := make([]string, 0, 1+len(remaining)/maxBytes)
	for len(remaining) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(remaining[cut]) {
			cut--
		}
		if cut == 0 {
			cut = maxBytes
		}
		if boundary := strings.LastIndexAny(remaining[:cut], " \t\r\n"); boundary >= cut/2 {
			cut = boundary + 1
		}
		chunk := strings.TrimSpace(remaining[:cut])
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		remaining = strings.TrimSpace(remaining[cut:])
	}
	if remaining != "" {
		chunks = append(chunks, remaining)
	}
	return chunks
}

// HashEmbedder is a deterministic signed feature-hashing embedder over tokens
// and character trigrams. It is the offline fallback and test embedder; real
// deployments use the configured embedding service.
type HashEmbedder struct {
	Dimension int
}

// NewHashEmbedder returns a hash embedder with the default 256 dimensions.
func NewHashEmbedder() *HashEmbedder {
	return &HashEmbedder{Dimension: 256}
}

func (h *HashEmbedder) ID() string {
	return fmt.Sprintf("hash-v1-%d", h.dim())
}

func (h *HashEmbedder) Dim() int { return h.dim() }

func (h *HashEmbedder) dim() int {
	if h.Dimension > 0 {
		return h.Dimension
	}
	return 256
}

func (h *HashEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		v := make([]float32, h.dim())
		for _, tok := range tokenize(text) {
			w := float32(1.0)
			if isStopword(tok) {
				w = 0.2
			}
			h.bump(v, tok, w)
			padded := []rune("^" + tok + "$")
			for j := 0; j+3 <= len(padded); j++ {
				h.bump(v, string(padded[j:j+3]), 0.4*w)
			}
		}
		l2Normalize(v)
		out[i] = v
	}
	return out, nil
}

func (h *HashEmbedder) bump(v []float32, feature string, weight float32) {
	hash := fnv1a(feature)
	idx := int(hash % uint64(len(v)))
	sign := float32(1)
	if (hash>>32)&1 == 1 {
		sign = -1
	}
	v[idx] += sign * weight
}

func fnv1a(s string) uint64 {
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 0x100000001b3
	}
	return h
}
