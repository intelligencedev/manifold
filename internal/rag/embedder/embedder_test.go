package embedder

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestClientSendsOneTextPerRequest(t *testing.T) {
	t.Parallel()
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string
			Input []string
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "m" || len(body.Input) != 1 || body.Input[0] == "bad" {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		sent = append(sent, body.Input[0])
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": []float32{float32(len(body.Input[0])), 1}}}})
	}))
	t.Cleanup(server.Close)
	client := NewClient(config.EmbeddingConfig{BaseURL: server.URL, Model: "m"})
	require.Equal(t, "m", client.Name())

	vectors, err := client.EmbedBatch(t.Context(), []string{"a", "bbb"})
	require.NoError(t, err)
	require.Equal(t, [][]float32{{1, 1}, {3, 1}}, vectors)
	require.Equal(t, []string{"a", "bbb"}, sent)
	empty, err := client.EmbedBatch(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, empty)
	partial, err := client.EmbedBatch(t.Context(), []string{"a", "bad"})
	require.Error(t, err)
	require.Nil(t, partial, "a failed batch has no usable vectors")
}

func TestDeterministicEmbedderIsStableAndNormalized(t *testing.T) {
	t.Parallel()
	first, err := NewDeterministic(0, true, 1).EmbedBatch(t.Context(), []string{"lighthouse", "harbour"})
	require.NoError(t, err)
	again, err := NewDeterministic(64, true, 1).EmbedBatch(t.Context(), []string{"lighthouse"})
	require.NoError(t, err)
	require.Equal(t, first[0], again[0])
	require.NotEqual(t, first[0], first[1])
	var norm float64
	for _, v := range first[0] {
		norm += float64(v * v)
	}
	require.InDelta(t, 1, math.Sqrt(norm), 1e-5)
}
