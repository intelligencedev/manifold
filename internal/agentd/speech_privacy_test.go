package agentd

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"manifold/internal/config"
	"manifold/internal/tools/tts"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpeechProviderBoundary(t *testing.T) {
	var redirected atomic.Bool
	var keyExposed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			keyExposed.Store(true)
		}
		if strings.HasPrefix(r.URL.Path, "/redirect/") {
			http.Redirect(w, r, "/elsewhere", 307)
			return
		}
		if r.URL.Path == "/elsewhere" {
			redirected.Store(true)
		}
		http.Error(w, "private-marker", 401)
	}))
	defer server.Close()
	cfg := &config.Config{}
	cfg.LLMClient.Provider = "openai"
	cfg.LLMClient.OpenAI.BaseURL = "https://example.invalid/v1"
	cfg.LLMClient.OpenAI.APIKey = "private-credential"
	a := ttsTestApp(cfg)
	for _, suffix := range []string{"", "/redirect"} {
		cfg.TTS.BaseURL = server.URL + suffix
		cfg.STT.BaseURL = server.URL + suffix
		for _, speech := range []bool{false, true} {
			rr := httptest.NewRecorder()
			if speech {
				a.ttsHandler()(rr, httptest.NewRequest("POST", "/tts", strings.NewReader(`{"text":"private-text"}`)))
			} else {
				req := httptest.NewRequest("POST", "/stt", strings.NewReader("private-audio"))
				req.Header.Set("Content-Type", "audio/wav")
				a.sttHandler()(rr, req)
			}
			require.GreaterOrEqual(t, rr.Code, 400)
			require.NotContains(t, rr.Body.String(), "private-marker")
			require.False(t, keyExposed.Load())
			require.False(t, redirected.Load())
		}
	}
	for _, target := range []string{"https://example.invalid:9443/v1", "https://example.invalid/unrelated", "http://example.invalid/v1", "https://bob@example.invalid/v1"} {
		cfg.TTS.BaseURL = target
		backend, problem := a.ttsEndpoint(t.Context(), systemUserID, cfg.TTS)
		require.Empty(t, backend.apiKey)
		require.NotEmpty(t, problem)
	}
}

type speechTransport func(*http.Request) (*http.Response, error)

func (f speechTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSpeechStreamFailureIsTerminal(t *testing.T) {
	for _, length := range []int{0, 1, 8} {
		cfg := &config.Config{}
		cfg.TTS.BaseURL = "http://localhost:8000"
		a := ttsTestApp(cfg)
		a.httpClient = &http.Client{Transport: speechTransport(func(*http.Request) (*http.Response, error) {
			reader := io.Reader(bytes.NewReader(make([]byte, length)))
			if length == 8 {
				reader = io.MultiReader(reader, brokenAudio{})
			}
			return &http.Response{Body: io.NopCloser(reader), StatusCode: 200, Header: http.Header{"X-Sample-Rate": {"24000"}}}, nil
		})}
		rr := httptest.NewRecorder()
		a.ttsHandler()(rr, httptest.NewRequest("POST", "/tts", strings.NewReader(`{"text":"hello"}`)))
		require.Contains(t, rr.Body.String(), `"type":"error"`)
		require.NotContains(t, rr.Body.String(), `"type":"done"`)
	}
}

type brokenAudio struct{}

func (brokenAudio) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestSpeechPCMFrameBoundaries(t *testing.T) {
	for _, scenario := range []string{"cancel", "split", "disconnect"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			body := io.MultiReader(strings.NewReader("A"), strings.NewReader("BC"), strings.NewReader("D"))
			var events []string
			var pcm []byte
			stream := speechFrames{write: func(value any) error {
				frame := value.(map[string]any)
				events = append(events, frame["type"].(string))
				require.Equal(t, 24000, frame["rate"])
				if data, ok := frame["b64"].(string); ok {
					b, err := base64.StdEncoding.DecodeString(data)
					require.NoError(t, err)
					require.Zero(t, len(b)%2)
					pcm = append(pcm, b...)
				}
				if scenario == "cancel" {
					cancel()
				}
				if scenario == "disconnect" {
					return io.ErrClosedPipe
				}
				return nil
			}}
			err := tts.ReadPCM(ctx, body, 24000, stream.chunk)
			stream.finish(ctx, err)
			if scenario == "split" {
				require.Equal(t, []string{"tts_chunk", "tts_chunk", "done"}, events)
				require.Equal(t, "ABCD", string(pcm))
			} else {
				require.Equal(t, []string{"tts_chunk"}, events)
			}
		})
	}
}

func TestTranscriptionNamedCredential(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer transcription-key" {
			w.WriteHeader(401)
			return
		}
		calls.Add(1)
		w.Write([]byte(`{"text":"test"}`))
	}))
	defer srv.Close()
	a := ttsTestApp(&config.Config{STT: config.STTConfig{BaseURL: srv.URL, APIKeySecret: "stt"}})
	a.namedSecretsStore = newTestSecretsStore(t, "stt", "transcription-key")
	for _, status := range []int{200, 503} {
		req := httptest.NewRequest("POST", "/stt", strings.NewReader("private-audio"))
		req.Header.Set("Content-Type", "audio/wav")
		rr := httptest.NewRecorder()
		a.sttHandler()(rr, req)
		require.Equal(t, status, rr.Code)
		a.cfg.STT.APIKeySecret = "missing"
	}
	require.Equal(t, int32(1), calls.Load())
}
