package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestCompleteStructuredOmniTurnBasedVisionAndJSONExtraction(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gotInit := make(chan map[string]any, 1)
	gotAppend := make(chan map[string]any, 1)
	gotClose := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend" {
			http.NotFound(w, r)
			return
		}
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
		_ = conn.WriteJSON(map[string]any{"type": "session.created", "session_id": "s1"})

		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			switch msg["type"] {
			case "input.append":
				gotAppend <- msg
				_ = conn.WriteJSON(map[string]any{
					"type": "response.done",
					"text": "<think>\nchecking screen\n</think>\n```json\n{\"action\":\"click\",\"element_token\":\"1:4\",\"thought\":\"click search\"}\n```",
					"metrics": map[string]any{
						"n_tokens": 27,
					},
				})
			case "session.close":
				close(gotClose)
				return
			}
		}
	}))
	defer srv.Close()

	pngBytes, err := RenderMarkerPNG("AB34CD")
	require.NoError(t, err)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/backend"
	client := OpenAICompat{BaseURL: wsURL, DefaultModel: "minicpm-o"}
	resp, err := client.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{
			{Role: "system", Text: "You are a desktop agent."},
			{Role: "user", Parts: []ContentPart{
				TextPart("Click Search"),
				PNGImagePart(pngBytes, "high"),
			}},
		},
		MaxTokens: 512,
		ResponseFormat: &ResponseFormat{
			Type: "json_schema",
			JSONSchema: &JSONSchemaFormat{
				Name:   "desktop_action",
				Strict: true,
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":        map[string]any{"type": "string", "enum": []string{"click", "done"}},
						"element_token": map[string]any{"type": "string"},
						"thought":       map[string]any{"type": "string"},
					},
				},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 27, resp.Usage.OutputTokens)
	require.JSONEq(t, `{"action":"click","element_token":"1:4","thought":"click search"}`, resp.Content)

	initMsg := <-gotInit
	require.Equal(t, "session.init", initMsg["type"])
	payload := initMsg["payload"].(map[string]any)
	require.Equal(t, "turn_based", payload["mode"])
	require.Equal(t, false, payload["fc_duplex"])
	require.Equal(t, false, payload["use_tts"])
	require.Equal(t, false, payload["generate_audio"])

	appendMsg := <-gotAppend
	inputObj := appendMsg["input"].(map[string]any)
	require.Equal(t, false, inputObj["streaming"])
	msgs := inputObj["messages"].([]any)
	require.Len(t, msgs, 2)
	sysMsg := msgs[0].(map[string]any)
	require.Contains(t, sysMsg["content"].(string), "OUTPUT FORMAT REQUIREMENT")
	require.Contains(t, sysMsg["content"].(string), "click, done")

	userMsg := msgs[1].(map[string]any)
	parts := userMsg["content"].([]any)
	require.Len(t, parts, 2)
	imgPart := parts[1].(map[string]any)
	imgURL := imgPart["image_url"].(map[string]any)["url"].(string)
	require.True(t, strings.HasPrefix(imgURL, "data:image/jpeg;base64,"), "PNG screenshots should be transcoded to JPEG for llama.cpp-omni")

	select {
	case <-gotClose:
	case <-time.After(2 * time.Second):
		t.Fatal("expected session.close on omni turn completion")
	}
}

func TestCompleteStructuredOmniEnforcesEgressGrant(t *testing.T) {
	t.Parallel()

	client := OpenAICompat{BaseURL: "ws://192.168.1.99:19095/backend", DefaultModel: "minicpm-o"}
	_, err := client.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{{Role: "user", Text: "hello"}},
	})
	require.ErrorIs(t, err, ErrEgressDenied, "non-loopback ws:// endpoint without grant must be denied")
}

func TestLiveOmniVisionDesktopBenchmark(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("MANIFOLD_LIVE_OMNI_URL"))
	if endpoint == "" {
		t.Skip("set MANIFOLD_LIVE_OMNI_URL to run live omni vision benchmark")
	}

	pngBytes, err := RenderMarkerPNG("K4M7X2")
	require.NoError(t, err)
	ch := VisionChallenge{Marker: "K4M7X2", PNG: pngBytes}

	grant := &EgressGrant{
		Endpoint:  endpoint,
		Model:     "minicpm-o",
		SessionID: "bench-session",
		ExpiresAt: time.Now().Add(2 * time.Minute),
		AllowedClasses: map[DataClass]bool{
			DataClassAXText:   true,
			DataClassPixels:   true,
			DataClassLiterals: true,
		},
	}
	client := OpenAICompat{BaseURL: endpoint, DefaultModel: "minicpm-o"}

	// 1. Vision marker probe (proves real pixel understanding).
	probeStart := time.Now()
	probeRaw, err := client.CompleteStructured(t.Context(), StructuredRequest{
		Model: "minicpm-o",
		Messages: []MultimodalMessage{{
			Role: "user",
			Parts: []ContentPart{
				TextPart("Read the 6-character uppercase code shown in the image. Reply with only the 6 characters and nothing else."),
				PNGImagePart(ch.PNG, "high"),
			},
		}},
		MaxTokens: 64,
		Egress: &EgressContext{
			Grant:     grant,
			SessionID: "bench-session",
			Classes:   []DataClass{DataClassAXText, DataClassPixels},
		},
	})
	probeElapsed := time.Since(probeStart)
	require.NoError(t, err)
	t.Logf("vision probe: expected=%q got=%q out_tokens=%d elapsed=%s", ch.Marker, probeRaw.Content, probeRaw.Usage.OutputTokens, probeElapsed.Round(time.Millisecond))
	require.Contains(t, strings.ToUpper(probeRaw.Content), ch.Marker)

	// 2. Structured desktop action JSON step timing (matching the actual image).
	stepStart := time.Now()
	resp, err := client.CompleteStructured(t.Context(), StructuredRequest{
		Model: "minicpm-o",
		Messages: []MultimodalMessage{
			{Role: "system", Text: "You are a macOS desktop agent. Inspect the screenshot and return the required JSON action object."},
			{Role: "user", Parts: []ContentPart{
				TextPart("Step 1/45 | Goal: Read the 6-character uppercase code shown in this screenshot and return action=\"done\" with that exact code in summary."),
				PNGImagePart(ch.PNG, "high"),
			}},
		},
		MaxTokens: 256,
		Egress: &EgressContext{
			Grant:     grant,
			SessionID: "bench-session",
			Classes:   []DataClass{DataClassAXText, DataClassPixels, DataClassLiterals},
		},
		ResponseFormat: &ResponseFormat{
			Type: "json_schema",
			JSONSchema: &JSONSchemaFormat{
				Name:   "desktop_action",
				Strict: true,
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"thought":       map[string]any{"type": "string"},
						"action":        map[string]any{"type": "string", "enum": []string{"click", "done", "blocked"}},
						"element_token": map[string]any{"type": "string"},
						"irreversible":  map[string]any{"type": "boolean"},
						"summary":       map[string]any{"type": "string"},
					},
				},
			},
		},
	})
	stepElapsed := time.Since(stepStart)
	require.NoError(t, err)
	t.Logf("desktop step: elapsed=%s out_tokens=%d json=%s", stepElapsed.Round(time.Millisecond), resp.Usage.OutputTokens, resp.Content)

	var parsed struct {
		Action  string `json:"action"`
		Thought string `json:"thought"`
		Summary string `json:"summary"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &parsed))
	require.Contains(t, []string{"click", "done", "blocked"}, parsed.Action)
	require.Contains(t, strings.ToUpper(parsed.Summary+" "+parsed.Thought), ch.Marker)
}
