package agentd

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"

	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/embedding"
)

// zeroMemClientEmbedder adapts the configured embedding service to the
// zeromem.Embedder seam, normalizing vectors for cosine scoring.
type zeroMemClientEmbedder struct {
	cfg config.EmbeddingConfig

	mu  sync.Mutex
	dim int
}

func newZeroMemEmbedder(cfg config.EmbeddingConfig) zeromem.Embedder {
	if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return zeromem.NewHashEmbedder()
	}
	return &zeroMemClientEmbedder{cfg: cfg}
}

func (c *zeroMemClientEmbedder) ID() string {
	// The endpoint is part of the cache namespace because two servers can use
	// the same model name with different dimensions or preprocessing.
	return "svc-" + strings.TrimSpace(c.cfg.BaseURL) + "-" + strings.TrimSpace(c.cfg.Model)
}

func (c *zeroMemClientEmbedder) Dim() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dim
}

func (c *zeroMemClientEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, err := embedding.EmbedText(ctx, c.cfg, texts)
	if err != nil {
		return nil, err
	}
	for _, v := range vecs {
		normalizeVec(v)
	}
	if len(vecs) > 0 {
		c.mu.Lock()
		if c.dim == 0 {
			c.dim = len(vecs[0])
		}
		dim := c.dim
		c.mu.Unlock()
		if len(vecs[0]) != dim {
			return nil, fmt.Errorf("embedding dimension changed from %d to %d", dim, len(vecs[0]))
		}
	}
	return vecs, nil
}

func normalizeVec(v []float32) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm <= 0 {
		return
	}
	inv := 1 / math.Sqrt(norm)
	for i := range v {
		v[i] = float32(float64(v[i]) * inv)
	}
}
