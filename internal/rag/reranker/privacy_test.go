package reranker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/rag/retrieve"
)

func TestRerankKeepsPrivateTextWithTheConfiguredEndpoint(t *testing.T) {
	t.Parallel()
	var replayed atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { replayed.Store(true) }))
	t.Cleanup(elsewhere.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
		case "/error":
			http.Error(w, "private-marker", http.StatusUnauthorized)
		case "/invalid":
			_, _ = w.Write([]byte("private-marker"))
		case "/huge":
			_, _ = w.Write([]byte(`{"results":[]}` + strings.Repeat(" ", 5<<20)))
		}
	}))
	t.Cleanup(server.Close)
	items := []retrieve.RetrievedItem{{ID: "a", Text: "private-marker"}, {ID: "b", Text: "second"}}
	for _, path := range []string{"/redirect", "/error", "/invalid", "/huge"} {
		client := NewClient(config.RerankingConfig{BaseURL: server.URL, Path: path, APIHeader: "X-Api-Key", APIKey: "private-marker"})
		out, err := client.Rerank(t.Context(), "private-marker", items)
		require.Error(t, err, path)
		require.NotContains(t, err.Error(), "private-marker", path)
		require.Equal(t, items, out, "the caller keeps its own order")
	}
	require.False(t, replayed.Load(), "the request followed a redirect")
}
