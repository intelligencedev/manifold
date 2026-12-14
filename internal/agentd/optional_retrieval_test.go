package agentd

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestRetrievalStartupStaysOffline(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "private-marker", 503)
	}))
	defer srv.Close()
	for _, enabled := range []bool{true, false} {
		cfg := &config.Config{}
		cfg.LLMClient.Provider = "openai"
		cfg.LLMClient.OpenAI.APIKey = "primary-marker"
		cfg.Embedding = config.EmbeddingConfig{Enabled: enabled, BaseURL: srv.URL, Model: "model", Path: "/embed"}
		cfg.Reranking = config.RerankingConfig{Enabled: enabled, BaseURL: srv.URL, Model: "model", Path: "/rerank"}
		_, err := buildRAGOptions(t.Context(), cfg, srv.Client(), nil)
		require.NoError(t, err)
		require.Zero(t, requests.Load())
		if !enabled {
			a := &app{cfg: cfg}
			require.Nil(t, a.newBeliefDistiller().(belief.SimpleDistiller).Embed)
			require.Nil(t, a.newDecisionDistiller().(decision.SimpleDistiller).Embed)
			_, err := newZeroMemEmbedder(cfg.Embedding).Embed(t.Context(), []string{"private-memory"})
			require.NoError(t, err)
			require.Zero(t, requests.Load())
		}
	}
}

func TestNormalizeExtremeVectors(t *testing.T) {
	t.Parallel()
	for _, x := range []float32{math.SmallestNonzeroFloat32, math.MaxFloat32} {
		v := []float32{x, -x}
		normalizeVec(v)
		require.InDeltaSlice(t, []float32{0.70710678, -0.70710678}, v, 1e-6)
	}
}

func TestZeroMemProviderDimensions(t *testing.T) {
	t.Parallel()
	var changed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		if changed.Load() {
			fmt.Fprint(w, `{"data":[{"embedding":[1,1,1]}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"embedding":[3,4]}]}`)
	}))
	defer srv.Close()
	cfg := config.EmbeddingConfig{Enabled: true, BaseURL: srv.URL, Path: "/v1/embeddings", Model: "test"}
	embedder := newZeroMemEmbedder(cfg)
	require.Zero(t, embedder.Dim())
	vectors, err := embedder.Embed(t.Context(), []string{"a"})
	require.NoError(t, err)
	require.Len(t, vectors, 1)
	require.InDeltaSlice(t, []float32{0.6, 0.8}, vectors[0], 1e-6)
	require.Equal(t, 2, embedder.Dim())
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = embedder.Embed(canceled, []string{"b"})
	require.ErrorIs(t, err, context.Canceled)
	changed.Store(true)
	got, err := embedder.Embed(t.Context(), []string{"c"})
	require.Error(t, err)
	require.Nil(t, got)
	require.Equal(t, 2, embedder.Dim())
}
