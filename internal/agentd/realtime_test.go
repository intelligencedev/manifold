package agentd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/realtime"
	"manifold/internal/tools"
)

type realtimeTestTool struct {
	name string
}

func (t realtimeTestTool) Name() string { return t.name }
func (t realtimeTestTool) JSONSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t realtimeTestTool) Call(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{"result": "sunny"}, nil
}

func newRealtimeTestApp(t *testing.T, client *http.Client) (*app, *http.ServeMux) {
	t.Helper()
	ds := newTestDesktopSettings(t)
	cfg := &config.Config{}
	chatStore := newPromptHandlerChatStore()
	reg := tools.NewRegistry()
	reg.Register(realtimeTestTool{name: "get_weather"})
	reg.Register(realtimeTestTool{name: "run_cli"})

	if client == nil {
		client = http.DefaultClient
	}
	a := &app{
		cfg:              cfg,
		desktopSettings:  ds,
		singleUser:       true,
		httpClient:       client,
		chatStore:        chatStore,
		baseToolRegistry: reg,
	}
	t.Cleanup(a.closeRealtime)
	return a, newRouter(a)
}

func newTestDesktopSettings(t *testing.T) *desktopSettings {
	t.Helper()
	dir := t.TempDir()
	d := &desktopSettings{
		dir:   dir,
		write: writeSettingsFile,
		current: settingsDocument{
			Version:     1,
			Revision:    1,
			BeforeSetup: true,
			LogLevel:    "info",
		},
	}
	require.NoError(t, d.save(settingsName, d.current))
	return d
}

func desktopAuthedHandler(token string, mux *http.ServeMux) http.Handler {
	return desktopauth.Middleware(token, mux)
}

func TestRealtimeSettingsPersistenceValidationAndAuth(t *testing.T) {
	t.Parallel()

	const token = "desktop-secret-token"
	a, mux := newRealtimeTestApp(t, nil)
	handler := desktopAuthedHandler(token, mux)

	// Unauthenticated request rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/settings/realtime", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Cross-site request rejected even with token.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/realtime", nil)
	req.Header.Set(desktopauth.HeaderName, token)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// Valid GET returns default cascaded mode and all 4 adapters.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/realtime", nil)
	req.Header.Set(desktopauth.HeaderName, token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var got realtimeSettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, uint64(1), got.Revision)
	require.Equal(t, "cascaded", got.Config.Mode)
	require.Len(t, got.Adapters, 4)

	// Save a valid llama.cpp-omni profile.
	putBody := `{
		"revision": 1,
		"config": {
			"mode": "native",
			"activeProfileId": "minicpm-local",
			"profiles": [{
				"id": "minicpm-local",
				"name": "MiniCPM-o 5.5",
				"adapter": "llamacpp_omni",
				"endpoint": "ws://192.168.1.10:19095/backend",
				"duplexMode": "full_duplex",
				"inputMode": "audio",
				"useTts": true,
				"generateAudio": true,
				"fcDuplex": true,
				"systemPrompt": "Short spoken English replies.",
				"inputSampleRate": 16000,
				"outputSampleRate": 24000,
				"chunkMs": 1000,
				"initTimeoutSeconds": 120,
				"nonSpokenBudgetsWhileListening": [8],
				"nonSpokenBudgetsWhileSpeaking": [8],
				"toolAllowList": ["get_weather"]
			}]
		}
	}`
	req = httptest.NewRequest(http.MethodPut, "/api/settings/realtime", strings.NewReader(putBody))
	req.Header.Set(desktopauth.HeaderName, token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var saved realtimeSettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Equal(t, uint64(2), saved.Revision)
	require.Equal(t, "native", saved.Config.Mode)
	require.Len(t, saved.Config.Profiles, 1)

	// Stale revision with a different change returns 409.
	staleBody := strings.Replace(putBody, "MiniCPM-o 5.5", "Stale Name", 1)
	req = httptest.NewRequest(http.MethodPut, "/api/settings/realtime", strings.NewReader(staleBody))
	req.Header.Set(desktopauth.HeaderName, token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)

	// Secret-like key inside extraParams is rejected.
	badSecretBody := `{
		"revision": 2,
		"config": {
			"mode": "native",
			"activeProfileId": "p1",
			"profiles": [{
				"id": "p1",
				"name": "Bad",
				"adapter": "llamacpp_omni",
				"endpoint": "ws://127.0.0.1:19095/backend",
				"extraParams": {"api_key": "sk-secret"}
			}]
		}
	}`
	req = httptest.NewRequest(http.MethodPut, "/api/settings/realtime", strings.NewReader(badSecretBody))
	req.Header.Set(desktopauth.HeaderName, token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Restoring settings.json into a fresh Config populates cfg.Realtime.
	restored := &config.Config{}
	require.NoError(t, a.desktopSettings.restore(restored))
	require.Equal(t, "native", restored.Realtime.Mode)
	require.Len(t, restored.Realtime.Profiles, 1)
	require.Equal(t, "ws://192.168.1.10:19095/backend", restored.Realtime.Profiles[0].Endpoint)
}

func TestRealtimeSessionEndToEndSSETranscriptAndTools(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gotToolOutput := make(chan map[string]any, 1)

	omni := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			_ = conn.WriteJSON(map[string]any{"type": "session.created"})

			for {
				var msg map[string]any
				if err := conn.ReadJSON(&msg); err != nil {
					return
				}
				switch msg["type"] {
				case "input.append":
					_ = conn.WriteJSON(map[string]any{
						"type":        "response.spoken.delta",
						"audio":       "AAAA",
						"sample_rate": 24000,
						"steps": []map[string]any{
							{"kind": "text", "text": "It is sunny."},
						},
					})
					_ = conn.WriteJSON(map[string]any{
						"type":         "response.tool_call.done",
						"tool_call_id": "tc-1",
						"call": map[string]any{
							"name":      "get_weather",
							"arguments": json.RawMessage(`{}`),
						},
					})
				case "input.tool_result":
					gotToolOutput <- msg
				case "session.close":
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer omni.Close()

	const token = "desktop-secret-token"
	a, mux := newRealtimeTestApp(t, omni.Client())
	wsURL := "ws" + strings.TrimPrefix(omni.URL, "http") + "/backend"

	_, err := a.chatStore.EnsureSession(t.Context(), nil, "chat-rt-1", "Realtime test")
	require.NoError(t, err)

	cfg := config.RealtimeConfig{
		Mode:            "native",
		ActiveProfileID: "minicpm",
		Profiles: []config.RealtimeProfile{{
			ID:                 "minicpm",
			Name:               "MiniCPM-o",
			Adapter:            realtime.AdapterLlamaCPPOmni,
			Endpoint:           wsURL,
			DuplexMode:         realtime.DuplexModeFull,
			InputMode:          realtime.InputModeAudio,
			UseTTS:             true,
			GenerateAudio:      true,
			FCDuplex:           true,
			InitTimeoutSeconds: 10,
			ToolAllowList:      []string{"get_weather"},
		}},
	}
	a.realtimeOverride.Store(&cfg)

	srv := httptest.NewServer(desktopAuthedHandler(token, mux))
	defer srv.Close()

	doReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			require.NoError(t, err)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, rdr)
		require.NoError(t, err)
		req.Header.Set(desktopauth.HeaderName, token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		require.NoError(t, err)
		return resp
	}

	// Probe endpoint works.
	probeResp := doReq(http.MethodPost, "/api/realtime/test", map[string]any{"profileId": "minicpm"})
	defer func() { _ = probeResp.Body.Close() }()
	require.Equal(t, http.StatusOK, probeResp.StatusCode)
	var probe realtime.ProbeResult
	require.NoError(t, json.NewDecoder(probeResp.Body).Decode(&probe))
	require.True(t, probe.OK)
	require.Equal(t, "comni", probe.Engine)

	// Start session.
	startResp := doReq(http.MethodPost, "/api/realtime/sessions", map[string]any{
		"chatSessionId": "chat-rt-1",
		"profileId":     "minicpm",
	})
	defer func() { _ = startResp.Body.Close() }()
	require.Equal(t, http.StatusCreated, startResp.StatusCode)
	var info realtime.ManagedSessionInfo
	require.NoError(t, json.NewDecoder(startResp.Body).Decode(&info))
	require.NotEmpty(t, info.SessionID)

	// Second concurrent session returns 409.
	dupResp := doReq(http.MethodPost, "/api/realtime/sessions", map[string]any{
		"chatSessionId": "chat-rt-1",
		"profileId":     "minicpm",
	})
	_ = dupResp.Body.Close()
	require.Equal(t, http.StatusConflict, dupResp.StatusCode)

	// Connect SSE events stream.
	sseReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/realtime/sessions/"+info.SessionID+"/events", nil)
	require.NoError(t, err)
	sseReq.Header.Set(desktopauth.HeaderName, token)
	sseResp, err := srv.Client().Do(sseReq)
	require.NoError(t, err)
	defer func() { _ = sseResp.Body.Close() }()
	require.Equal(t, http.StatusOK, sseResp.StatusCode)

	eventsCh := make(chan realtime.Event, 32)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev realtime.Event
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
				eventsCh <- ev
			}
		}
		close(eventsCh)
	}()

	// Wait for ready event.
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-eventsCh:
			if ev.Type == realtime.EventSessionState && ev.State == realtime.StateReady {
				goto ready
			}
		case <-deadline:
			t.Fatal("timed out waiting for ready state over SSE")
		}
	}
ready:

	// Send an audio chunk.
	inResp := doReq(http.MethodPost, "/api/realtime/sessions/"+info.SessionID+"/input", map[string]any{
		"inputId": "mic-0",
		"audio":   "BBBB",
	})
	_ = inResp.Body.Close()
	require.Equal(t, http.StatusAccepted, inResp.StatusCode)

	// Expect audio.delta, text.delta, and tool.result.
	var gotAudio, gotText, gotToolRes bool
	deadline = time.After(3 * time.Second)
	for !(gotAudio && gotText && gotToolRes) {
		select {
		case ev := <-eventsCh:
			switch ev.Type {
			case realtime.EventAudioDelta:
				gotAudio = true
			case realtime.EventTextDelta:
				require.Equal(t, "It is sunny.", ev.Text)
				gotText = true
			case realtime.EventToolResult:
				require.False(t, ev.IsError)
				require.Contains(t, ev.ToolOutput, "sunny")
				gotToolRes = true
			}
		case <-deadline:
			t.Fatalf("missing SSE events: audio=%v text=%v toolResult=%v", gotAudio, gotText, gotToolRes)
		}
	}

	// Upstream received input.tool_result.
	select {
	case out := <-gotToolOutput:
		require.Equal(t, "input.tool_result", out["type"])
		require.Equal(t, "tc-1", out["tool_call_id"])
		require.Equal(t, "get_weather", out["name"])
	case <-time.After(2 * time.Second):
		t.Fatal("expected upstream input.tool_result message")
	}

	// Close session and verify transcript persisted into chatStore.
	delResp := doReq(http.MethodDelete, "/api/realtime/sessions/"+info.SessionID, nil)
	_ = delResp.Body.Close()
	require.Equal(t, http.StatusOK, delResp.StatusCode)

	msgs, err := a.chatStore.ListMessages(t.Context(), nil, "chat-rt-1", 10)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "assistant", msgs[0].Role)
	require.Equal(t, "It is sunny.", msgs[0].Content)
}

func TestRealtimeToolPolicyAndToolSearch(t *testing.T) {
	t.Parallel()

	a, _ := newRealtimeTestApp(t, nil)

	// 1. "none" exposes zero tools.
	noneReg := a.buildRealtimeToolRegistry(config.RealtimeProfile{
		FCDuplex:   true,
		ToolPolicy: "none",
		ToolSearch: true,
	})
	require.Nil(t, noneReg)

	// 2. "any" without toolSearch exposes all registered tools directly.
	anyReg := a.buildRealtimeToolRegistry(config.RealtimeProfile{
		FCDuplex:   true,
		ToolPolicy: "any",
		ToolSearch: false,
	})
	require.NotNil(t, anyReg)
	anyNames := tools.SchemaNames(anyReg)
	require.ElementsMatch(t, []string{"get_weather", "run_cli"}, anyNames)

	// 3. "allow-list" without toolSearch exposes only selected tools.
	allowReg := a.buildRealtimeToolRegistry(config.RealtimeProfile{
		FCDuplex:      true,
		ToolPolicy:    "allow-list",
		ToolSearch:    false,
		ToolAllowList: []string{"get_weather"},
	})
	require.NotNil(t, allowReg)
	require.ElementsMatch(t, []string{"get_weather"}, tools.SchemaNames(allowReg))
	deniedPayload, err := allowReg.Dispatch(t.Context(), "run_cli", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.Contains(t, string(deniedPayload), "error")

	// 4. "allow-list" with toolSearch exposes selected tools + tool_search and allows promoting others.
	searchReg := a.buildRealtimeToolRegistry(config.RealtimeProfile{
		FCDuplex:      true,
		ToolPolicy:    "allow-list",
		ToolSearch:    true,
		ToolAllowList: []string{"get_weather"},
	})
	require.NotNil(t, searchReg)
	require.ElementsMatch(t, []string{"get_weather", "tool_search"}, tools.SchemaNames(searchReg))
	_, err = searchReg.Dispatch(t.Context(), "tool_search", json.RawMessage(`{"names":["run_cli"]}`))
	require.NoError(t, err)
	require.Contains(t, tools.SchemaNames(searchReg), "run_cli")
}

func TestCapRealtimeToolOutput(t *testing.T) {
	t.Parallel()

	small := []byte(`{"ok":true}`)
	got, truncated := capRealtimeToolOutput(small, 64)
	require.False(t, truncated)
	require.Equal(t, `{"ok":true}`, got)

	// Place a 3-byte UTF-8 rune ("€") across the truncation boundary.
	oversized := []byte(strings.Repeat("a", 15) + "€" + strings.Repeat("b", 40))
	got, truncated = capRealtimeToolOutput(oversized, 16)
	require.True(t, truncated)
	require.True(t, utf8.ValidString(got))

	var envelope struct {
		Truncated     bool   `json:"truncated"`
		OriginalBytes int    `json:"original_bytes"`
		Content       string `json:"content"`
	}
	require.NoError(t, json.Unmarshal([]byte(got), &envelope))
	require.True(t, envelope.Truncated)
	require.Equal(t, len(oversized), envelope.OriginalBytes)
	require.Equal(t, strings.Repeat("a", 15), envelope.Content)
}
