package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestScreenshotFallbackAndEngineOverflow(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/responses" {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"error":{"message":"unsupported"}}`)
			return
		}
		attempt := attempts.Add(1)
		w.WriteHeader(400)
		if attempt == 2 {
			_, _ = io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"prompt too large"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"message":"request exceeds the context window: prompt (252026 tokens) leaves no room to answer in the context (250000)","code":"context_length_exceeded","type":"invalid_request_error","param":"input"}`)
	}))
	defer server.Close()
	client := New(config.OpenAIConfig{APIKey: "test", BaseURL: server.URL + "/v1", Model: "model", API: "responses"}, server.Client())
	msgs := []llm.Message{{Role: "user", Content: "describe", Images: []llm.GeneratedImage{{Data: []byte("unrecognized format"), MIMEType: "image/png"}}}}
	count, err := NewResponsesTokenizer(client, "model", nil, 0).CountMessagesTokens(t.Context(), msgs)
	require.NoError(t, err)
	require.GreaterOrEqual(t, count, 4096)
	_, err = client.Chat(llm.WithOverflowRecovery(t.Context()), msgs, nil, "model")
	require.True(t, llm.IsContextOverflow(err), "%v", err)
	require.Equal(t, int32(1), attempts.Load())
	_, err = client.Chat(llm.WithOverflowRecovery(t.Context()), msgs, nil, "model")
	require.True(t, llm.IsContextOverflow(err), "%v", err)
	require.Equal(t, int32(2), attempts.Load())
}
