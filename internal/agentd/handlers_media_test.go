package agentd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"
	anthropicllm "manifold/internal/llm/anthropic"
	googlellm "manifold/internal/llm/google"
	openaillm "manifold/internal/llm/openai"
)

func TestReadVisionJSONRequestAcceptsBase64Images(t *testing.T) {
	t.Parallel()

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	body, err := json.Marshal(visionJSONRequest{
		Prompt:    "describe this",
		SessionID: " 4a1a1c14-5f31-4ea8-a55f-f39f8cdb420a ",
		Images: []visionJSONImage{{
			Name:     "sample.png",
			MimeType: "image/png",
			Data:     base64.StdEncoding.EncodeToString(png),
		}},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/agent/vision", bytes.NewReader(body))
	recorder := httptest.NewRecorder()

	prompt, sessionID, images, ok := readVisionJSONRequest(recorder, req)
	if !ok {
		t.Fatalf("request rejected with %d: %s", recorder.Code, recorder.Body.String())
	}
	if prompt != "describe this" {
		t.Fatalf("prompt = %q", prompt)
	}
	if sessionID != "4a1a1c14-5f31-4ea8-a55f-f39f8cdb420a" {
		t.Fatalf("session ID = %q", sessionID)
	}
	if len(images) != 1 || images[0].mime != "image/png" || images[0].b64 != base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("unexpected images: %#v", images)
	}
}

func TestReadVisionJSONRequestRejectsBadImageEncoding(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodPost, "/agent/vision", bytes.NewBufferString(`{
		"prompt":"describe this",
		"images":[{"name":"sample.png","mime_type":"image/png","data":"not-base64!"}]
	}`))
	recorder := httptest.NewRecorder()

	_, _, _, ok := readVisionJSONRequest(recorder, req)
	if ok {
		t.Fatal("malformed image encoding was accepted")
	}
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestVisionClientSelectionSupportsCompaction(t *testing.T) {
	t.Parallel()

	googleClient, err := googlellm.New(config.GoogleConfig{BaseURL: "http://127.0.0.1:1", APIKey: "test", Model: "gemini-1.5-flash"}, nil)
	if err != nil {
		t.Fatalf("build google client: %v", err)
	}

	tests := []struct {
		name string
		sel  visionClientSelection
		want bool
	}{
		{
			name: "openai supports compaction",
			sel:  visionClientSelection{OpenAI: openaillm.New(config.OpenAIConfig{APIKey: "test", BaseURL: "https://api.openai.com/v1", Model: "gpt-5.4", API: "responses"}, nil)},
			want: true,
		},
		{
			name: "local openai-compatible endpoint does not support compaction",
			sel:  visionClientSelection{OpenAI: openaillm.New(config.OpenAIConfig{APIKey: "test", BaseURL: "http://127.0.0.1:1", Model: "gpt-5.4", API: "responses"}, nil)},
			want: false,
		},
		{
			name: "anthropic does not support compaction",
			sel:  visionClientSelection{Anthropic: anthropicllm.New(config.AnthropicConfig{APIKey: "test", BaseURL: "http://127.0.0.1:1", Model: "claude-3-7-sonnet"}, nil)},
			want: false,
		},
		{
			name: "google does not support compaction",
			sel:  visionClientSelection{Google: googleClient},
			want: false,
		},
		{
			name: "empty selection does not support compaction",
			sel:  visionClientSelection{},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := llm.ProviderSupportsCompaction(tc.sel.provider()); got != tc.want {
				t.Fatalf("ProviderSupportsCompaction(provider()) = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDesktopDoesNotSimulateVisionWhenKeyMissing(t *testing.T) {
	t.Parallel()
	a := app{cfg: &config.Config{}, singleUser: true}
	var req visionRequest
	req.Client.Provider = "openai"
	if a.isMockVisionRequest(req) {
		t.Fatal("simulated vision response on desktop")
	}
}

func TestFormatVisionErrorSanitizesAndBounds(t *testing.T) {
	t.Parallel()

	err := errors.New(`POST "https://api.openai.com/v1/responses": 400 Bad Request with Bearer secret.tok.123 and sk-proj-1234567890abcdef`)
	got := formatVisionError(err)
	if strings.Contains(got, "secret.tok.123") || strings.Contains(got, "sk-proj-1234567890abcdef") {
		t.Fatalf("formatVisionError leaked credential: %q", got)
	}
	if !strings.Contains(got, "400 Bad Request") {
		t.Fatalf("formatVisionError dropped upstream detail: %q", got)
	}

	huge := formatVisionError(errors.New(strings.Repeat("x", 800)))
	if len([]rune(huge)) > 500 {
		t.Fatalf("formatVisionError length = %d, want <= 500", len([]rune(huge)))
	}
}
