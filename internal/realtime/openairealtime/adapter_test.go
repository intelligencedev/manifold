package openairealtime

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"manifold/internal/realtime"
)

func TestOpenAIAndOpenRouterAdapters(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	for _, tc := range []struct {
		name        string
		flavor      ProviderFlavor
		modelsPath  string
		audioEvType string
	}{
		{"openai", FlavorOpenAI, "/v1/models", "response.output_audio.delta"},
		{"openrouter", FlavorOpenRouter, "/api/v1/models", "audio.delta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotUpdate := make(chan map[string]any, 1)
			gotCancel := make(chan struct{}, 1)
			gotToolOut := make(chan map[string]any, 1)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-secret" {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				if r.URL.Path == tc.modelsPath {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data":[]}`))
					return
				}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()

				for {
					var msg map[string]any
					if err := conn.ReadJSON(&msg); err != nil {
						return
					}
					switch msg["type"] {
					case "session.update":
						gotUpdate <- msg
					case "input_audio_buffer.append":
						_ = conn.WriteJSON(map[string]any{"type": tc.audioEvType, "delta": "AQID"})
						_ = conn.WriteJSON(map[string]any{"type": "response.output_audio_transcript.delta", "delta": "Hello"})
						_ = conn.WriteJSON(map[string]any{"type": "response.function_call_arguments.done", "call_id": "call-1", "name": "weather", "arguments": `{"city":"Austin"}`})
					case "response.cancel":
						close(gotCancel)
					case "conversation.item.create":
						item, _ := msg["item"].(map[string]any)
						if item["type"] == "function_call_output" {
							gotToolOut <- msg
						}
					}
				}
			}))
			defer srv.Close()

			var adapter *Adapter
			if tc.flavor == FlavorOpenRouter {
				adapter = NewOpenRouter(srv.Client())
			} else {
				adapter = NewOpenAI(srv.Client())
			}
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/realtime"
			cfg := realtime.SessionConfig{
				Adapter:       adapter.Descriptor().ID,
				Endpoint:      wsURL,
				Model:         adapter.Descriptor().DefaultModel,
				Voice:         "alloy",
				APIKey:        "test-secret",
				DuplexMode:    realtime.DuplexModeFull,
				UseTTS:        true,
				GenerateAudio: true,
				FCDuplex:      true,
				SystemPrompt:  "Be concise.",
			}

			probe, err := adapter.Probe(t.Context(), cfg)
			require.NoError(t, err)
			require.True(t, probe.OK)

			sess, err := adapter.Open(t.Context(), cfg)
			require.NoError(t, err)
			defer func() { _ = sess.Close(t.Context()) }()

			upd := <-gotUpdate
			require.Equal(t, "session.update", upd["type"])

			require.NoError(t, sess.Send(t.Context(), realtime.InputChunk{AudioB64: "AAAA"}))

			var gotAudio, gotText, gotTool bool
			deadline := time.After(2 * time.Second)
			for !(gotAudio && gotText && gotTool) {
				select {
				case ev := <-sess.Events():
					switch ev.Type {
					case realtime.EventAudioDelta:
						require.Equal(t, realtime.EncodingPCM16, ev.Encoding)
						gotAudio = true
					case realtime.EventTextDelta:
						require.Equal(t, "Hello", ev.Text)
						gotText = true
					case realtime.EventToolCall:
						require.Equal(t, "call-1", ev.CallID)
						require.Equal(t, "weather", ev.ToolName)
						gotTool = true
					}
				case <-deadline:
					t.Fatalf("timed out waiting for events")
				}
			}

			require.NoError(t, sess.SendToolResult(t.Context(), realtime.ToolOutput{CallID: "call-1", Name: "weather", Output: `{"temp":72}`}))
			outMsg := <-gotToolOut
			require.Equal(t, "conversation.item.create", outMsg["type"])

			require.NoError(t, sess.Interrupt(t.Context()))
			select {
			case <-gotCancel:
			case <-time.After(2 * time.Second):
				t.Fatal("expected response.cancel")
			}
		})
	}
}
