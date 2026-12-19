package agentd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/judgment"

	"github.com/stretchr/testify/require"
)

func TestDecisionURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		endpoint, protocol string
		valid              bool
	}{
		{"http://127.0.0.1:8899/v1/systemone", "systemone", true},
		{"http://[::1]:8899/v1/systemone", "systemone", true},
		{"http://192.168.1.47:32189/v1/systemone", "systemone", true},
		{"http://10.1.2.3/v1/systemone", "systemone", true},
		{"http://172.31.255.255/v1/decisions", "openai", true},
		{"http://[fd00::47]/v1/systemone", "systemone", true},
		{"http://172.32.0.1/v1/systemone", "systemone", false},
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

func TestDecisionRunRejectsInvalid(t *testing.T) {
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

func TestDecisionConfiguredDefaults(t *testing.T) {
	for _, protocol := range []string{"systemone", "openai"} {
		t.Run(protocol, func(t *testing.T) {
			path := "/v1/systemone"
			if protocol == "openai" {
				path = "/v1/decisions"
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, path, r.URL.Path)
				var payload map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				require.Equal(t, "chosen", payload["model"])
				io.WriteString(w, `{"answers":{}}`)
			}))
			defer upstream.Close()
			cfg := config.DecisionsConfig{Endpoint: upstream.URL + path, Model: "chosen"}
			a := &app{cfg: &config.Config{Decisions: cfg}}
			require.NoError(t, validateDecisionDefaults(cfg))
			require.Equal(t, protocol, a.decisionPresets()[0].Protocol)
			require.Equal(t, cfg.Endpoint, a.decisionPresets()[0].Endpoint)
			require.Equal(t, cfg.Model, a.decisionPresets()[0].Model)
			w := httptest.NewRecorder()
			a.decisionRunHandler()(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", strings.NewReader(`{"payload":{"questions":{}}}`)))
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), `"status":200`)
		})
	}
}

func TestDecisionSettingsSaveAndReload(t *testing.T) {
	dir := filepath.Dir(profileConfig(t))
	require.NoError(t, os.WriteFile(dir+"/config.yaml", []byte("{}\n"), 0600))
	save := func(endpoint string) error {
		_, err := persistConfigPatch(map[string]any{"decisions": map[string]any{"endpoint": endpoint, "model": "pplx-decider-flash-v1.3"}})
		return err
	}
	const endpoint = "http://192.168.1.47:32189/v1/systemone"
	require.NoError(t, save(endpoint))
	require.Error(t, save("http://example.com/v1/systemone"))
	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, endpoint, cfg.Decisions.Endpoint)
	require.Equal(t, "pplx-decider-flash-v1.3", cfg.Decisions.Model)
}

func TestDecisionSettingsApplyToRunningApp(t *testing.T) {
	dir := filepath.Dir(profileConfig(t))
	require.NoError(t, os.WriteFile(dir+"/config.yaml", []byte("{}\n"), 0600))
	a := &app{cfg: &config.Config{}}
	evaluator := liveDecisionEvaluator{defaults: a.decisionDefaults, judgments: &a.memoryJudgments, cfg: config.ZeroMemConfig{TimeoutMs: 1000}}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Model string }
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		require.Equal(t, "saved-model", payload.Model)
		io.WriteString(w, `{"model":"saved-model","answers":{"check":{"type":"noul","noul":1}}}`)
	}))
	defer upstream.Close()
	endpoint := upstream.URL + "/v1/systemone"
	save := func(endpoint string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"configPatch": map[string]any{"decisions": config.DecisionsConfig{Endpoint: endpoint, Model: "saved-model"}}})
		rec := httptest.NewRecorder()
		a.agentdConfigHandler()(rec, httptest.NewRequest(http.MethodPatch, "/api/config/agentd", bytes.NewReader(body)))
		return rec
	}
	rec := save(endpoint)
	require.Equal(t, 200, rec.Code)
	require.Empty(t, rec.Header().Get("X-Needs-Restart"))
	require.Equal(t, 400, save("http://example.com/v1/systemone").Code)
	require.Equal(t, endpoint, a.currentAgentdSettings().ServerConfig.Decisions.Endpoint)
	require.Equal(t, endpoint, a.decisionPresets()[0].Endpoint)
	rec = httptest.NewRecorder()
	a.decisionRunHandler()(rec, httptest.NewRequest(http.MethodPost, "/api/decisions/run", strings.NewReader(`{"payload":{"questions":{"check":{"type":"noul"}}}}`)))
	require.Contains(t, rec.Body.String(), `"status":200`)
	result, err := evaluator.Evaluate(t.Context(), "sample", map[string]judgment.Question{"check": judgment.Noul("check?")})
	require.NoError(t, err)
	require.Equal(t, 1.0, result.Answers["check"].Noul)
}

func TestDecisionSavedSecret(t *testing.T) {
	var auth []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		io.WriteString(w, `{"model":"hosted","answers":{"check":{"type":"noul","noul":1}}}`)
	}))
	defer upstream.Close()
	endpoint := upstream.URL + "/v1/systemone"
	d := config.DecisionsConfig{Endpoint: endpoint, Model: "hosted", APIKeySecret: "decision-key"}
	a := &app{cfg: &config.Config{Decisions: d}, namedSecretsStore: newTestSecretsStore(t, "decision-key", "first-key")}
	questions := map[string]judgment.Question{"check": judgment.Noul("check?")}
	evaluator := liveDecisionEvaluator{defaults: a.decisionDefaults, apiKey: a.decisionAPIKey, judgments: &a.memoryJudgments, cfg: config.ZeroMemConfig{TimeoutMs: 1000}}
	run := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.decisionRunHandler()(w, httptest.NewRequest(http.MethodPost, "/api/decisions/run", strings.NewReader(body)))
		return w
	}

	// Memory features and runs against the saved endpoint send the saved key.
	_, err := evaluator.Evaluate(t.Context(), "sample", questions)
	require.NoError(t, err)
	require.Equal(t, 200, run(`{"payload":{"questions":{}}}`).Code)
	// A caller that names an endpoint gets no implicit credential.
	require.Equal(t, 200, run(`{"endpoint":"`+endpoint+`","payload":{"questions":{}}}`).Code)
	// A rotated key applies to the next request.
	a.namedSecretsStore = newTestSecretsStore(t, "decision-key", "second-key")
	_, err = evaluator.Evaluate(t.Context(), "sample", questions)
	require.NoError(t, err)
	require.Equal(t, []string{"Bearer first-key", "Bearer first-key", "", "Bearer second-key"}, auth)

	// Presets name the secret without revealing it.
	raw, err := json.Marshal(a.decisionPresets())
	require.NoError(t, err)
	require.Contains(t, string(raw), `"apiKeySecret":"decision-key"`)
	require.NotContains(t, string(raw), "second-key")
	require.Empty(t, a.decisionPresets()[1].APIKeySecret)

	// An unavailable secret never falls back to an unauthenticated request.
	a.namedSecretsStore = newTestSecretsStore(t, "other", "value")
	_, err = evaluator.Evaluate(t.Context(), "sample", questions)
	require.ErrorContains(t, err, "decision-key")
	require.Equal(t, 400, run(`{"payload":{"questions":{}}}`).Code)
	require.Len(t, auth, 4)
	require.Error(t, validateDecisionDefaults(config.DecisionsConfig{APIKeySecret: "decision-key"}))
}
