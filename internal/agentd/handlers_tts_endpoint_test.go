package agentd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func ttsTestApp(cfg *config.Config) *app {
	return &app{cfg: cfg, httpClient: http.DefaultClient}
}

// A loopback tts.baseURL is a local sidecar: used verbatim, no credential, and
// its own announced sample rate.
func TestTTSEndpoint_PrefersConfiguredSidecar(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "http://127.0.0.1:8080/v1"}}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.APIKey = "provider-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, problem)
	require.Equal(t, "http://127.0.0.1:8080/v1", backend.baseURL)
	require.Empty(t, backend.apiKey, "a local sidecar must not receive provider credentials")
	require.False(t, backend.hosted)
}

// A compose service name is a sidecar too; it cannot resolve on the internet,
// so treating it as hosted would refuse a working deployment.
func TestTTSEndpoint_TreatsContainerHostnameAsSidecar(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "http://supertonic:8892/v1"}}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.APIKey = "provider-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, problem)
	require.Equal(t, "http://supertonic:8892/v1", backend.baseURL)
	require.Empty(t, backend.apiKey)
	require.False(t, backend.hosted)
}

// The reported failure: tts.baseURL pointed at OpenRouter and the proxy sent no
// Authorization at all, so OpenRouter answered 401 "No cookie auth credentials
// found". The orchestrator already holds a key for that same host.
func TestTTSEndpoint_BorrowsProviderKeyForSameHostedHost(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "https://openrouter.ai/api/v1"}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "test-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, problem)
	require.Equal(t, "https://openrouter.ai/api/v1", backend.baseURL)
	require.Equal(t, "test-key", backend.apiKey)
	require.True(t, backend.hosted)
}

// An explicit tts.apiKey wins over the orchestrator's, and is what makes a
// hosted backend on a different host than the chat provider usable.
func TestTTSEndpoint_PrefersConfiguredKey(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "tts-key",
	}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "chat-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, problem)
	require.Equal(t, "tts-key", backend.apiKey)
	require.True(t, backend.hosted)
}

// The chat provider's key is not valid at an unrelated host and must not be
// sent there. Refusing beats an anonymous request the user sees as an opaque
// 502 carrying someone else's 401.
func TestTTSEndpoint_RefusesUncredentialedHostedBackend(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: "https://api.openai.com/v1"}}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "chat-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, backend.baseURL)
	require.Contains(t, problem, "tts.apiKey")
}

// With no tts block, borrow the orchestrator's provider so speech works without
// hand-written YAML that no settings screen exposes.
func TestTTSEndpoint_FallsBackToConfiguredProvider(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openrouter"
	cfg.LLMClient.OpenAI.BaseURL = "https://openrouter.ai/api/v1"
	cfg.LLMClient.OpenAI.APIKey = "test-key"
	a := ttsTestApp(cfg)
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, problem)
	require.Equal(t, "https://openrouter.ai/api/v1", backend.baseURL)
	require.Equal(t, "test-key", backend.apiKey, "a hosted provider rejects unauthenticated speech requests")
	require.True(t, backend.hosted)
}

// orchestratorSpecialist supplies a built-in base URL even when nothing is
// configured. Falling back on that would send a fresh install's speech requests
// to api.openai.com, so an absent credential must disable the fallback.
func TestTTSEndpoint_DoesNotBorrowUnconfiguredProvider(t *testing.T) {
	t.Parallel()

	a := ttsTestApp(&config.Config{})
	req := httptest.NewRequest(http.MethodPost, "/tts", nil)

	backend, problem := a.ttsEndpoint(req)

	require.Empty(t, backend.baseURL, "must not reach a provider the operator never configured")
	require.Contains(t, problem, "tts not configured")
}

// The proxy path never sent Authorization, so it could only have worked against
// an unauthenticated endpoint.
func TestTTSHandler_SendsProviderCredential(t *testing.T) {
	t.Parallel()

	var gotAuth, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("X-Sample-Rate", "24000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.BaseURL = upstream.URL + "/v1"
	cfg.LLMClient.OpenAI.APIKey = "secret-key"
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`)).
		WithContext(context.Background())
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "Bearer secret-key", gotAuth)
	require.Equal(t, "/v1/audio/speech", gotPath)
	require.Contains(t, rec.Body.String(), "tts_chunk")
}

// Providers send no X-Sample-Rate for response_format "pcm". Reporting 0 makes
// the client assume the sidecar's 44.1 kHz and play provider audio too fast.
func TestTTSHandler_DefaultsProviderSampleRate(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.BaseURL = upstream.URL + "/v1"
	cfg.LLMClient.OpenAI.APIKey = "secret-key"
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"rate":24000`)
}

// End to end over the configured-baseURL path, which used to send no
// Authorization header at all.
func TestTTSHandler_CredentialsConfiguredHostedBaseURL(t *testing.T) {
	t.Parallel()

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x00\x01\x02\x03"))
	}))
	defer upstream.Close()

	// httptest listens on loopback, which ttsEndpoint reads as a sidecar, so
	// the credential has to come from an explicit tts.apiKey here.
	cfg := &config.Config{TTS: config.TTSConfig{BaseURL: upstream.URL + "/v1", APIKey: "tts-key"}}
	a := ttsTestApp(cfg)

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "Bearer tts-key", gotAuth)
}
