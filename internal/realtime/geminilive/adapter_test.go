package geminilive

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"manifold/internal/realtime"
)

func TestGeminiLiveAdapterLifecycle(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gotSetup := make(chan map[string]any, 1)
	gotToolResp := make(chan map[string]any, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gem-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1beta/models/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"models/gemini-2.5-flash-native-audio-preview-12-2025"}`))
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		var setup map[string]any
		if err := conn.ReadJSON(&setup); err != nil {
			return
		}
		gotSetup <- setup
		_ = conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}})

		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if _, ok := msg["realtimeInput"]; ok {
				_ = conn.WriteJSON(map[string]any{
					"serverContent": map[string]any{
						"outputTranscription": map[string]any{"text": "Good evening"},
						"modelTurn": map[string]any{
							"parts": []map[string]any{
								{"inlineData": map[string]any{"mimeType": "audio/pcm;rate=24000", "data": "AQID"}},
							},
						},
						"turnComplete": true,
					},
				})
				_ = conn.WriteJSON(map[string]any{
					"toolCall": map[string]any{
						"functionCalls": []map[string]any{
							{"id": "fc-1", "name": "clock", "args": json.RawMessage(`{}`)},
						},
					},
				})
			}
			if _, ok := msg["toolResponse"]; ok {
				gotToolResp <- msg
			}
		}
	}))
	defer srv.Close()

	adapter := New(srv.Client())
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/bidi"
	cfg := realtime.SessionConfig{
		Adapter:       realtime.AdapterGeminiLive,
		Endpoint:      wsURL,
		Model:         "gemini-2.5-flash-native-audio-preview-12-2025",
		Voice:         "Puck",
		APIKey:        "gem-key",
		UseTTS:        true,
		GenerateAudio: true,
		FCDuplex:      true,
		SystemPrompt:  "Keep replies short.",
	}

	probe, err := adapter.Probe(t.Context(), cfg)
	require.NoError(t, err)
	require.True(t, probe.OK)
	require.Equal(t, "gemini-live", probe.Engine)

	sess, err := adapter.Open(t.Context(), cfg)
	require.NoError(t, err)
	defer func() { _ = sess.Close(t.Context()) }()

	setup := <-gotSetup
	require.NotNil(t, setup["setup"])

	require.NoError(t, sess.Send(t.Context(), realtime.InputChunk{AudioB64: "AAAA", ImageB64: "BBBB", ImageMIME: "image/jpeg"}))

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
				require.Equal(t, "Good evening", ev.Text)
				gotText = true
			case realtime.EventToolCall:
				require.Equal(t, "fc-1", ev.CallID)
				require.Equal(t, "clock", ev.ToolName)
				gotTool = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for gemini events")
		}
	}

	require.NoError(t, sess.SendToolResult(t.Context(), realtime.ToolOutput{CallID: "fc-1", Name: "clock", Output: `"20:00"`}))
	resp := <-gotToolResp
	require.NotNil(t, resp["toolResponse"])
}
