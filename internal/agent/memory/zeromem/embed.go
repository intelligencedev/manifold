package zeromem

import (
	"context"
	"fmt"
	"math"
)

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
