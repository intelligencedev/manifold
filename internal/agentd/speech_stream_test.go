package agentd

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// A local speech service that knows one voice and announces its own rate.
func voiceService(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["voice"] != "alloy" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"provider-detail: unknown voice"}}`))
			return
		}
		w.Header().Set("X-Sample-Rate", "22050")
		_, _ = w.Write([]byte{1, 0, 2, 0, 3, 0})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTTSUnknownVoiceIsReported(t *testing.T) {
	t.Parallel()
	srv := voiceService(t)
	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{BaseURL: srv.URL + "/v1", Voice: "alloy"}})
	a.httpClient = srv.Client()

	tests := []struct {
		name, body string
		code       int
		frames     []string
	}{
		{"configured voice", `{"text":"hello"}`, http.StatusOK, []string{"tts_chunk", "done"}},
		{"unknown request voice", `{"text":"hello","voice":"nope"}`, http.StatusBadGateway, nil},
	}
	for _, tc := range tests {
		rec := httptest.NewRecorder()
		a.ttsHandler()(rec, httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(tc.body)))
		require.Equal(t, tc.code, rec.Code, tc.name)
		assert.NotContains(t, rec.Body.String(), "provider-detail", "provider text must not reach the window")
		if tc.frames == nil {
			assert.Contains(t, rec.Body.String(), errSpeechProvider.Error())
			continue
		}
		frames := collectSSEFrames(t, rec.Body.String())
		var kinds []string
		for _, f := range frames {
			kinds = append(kinds, f["type"].(string))
			assert.Equal(t, float64(22050), f["rate"], tc.name)
		}
		assert.Equal(t, tc.frames, kinds)
	}
}

func TestTTSRejectsEmptyOrMalformedText(t *testing.T) {
	t.Parallel()
	a := ttsTestApp(&config.Config{})
	for _, body := range []string{``, `{}`, `{"text":"   "}`, `{"text":`, `[]`} {
		rec := httptest.NewRecorder()
		a.ttsHandler()(rec, httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(body)))
		assert.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
}

// Closing the window's request must stop the provider request too, and no
// terminal frame may follow.
func TestTTSCancellationStopsProvider(t *testing.T) {
	t.Parallel()
	providerStopped := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Sample-Rate", "24000")
		_, _ = w.Write([]byte{1, 0, 2, 0})
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(providerStopped)
	}))
	defer provider.Close()
	a := ttsTestApp(&config.Config{TTS: config.TTSConfig{BaseURL: provider.URL + "/v1"}})
	a.httpClient = provider.Client()
	window := httptest.NewServer(a.ttsHandler())
	defer window.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, window.URL, strings.NewReader(`{"text":"long reply"}`))
	require.NoError(t, err)
	res, err := window.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	require.NoError(t, err)
	assert.Contains(t, line, `"type":"tts_chunk"`)
	assert.Contains(t, line, `"seq":0`)

	cancel()
	select {
	case <-providerStopped:
	case <-t.Context().Done():
		t.Fatal("provider request outlived the canceled stream")
	}
}
