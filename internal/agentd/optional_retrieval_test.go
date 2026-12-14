package agentd

import (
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
