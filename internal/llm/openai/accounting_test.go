package openai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestTokenizeCountsNonTextOnceAfterFallback(t *testing.T) {
	t.Parallel()
	var probes atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/responses/input_tokens":
			probes.Add(1)
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"error":{"message":"unsupported"}}`)
		case "/tokenize":
			_, _ = io.WriteString(w, `{"tokens":[4,5]}`)
		default:
			w.WriteHeader(400)
		}
	}))
	defer s.Close()
	c := New(config.OpenAIConfig{APIKey: "test", BaseURL: s.URL + "/v1", Model: "tiny", API: "responses"}, s.Client())
	tok := NewResponsesTokenizer(c, "tiny", nil, 0)
	calls := []llm.ToolCall{{Name: "inspect", ID: "t", Args: json.RawMessage(`{"input":"quite long"}`)}}
	imgs := []llm.GeneratedImage{{Data: []byte("unknown-format")}}
	compaction := &llm.CompactionItem{EncryptedContent: "hidden"}
	msgs := []llm.Message{{Role: "system", Content: "rules", Compaction: compaction}, {Role: "user", Content: "ask", Images: imgs}, {Role: "assistant", ToolCalls: calls}, {Role: "tool", ToolID: "t", Content: "result"}}
	want := 2 + llm.EstimateToolCallTokens(calls) + llm.EstimateImageTokens(imgs) + compaction.EstimatedTokens()
	for range 3 {
		count, err := tok.CountMessagesTokens(t.Context(), msgs)
		require.NoError(t, err)
		require.Equal(t, want, count)
	}
	require.Equal(t, int32(1), probes.Load())
}

func TestTokenCountsStayWithEndpointAndModel(t *testing.T) {
	t.Parallel()
	var cache llm.TokenCache
	for i, model := range []string{"m", "m", "n"} {
		var calls atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"tokens": make([]int, i+1)})
		}))
		defer s.Close()
		tok := NewLocalTokenizer(&Client{baseURL: s.URL + "/v1", httpClient: s.Client()}, model, &cache)
		for range 2 {
			count, err := tok.CountTokens(t.Context(), "same text")
			require.NoError(t, err)
			require.Equal(t, i+1, count)
		}
		require.Equal(t, int32(1), calls.Load())
	}
}

func TestTokenizationErrorOmitsProviderBody(t *testing.T) {
	t.Parallel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":{"message":"sentinel-echo"}}`)
	}))
	defer s.Close()
	c := New(config.OpenAIConfig{APIKey: "test", BaseURL: s.URL + "/v1", Model: "tiny", API: "responses"}, s.Client())
	for _, tok := range []llm.Tokenizer{NewLocalTokenizer(c, "tiny", nil), NewResponsesTokenizer(c, "tiny", nil, 0)} {
		_, err := tok.CountTokens(t.Context(), "private")
		require.Error(t, err)
		require.NotContains(t, err.Error(), "sentinel-echo")
	}
}
