package desktop

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktoptest"
	"manifold/internal/llm"
	openaillm "manifold/internal/llm/openai"
)

type recorder struct{ text string }

func (r *recorder) OnDelta(content string)     { r.text += content }
func (r *recorder) OnToolCall(llm.ToolCall)    {}
func (r *recorder) OnImage(llm.GeneratedImage) {}
func (r *recorder) OnVideo(llm.GeneratedVideo) {}
func (r *recorder) OnThoughtSummary(string)    {}
func (r *recorder) OnThoughtSignature(string)  {}

// TestProviderServesTheProductClient keeps the script in step with the client
// that the app really uses.
func TestProviderServesTheProductClient(t *testing.T) {
	p := newProvider(step{Text: "first"}, step{Text: "second"}, step{Status: http.StatusBadRequest})
	t.Cleanup(p.Close)
	client := openaillm.New(config.OpenAIConfig{
		APIKey: "unused", BaseURL: p.endpoint(), Model: desktoptest.Model, API: "completions",
	}, p.Client())
	messages := []llm.Message{{Role: "user", Content: "hello"}}

	reply, err := client.Chat(t.Context(), messages, nil, "")
	require.NoError(t, err)
	assert.Equal(t, "first", reply.Content)
	var streamed recorder
	require.NoError(t, client.ChatStream(t.Context(), messages, nil, "", &streamed))
	assert.Equal(t, "second", streamed.text)
	_, err = client.Chat(t.Context(), messages, nil, "")
	require.ErrorContains(t, err, "scripted failure")
	reply, err = client.Chat(t.Context(), messages, nil, "")
	require.NoError(t, err)
	assert.Equal(t, scriptedReply, reply.Content)
	assert.Equal(t, 4, p.served())

	models, err := p.Client().Get(p.endpoint() + "/models")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, models.StatusCode)
	require.NoError(t, models.Body.Close())
}
