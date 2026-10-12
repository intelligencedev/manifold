package agentd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"manifold/internal/config"
)

func TestDecisionURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		endpoint, protocol string
		valid              bool
	}{
		{"http://127.0.0.1:8899/v1/systemone", "systemone", true},
		{"http://[::1]:8899/v1/systemone", "systemone", true},
		{"https://api.openai.com/v1/decisions", "openai", true},
		{"https://gateway.example/api/v1/decisions", "openai", true},
		{"http://example.com/v1/decisions", "openai", false},
		{"https://key@api.openai.com/v1/decisions", "openai", false},
		{"https://api.openai.com/v1/decisions?key=secret", "openai", false},
		{"https://api.openai.com/v1/decisions#x", "openai", false},
		{"http://169.254.169.254/v1/systemone", "systemone", false},
		{"http://localhost:8899/admin", "systemone", false},
		{"http://localhost:8899/v1/systemone", "unknown", false},
		{"file:///v1/decisions", "openai", false},
	} {
		t.Run(tc.endpoint+tc.protocol, func(t *testing.T) {
			_, err := decisionURL(tc.endpoint, tc.protocol)
			require.Equal(t, tc.valid, err == nil)
		})
	}
}

func TestDecisionRun(t *testing.T) {
	t.Parallel()
	for _, status := range []int{200, 401, 429, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			payload := json.RawMessage(`{"model":"d3-mini","state":"example","questions":{"route":{"type":"choice","criteria":{"a":null,"b":null}}}}`)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/v1/systemone", r.URL.Path)
				require.Equal(t, http.MethodPost, r.Method)
				require.Empty(t, r.Header.Get("Authorization"))
				require.Empty(t, r.Header.Get("Cookie"))
				body, _ := io.ReadAll(r.Body)
				require.JSONEq(t, string(payload), string(body))
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"answers":{"route":{"type":"choice","choice":"a","probabilities":{"a":0.9,"b":0.1}}}}`))
			}))
			defer upstream.Close()
			a := &app{cfg: &config.Config{}, httpClient: upstream.Client()}
			body, _ := json.Marshal(decisionRunRequest{Protocol: "systemone", Endpoint: upstream.URL + "/v1/systemone", Payload: payload})
			r := httptest.NewRequest(http.MethodPost, "/api/decisions/run", bytes.NewReader(body))
			r.Header.Set("Cookie", "session=private")
			w := httptest.NewRecorder()
			a.decisionRunHandler()(w, r)
			require.Equal(t, 200, w.Code, w.Body.String())
			var result struct {
				Status    int             `json:"status"`
				ElapsedMs float64         `json:"elapsedMs"`
				Body      json.RawMessage `json:"body"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, status, result.Status)
			require.GreaterOrEqual(t, result.ElapsedMs, 0.0)
			require.Contains(t, string(result.Body), `"choice":"a"`)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		})
	}
}

func TestDecisionRunSecretAndRedirect(t *testing.T) {
	t.Parallel()
	redirected := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			redirected = true
			return
		}
		require.Equal(t, "Bearer test-private-key", r.Header.Get("Authorization"))
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	a := &app{cfg: &config.Config{}, httpClient: upstream.Client(), namedSecretsStore: newTestSecretsStore(t, "decision-key", "test-private-key")}
	body, _ := json.Marshal(decisionRunRequest{Protocol: "openai", Endpoint: upstream.URL + "/v1/decisions", APIKeySecret: "decision-key", Payload: json.RawMessage(`{"model":"test","input":"data","questions":[]}`)})
	w := httptest.NewRecorder()
	a.decisionRunHandler()(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", bytes.NewReader(body)))
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"status":307`)
	require.False(t, redirected)
	require.NotContains(t, w.Body.String(), "test-private-key")
}

func TestDecisionRunRejectsInvalidAndUnauthorized(t *testing.T) {
	t.Parallel()
	a := &app{cfg: &config.Config{}}
	for _, body := range []string{`{`, `{}`, `{"protocol":"openai","endpoint":"https://api.openai.com/v1/decisions","payload":[]}`, `{"protocol":"openai","endpoint":"https://api.openai.com/v1/decisions","payload":{"model":""}}`, `{} {}`} {
		w := httptest.NewRecorder()
		a.decisionRunHandler()(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", strings.NewReader(body)))
		require.Equal(t, 400, w.Code)
	}
	w := httptest.NewRecorder()
	a.decisionRunHandler()(w, httptest.NewRequest(http.MethodGet, "/api/decisions/run", nil))
	require.Equal(t, 405, w.Code)
	a.cfg.Auth.Enabled = true
	for _, handler := range []http.HandlerFunc{a.decisionRunHandler(), a.decisionDefaultsHandler()} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", strings.NewReader(`{}`)))
		require.Equal(t, 401, w.Code)
	}
}

func TestDecisionDefaults(t *testing.T) {
	t.Parallel()
	a := &app{cfg: &config.Config{}}
	w := httptest.NewRecorder()
	a.decisionDefaultsHandler()(w, httptest.NewRequest(http.MethodGet, "/api/decisions/defaults", nil))
	var defaults []decisionEndpoint
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &defaults))
	require.Len(t, defaults, 2)
	for _, preset := range defaults {
		_, err := decisionURL(preset.Endpoint, preset.Protocol)
		require.NoError(t, err)
	}
}

// Opt in explicitly; the regular suite never needs a model server or network.
func TestDecisionRunLocalModel(t *testing.T) {
	if os.Getenv("MANIFOLD_TEST_D3") != "1" {
		t.Skip("set MANIFOLD_TEST_D3=1 with d3-mini listening on 127.0.0.1:8899")
	}
	a := &app{cfg: &config.Config{}, httpClient: http.DefaultClient}
	input := decisionRunRequest{Protocol: "systemone", Endpoint: "http://127.0.0.1:8899/v1/systemone", Payload: json.RawMessage(`{"model":"vllm-sr/d3-mini","state":"The order arrived damaged. The customer has a receipt and wants a replacement.","questions":{"route":{"type":"choice","instructions":"Which team should handle this?","criteria":{"returns":"Damaged items and replacements","billing":"Invoices and charges"}},"receipt":{"type":"noul","instructions":"Does the customer have a receipt?"}}}`)}
	body, err := json.Marshal(input)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	a.decisionRunHandler()(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var result struct {
		Status int `json:"status"`
		Body   struct {
			Answers map[string]struct {
				Choice string  `json:"choice"`
				Noul   float64 `json:"noul"`
			} `json:"answers"`
		} `json:"body"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, 200, result.Status)
	require.Equal(t, "returns", result.Body.Answers["route"].Choice)
	require.Greater(t, result.Body.Answers["receipt"].Noul, .9)
	if path := os.Getenv("MANIFOLD_TEST_D3_OUTPUT"); path != "" {
		require.NoError(t, os.WriteFile(path, w.Body.Bytes(), 0600))
	}
}
