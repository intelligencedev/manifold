package llamacppomni

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"manifold/internal/realtime"
)

func TestAdapterProbeAndSessionLifecycle(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gotInit := make(chan map[string]any, 1)
	gotAppend := make(chan map[string]any, 1)
	gotToolResult := make(chan map[string]any, 1)
	gotClose := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"engine":"comni","status":"ok"}`))
		case "/backend":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()

			var initMsg map[string]any
			if err := conn.ReadJSON(&initMsg); err != nil {
				return
			}
			gotInit <- initMsg
			_ = conn.WriteJSON(map[string]any{"type": "session.created"})

			for {
				var msg map[string]any
				if err := conn.ReadJSON(&msg); err != nil {
					return
				}
				switch msg["type"] {
				case "input.append":
					gotAppend <- msg
					_ = conn.WriteJSON(map[string]any{
						"type":        "response.spoken.delta",
						"audio":       "AAAA",
						"sample_rate": 24000,
						"steps": []map[string]any{
							{"kind": "text", "text": "Hi there."},
						},
					})
					_ = conn.WriteJSON(map[string]any{
						"type":         "response.tool_call.done",
						"tool_call_id": "tc-1",
						"call": map[string]any{
							"name":      "lookup",
							"arguments": json.RawMessage(`{"q":"test"}`),
						},
					})
					_ = conn.WriteJSON(map[string]any{
						"type":   "response.spoken.end",
						"reason": "turn_eos",
					})
				case "input.tool_result":
					gotToolResult <- msg
				case "session.close":
					close(gotClose)
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/backend"
	adapter := New(srv.Client())

	cfg := realtime.SessionConfig{
		Adapter:                        realtime.AdapterLlamaCPPOmni,
		Endpoint:                       wsURL,
		DuplexMode:                     realtime.DuplexModeFull,
		InputMode:                      realtime.InputModeAudio,
		UseTTS:                         true,
		GenerateAudio:                  true,
		FCDuplex:                       true,
		SystemPrompt:                   "Short answers only.",
		NonSpokenBudgetsWhileListening: []int{8},
		NonSpokenBudgetsWhileSpeaking:  []int{4},
		InitTimeout:                    5 * time.Second,
		Tools: []realtime.ToolDefinition{{
			Name:        "lookup",
			Description: "Look up data",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		}},
		ExtraParams: map[string]any{
			"tools": "must-not-leak-to-top-level",
		},
	}

	probe, err := adapter.Probe(t.Context(), cfg)
	require.NoError(t, err)
	require.True(t, probe.OK)
	require.Equal(t, "comni", probe.Engine)

	sess, err := adapter.Open(t.Context(), cfg)
	require.NoError(t, err)

	initMsg := <-gotInit
	require.Equal(t, "session.init", initMsg["type"])
	payload := initMsg["payload"].(map[string]any)
	require.Equal(t, "full_duplex", payload["mode"])
	require.Equal(t, true, payload["fc_duplex"])
	require.NotContains(t, payload, "tools", "legacy top-level payload.tools must not be sent")
	systemObj := payload["system"].(map[string]any)
	systemTools, ok := systemObj["tools"].([]any)
	require.True(t, ok, "tools must be nested under payload.system.tools")
	require.Len(t, systemTools, 1)

	require.NoError(t, sess.Send(t.Context(), realtime.InputChunk{
		InputID:   "mic-0",
		AudioB64:  "BBBB",
		ImageB64:  "CCCC",
		ImageMIME: "image/jpeg",
	}))
	appendMsg := <-gotAppend
	require.Equal(t, "input.append", appendMsg["type"])
	inputObj := appendMsg["input"].(map[string]any)
	require.Equal(t, "mic-0", inputObj["input_id"])
	require.Equal(t, "BBBB", inputObj["audio"])
	require.Equal(t, "CCCC", inputObj["image"])

	var gotAudio, gotText, gotTool bool
	deadline := time.After(2 * time.Second)
	for !(gotAudio && gotText && gotTool) {
		select {
		case ev := <-sess.Events():
			switch ev.Type {
			case realtime.EventAudioDelta:
				require.Equal(t, realtime.EncodingF32LE, ev.Encoding)
				require.Equal(t, 24000, ev.SampleRate)
				gotAudio = true
			case realtime.EventTextDelta:
				require.Equal(t, "Hi there.", ev.Text)
				gotText = true
			case realtime.EventToolCall:
				require.Equal(t, "tc-1", ev.CallID)
				require.Equal(t, "lookup", ev.ToolName)
				gotTool = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for events: audio=%v text=%v tool=%v", gotAudio, gotText, gotTool)
		}
	}

	require.NoError(t, sess.SendToolResult(t.Context(), realtime.ToolOutput{
		CallID: "tc-1",
		Name:   "lookup",
		Output: `{"answer":"42"}`,
	}))
	trMsg := <-gotToolResult
	require.Equal(t, "input.tool_result", trMsg["type"])
	require.Equal(t, "tc-1", trMsg["tool_call_id"])
	require.Equal(t, "lookup", trMsg["name"])
	require.Equal(t, `{"answer":"42"}`, trMsg["content"])

	require.NoError(t, sess.Close(t.Context()))
	select {
	case <-gotClose:
	case <-time.After(2 * time.Second):
		t.Fatal("expected session.close message before disconnect")
	}
}

func TestBuildInitMessageWireMappingsAndDiagnosticError(t *testing.T) {
	t.Parallel()

	msg := buildInitMessage(realtime.SessionConfig{
		DuplexMode: realtime.DuplexModeHalf,
		InputMode:  realtime.InputModeAudioVideo,
		FCDuplex:   true,
		Tools: []realtime.ToolDefinition{
			{Name: "get_time", Description: "Current time"},
		},
	})
	payload := msg["payload"].(map[string]any)
	require.Equal(t, "turn_based", payload["mode"])
	require.Equal(t, "omni", payload["input_mode"])
	require.NotContains(t, payload, "tools")
	systemObj := payload["system"].(map[string]any)
	toolsSlice, ok := systemObj["tools"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, toolsSlice, 1)

	// Verify Open surfaces diagnostic.message when server rejects session.init.
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var initMsg map[string]any
		_ = conn.ReadJSON(&initMsg)
		_ = conn.WriteJSON(map[string]any{
			"type":   "session.closed",
			"reason": "invalid_init",
			"diagnostic": map[string]any{
				"message": "FC session.init rejects legacy field: tools",
			},
		})
	}))
	defer srv.Close()

	adapter := New(srv.Client())
	_, err := adapter.Open(t.Context(), realtime.SessionConfig{
		Adapter:     realtime.AdapterLlamaCPPOmni,
		Endpoint:    "ws" + strings.TrimPrefix(srv.URL, "http") + "/backend",
		InitTimeout: 5 * time.Second,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid_init")
	require.Contains(t, err.Error(), "FC session.init rejects legacy field: tools")
}

func TestSessionWriteTimeoutConfigAndContextCancel(t *testing.T) {
	t.Parallel()

	require.GreaterOrEqual(t, defaultWriteTimeout, 60*time.Second,
		"llama.cpp-omni write timeout must accommodate multi-second tool prefill pauses")

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var initMsg map[string]any
		if err := conn.ReadJSON(&initMsg); err != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{"type": "session.created"})
		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg["type"] == "session.close" {
				return
			}
		}
	}))
	defer srv.Close()

	adapter := New(srv.Client())
	sess, err := adapter.Open(t.Context(), realtime.SessionConfig{
		Adapter:     realtime.AdapterLlamaCPPOmni,
		Endpoint:    "ws" + strings.TrimPrefix(srv.URL, "http") + "/backend",
		InitTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	defer func() { _ = sess.Close(t.Context()) }()

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, sess.Send(canceledCtx, realtime.InputChunk{InputID: "mic-0", AudioB64: "AAAA"}), context.Canceled)
	require.ErrorIs(t, sess.SendToolResult(canceledCtx, realtime.ToolOutput{CallID: "tc-1", Name: "search", Output: "{}"}), context.Canceled)
}

func TestLiveLlamaCPPOmniSmoke(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("MANIFOLD_LIVE_OMNI_URL"))
	if endpoint == "" {
		t.Skip("set MANIFOLD_LIVE_OMNI_URL to run live llama.cpp-omni smoke test")
	}

	adapter := New(nil)
	cfg := realtime.SessionConfig{
		Adapter:                        realtime.AdapterLlamaCPPOmni,
		Endpoint:                       endpoint,
		DuplexMode:                     realtime.DuplexModeFull,
		InputMode:                      realtime.InputModeAudio,
		UseTTS:                         true,
		GenerateAudio:                  true,
		FCDuplex:                       true,
		SystemPrompt:                   realtime.DefaultSystemPrompt,
		NonSpokenBudgetsWhileListening: []int{8},
		NonSpokenBudgetsWhileSpeaking:  []int{8},
		InitTimeout:                    90 * time.Second,
		Tools: []realtime.ToolDefinition{{
			Name:        "tool_search",
			Description: "Search available tools",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}},
		}},
	}

	probe, err := adapter.Probe(t.Context(), cfg)
	require.NoError(t, err)
	require.True(t, probe.OK)
	t.Logf("probe ok: engine=%s latency=%dms detail=%s", probe.Engine, probe.LatencyMs, probe.Detail)

	start := time.Now()
	sess, err := adapter.Open(t.Context(), cfg)
	require.NoError(t, err)
	t.Logf("session.created received in %s", time.Since(start).Round(time.Millisecond))

	silence := make([]byte, 16000*4)
	require.NoError(t, sess.Send(t.Context(), realtime.InputChunk{
		InputID:  "mic-0",
		AudioB64: base64.StdEncoding.EncodeToString(silence),
	}))

	select {
	case ev, ok := <-sess.Events():
		if ok {
			t.Logf("received event: type=%s state=%s reason=%q textLen=%d audioLen=%d", ev.Type, ev.State, ev.Reason, len(ev.Text), len(ev.AudioB64))
			require.NotEqual(t, realtime.EventError, ev.Type)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Log("stream healthy after 1.5s with no errors")
	}

	require.NoError(t, sess.Close(t.Context()))
}
