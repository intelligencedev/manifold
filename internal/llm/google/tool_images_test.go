package google

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/llm"
)

func TestScreenshotRequestFormat(t *testing.T) {
	for _, tc := range []struct{ model, parts string }{
		{"gemini-3-pro", `[{"functionResponse":{"name":"web_screenshot","id":"shot","response":{"ok":true},"parts":[{"inlineData":{"mimeType":"image/png","data":"AQID"}}]}}]`},
		{"gemini-2.5-flash", `[{"functionResponse":{"name":"web_screenshot","id":"shot","response":{"ok":true}}},{"inlineData":{"mimeType":"image/png","data":"AQID"}}]`},
	} {
		t.Run(tc.model, func(t *testing.T) {
			var body struct {
				Contents []struct{ Parts json.RawMessage }
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`))
			}))
			defer srv.Close()
			client, err := New(config.GoogleConfig{Model: tc.model, APIKey: "test", BaseURL: srv.URL}, srv.Client())
			require.NoError(t, err)
			_, err = client.Chat(t.Context(), []llm.Message{{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "shot", Name: "web_screenshot"}}}, {Role: "tool", ToolID: "shot", Content: `{"ok":true}`, Images: []llm.GeneratedImage{{MIMEType: "image/png", Data: []byte{1, 2, 3}}}}}, nil, "")
			require.NoError(t, err)
			require.Len(t, body.Contents, 2)
			require.JSONEq(t, tc.parts, string(body.Contents[1].Parts))
		})
	}
}
