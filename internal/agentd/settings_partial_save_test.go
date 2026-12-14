package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func newPartialSaveApp(t *testing.T) (*app, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	seed := "memory:\n  enabled: false\nsummary:\n  enabled: true\n  apiKeySecret: SUMMARY_KEY\nembedding:\n  apiKeySecret: EMBED_KEY\n"
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	cfg := &config.Config{ConfigPath: path, LogLevel: "warn"}
	cfg.Summary.Enabled = true
	cfg.SummaryEnabled = true
	cfg.Summary.APIKeySecret = "SUMMARY_KEY"
	cfg.Summary.ContextWindowTokens = 64000
	cfg.Embedding.APIKeySecret = "EMBED_KEY"
	// The resolved plaintext, as it sits in the live config after startup.
	cfg.Embedding.APIKey = "sk-embed-plaintext"
	cfg.Embedding.Headers = map[string]string{"X-Team": "core"}
	return &app{cfg: cfg}, path
}

func putAgentdSettings(t *testing.T, a *app, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.handleUpdateAgentdConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d body %s", rec.Code, rec.Body.String())
	}
}

// The memory panel saves only memoryEnabled. Every other setting, live and on
// disk, must survive that save.
func TestHandleUpdateAgentdConfig_PartialSaveKeepsOmittedSettings(t *testing.T) {
	t.Parallel()

	a, path := newPartialSaveApp(t)
	putAgentdSettings(t, a, `{"memoryEnabled":true}`)

	cfg := a.cfg
	if !cfg.Memory.Enabled {
		t.Fatal("expected memory.enabled to apply")
	}
	if !cfg.Summary.Enabled || !cfg.SummaryEnabled {
		t.Fatal("partial save switched summaries off")
	}
	if cfg.Summary.ContextWindowTokens != 64000 {
		t.Fatalf("summary context window reset to %d", cfg.Summary.ContextWindowTokens)
	}
	if cfg.Summary.APIKeySecret != "SUMMARY_KEY" {
		t.Fatalf("summary secret cleared: %q", cfg.Summary.APIKeySecret)
	}
	if cfg.Embedding.APIKeySecret != "EMBED_KEY" {
		t.Fatalf("embedding secret cleared: %q", cfg.Embedding.APIKeySecret)
	}
	if cfg.Embedding.Headers["X-Team"] != "core" {
		t.Fatalf("embedding headers lost: %#v", cfg.Embedding.Headers)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("log level changed to %q", cfg.LogLevel)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(raw), "sk-embed-plaintext") {
		t.Fatalf("resolved embedding key leaked into config.yaml:\n%s", raw)
	}
	var root struct {
		Summary   config.SummaryConfig   `yaml:"summary"`
		Embedding config.EmbeddingConfig `yaml:"embedding"`
	}
	if err := yaml.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if !root.Summary.Enabled || root.Summary.APIKeySecret != "SUMMARY_KEY" {
		t.Fatalf("summary settings not preserved on disk: %+v", root.Summary)
	}
	if root.Embedding.APIKeySecret != "EMBED_KEY" {
		t.Fatalf("embedding secret not preserved on disk: %q", root.Embedding.APIKeySecret)
	}
}

// Fields a request does send still apply, including explicit clears.
func TestHandleUpdateAgentdConfig_PartialSaveAppliesSentFields(t *testing.T) {
	t.Parallel()

	a, _ := newPartialSaveApp(t)
	putAgentdSettings(t, a, `{"summaryEnabled":false,"summaryApiKeySecret":"","embedApiHeaders":{"X-Other":"1"}}`)

	cfg := a.cfg
	if cfg.Summary.Enabled {
		t.Fatal("expected summaries to be switched off")
	}
	if cfg.Summary.APIKeySecret != "" {
		t.Fatalf("expected summary secret to be cleared, got %q", cfg.Summary.APIKeySecret)
	}
	if cfg.Embedding.APIKeySecret != "EMBED_KEY" {
		t.Fatalf("unsent embedding secret changed: %q", cfg.Embedding.APIKeySecret)
	}
	// A sent map replaces the old one rather than merging into it.
	if _, ok := cfg.Embedding.Headers["X-Team"]; ok || cfg.Embedding.Headers["X-Other"] != "1" {
		t.Fatalf("expected headers to be replaced, got %#v", cfg.Embedding.Headers)
	}
}

func TestDecodeSettingsUpdate(t *testing.T) {
	t.Parallel()

	current := agentdSettings{
		LLMAPIKey:         "sk-live",
		EmbedAPIKey:       "sk-embed",
		DatabaseURL:       "postgres://user:pw@db/app",
		SummaryEnabled:    true,
		EmbedAPIKeySecret: "EMBED_KEY",
		EmbedAPIHeaders:   map[string]string{"A": "1"},
	}
	tests := []struct {
		name  string
		body  string
		check func(t *testing.T, got agentdSettings)
	}{
		{
			name: "omitted fields keep current values",
			body: `{"memoryEnabled":true}`,
			check: func(t *testing.T, got agentdSettings) {
				if !got.MemoryEnabled || !got.SummaryEnabled || got.EmbedAPIKeySecret != "EMBED_KEY" {
					t.Fatalf("unexpected overlay: %+v", got)
				}
			},
		},
		{
			name: "credentials and DSNs are never seeded from the live config",
			body: `{}`,
			check: func(t *testing.T, got agentdSettings) {
				if got.LLMAPIKey != "" || got.EmbedAPIKey != "" || got.DatabaseURL != "" {
					t.Fatalf("live credentials seeded: %+v", got)
				}
			},
		},
		{
			name: "redacted echoes mean keep",
			body: `{"llmApiKey":"[REDACTED]","embedApiKey":"[REDACTED]","databaseUrl":"[REDACTED]"}`,
			check: func(t *testing.T, got agentdSettings) {
				if got.LLMAPIKey != "" || got.EmbedAPIKey != "" || got.DatabaseURL != "" {
					t.Fatalf("redacted placeholder kept: %+v", got)
				}
			},
		},
		{
			name: "sent credentials apply",
			body: `{"llmApiKey":"sk-new"}`,
			check: func(t *testing.T, got agentdSettings) {
				if got.LLMAPIKey != "sk-new" {
					t.Fatalf("expected new key, got %q", got.LLMAPIKey)
				}
			},
		},
		{
			name: "sent maps replace current maps",
			body: `{"embedApiHeaders":{"B":"2"}}`,
			check: func(t *testing.T, got agentdSettings) {
				if len(got.EmbedAPIHeaders) != 1 || got.EmbedAPIHeaders["B"] != "2" {
					t.Fatalf("expected replaced headers, got %#v", got.EmbedAPIHeaders)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tt.body), &raw); err != nil {
				t.Fatalf("parse body: %v", err)
			}
			got, err := decodeSettingsUpdate(current, raw, []byte(tt.body))
			if err != nil {
				t.Fatalf("decodeSettingsUpdate: %v", err)
			}
			tt.check(t, got)
		})
	}
	if current.EmbedAPIHeaders["A"] != "1" || len(current.EmbedAPIHeaders) != 1 {
		t.Fatalf("decode mutated the current settings map: %#v", current.EmbedAPIHeaders)
	}
}

func TestDesktopDiagnosticsStayLocal(t *testing.T) {
	a, path := newPartialSaveApp(t)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	a.cfg.Obs.OTLP = "https://private.invalid"
	a.cfg.Obs.ClickHouse.DSN = "private-secret"
	a.cfg.Obs.Local.MaxTraces = 123
	inherited := *a.cfg
	applyDesktopDefaults(a.cfg, ServerOptions{SingleUser: true})
	require.Empty(t, a.cfg.Obs.OTLP)
	require.Empty(t, a.cfg.Obs.ClickHouse)
	require.Equal(t, 123, a.cfg.Obs.Local.MaxTraces)
	require.NotEmpty(t, inherited.Obs.OTLP)
	a.desktopSettings = &desktopSettings{}
	for _, body := range []string{
		`{"otelExporterOtlpEndpoint":"https://private.invalid"}`,
		`{"configPatch":{"Obs":{"clickhouse":{"dsn":"private-secret"}}}}`,
		`{"configPatch":{"databases":{"backend":"postgres"}}}`,
		`{"configPatch":{"__root":{"data_bases":{}}}}`,
		`{"configPatch":{"__root":{"maxToolParallelism":2}}}`,
		`{"configPatch":{"maxSteps":12}}`,
		`{"logPath":"private-path"}`,
		`{"logLevel":"debug"}`,
		`{"configPatch":{"__root":{"logLevel":"trace"}}}`,
	} {
		w := httptest.NewRecorder()
		a.handleUpdateAgentdConfig(w, httptest.NewRequestWithContext(t.Context(), "PUT", "/", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.NotContains(t, w.Body.String(), "private")
	}
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}
