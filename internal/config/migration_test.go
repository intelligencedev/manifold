package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Capture the effective settings of a legacy desktop profile. The launch
// ignores the environment, .env files and the working directory, so ambient
// decoys must not change what the profile reads.
func TestLegacyDesktopSettings(t *testing.T) {
	data, err := os.ReadFile("testdata/migration/legacy_desktop.yaml")
	require.NoError(t, err)
	home, work := t.TempDir(), t.TempDir()
	t.Chdir(work)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{
		"MANIFOLD_CONFIG", "MANIFOLD_SANDBOX_MODE", "SPECIALISTS_CONFIG", "OPENAI_API_KEY",
		"ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GOOGLE_LLM_API_KEY", "OPENROUTER_API_KEY",
		"OPEN_ROUTER_API_KEY", "TYPESAFE_API_KEY", "AI_GATEWAY_API_KEY", "FIXTURE_PROVIDER_KEY",
	} {
		t.Setenv(key, "ambient-decoy")
	}
	t.Setenv("FIXTURE_WORKDIR", work)
	for _, name := range []string{".env", "example.env", "config.yaml", "specialists.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(work, name), []byte("invalid: ["), 0o600))
	}
	path := filepath.Join(home, ".manifold", "config.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	// Substitutions were never expanded by the desktop. They stay refused.
	require.NoError(t, os.WriteFile(path, data, 0o600))
	_, err = Load()
	require.Error(t, err)
	data = []byte(strings.NewReplacer("${FIXTURE_WORKDIR}", work, "${FIXTURE_PROVIDER_KEY}", "fixture-provider-key").Replace(string(data)))
	require.NoError(t, os.WriteFile(path, data, 0o600))

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, path, cfg.ConfigPath)
	assert.Equal(t, work, cfg.Workdir)
	assert.Equal(t, "openrouter", cfg.LLMClient.Provider)
	assert.Equal(t, "https://openrouter.ai/api/v1", cfg.LLMClient.OpenAI.BaseURL)
	assert.Equal(t, "fixture/model-a", cfg.LLMClient.OpenAI.Model)
	assert.Equal(t, "fixture-provider-key", cfg.LLMClient.OpenAI.APIKey)
	assert.True(t, cfg.Summary.Enabled)
	assert.Equal(t, "fixture/summary-model", cfg.Summary.LLMClient.OpenAI.Model)
	assert.Equal(t, "fixture-summary-secret", cfg.Summary.APIKeySecret)
	assert.Equal(t, 64000, cfg.Summary.ContextWindowTokens)
	assert.Equal(t, 8000, cfg.Summary.ReserveBufferTokens)
	assert.Equal(t, 2, cfg.Summary.MinKeepLastMessages)
	assert.Equal(t, 6, cfg.Summary.MaxKeepLastMessages)
	assert.Equal(t, 4096, cfg.OutputTruncateByte)
	assert.Equal(t, DefaultToolOutputTokenLimit, cfg.ToolOutputTokenLimit)
	assert.Zero(t, cfg.MaxSteps)
	assert.Equal(t, 123, cfg.AgentRunTimeoutSeconds)
	assert.False(t, cfg.LogPayloads)
	assert.False(t, cfg.LogRawPrompts)
	assert.True(t, RequestInfoEnabled(cfg.RequestInfoEnabled))
	assert.Equal(t, SandboxModePermissive, cfg.Exec.Sandbox.Resolution.Mode)
	assert.Equal(t, SandboxSourceConfig, cfg.Exec.Sandbox.Resolution.Source)
	assert.Equal(t, []string{"fixture-blocked"}, cfg.Exec.BlockBinaries)
	assert.True(t, cfg.Browser.ChromeExplicitlyDisabled)

	// Old lane switches can disagree. Do not infer a unified opt-in from them.
	assert.False(t, cfg.MemoryConfigured)
	assert.False(t, cfg.Memory.Enabled)
	assert.True(t, cfg.Memory.Evolving.Enabled)
	assert.Equal(t, 7, cfg.Memory.Evolving.TopK)
	assert.False(t, cfg.Memory.Belief.Enabled)
	assert.True(t, cfg.Memory.Magma.Enabled)
	assert.True(t, cfg.Transit.Enabled)
	assert.Equal(t, "fixture-embed", cfg.Embedding.Model)
	assert.Equal(t, "fixture-embed-key", cfg.Embedding.APIKey)
	assert.True(t, cfg.Reranking.Enabled)
	assert.Equal(t, "fixture-rerank", cfg.Reranking.Model)
	assert.Equal(t, "fixture-judge", cfg.Decisions.Model)
	assert.Equal(t, cfg.Decisions.Endpoint, cfg.Memory.ZeroMem.BaseURL)
	assert.Equal(t, cfg.Decisions.Model, cfg.Memory.ZeroMem.Model)
	assert.Equal(t, "fixture-tts-secret", cfg.TTS.APIKeySecret)
	assert.Equal(t, "fixture-voice", cfg.TTS.Voice)
	assert.Equal(t, "fixture-stt", cfg.STT.Model)
	require.Len(t, cfg.MCP.Servers, 2)
	assert.Equal(t, "fixture-mcp-env-value", cfg.MCP.Servers[0].Env["FIXTURE_TOKEN"])
	assert.Equal(t, "fixture-mcp-bearer", cfg.MCP.Servers[1].BearerToken)
	assert.Equal(t, "fixture-mcp-header-value", cfg.MCP.Servers[1].Headers["X-Fixture"])
	assert.Contains(t, cfg.Databases.DefaultDSN, "db.invalid")
	assert.True(t, cfg.SharedAccounts)
	require.Len(t, cfg.Specialists, 1)
	assert.Equal(t, "openrouter", cfg.Specialists[0].Provider)
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, original)
}

func TestLegacySettingsPresence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, input                              string
		memorySet, memoryEnabled, chromeDisabled bool
	}{
		{"omitted", "{}", false, false, false},
		{"null", "memory: null\nbrowser: {enabled: null}", false, false, false},
		{"empty", "memory: {}\nbrowser: {chrome: {}}", true, false, false},
		{"false", "memory: {enabled: false}\nbrowser: {enabled: false}", true, false, true},
		{"nested opt out", "memory: {enabled: true}\nbrowser: {enabled: true, chrome: {enabled: false}}", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.input), 0o600))
			var cfg Config
			require.NoError(t, loadMainConfig(path, &cfg))
			assert.Equal(t, tc.memorySet, cfg.MemoryConfigured)
			assert.Equal(t, tc.memoryEnabled, cfg.Memory.Enabled)
			assert.Equal(t, tc.chromeDisabled, cfg.Browser.ChromeExplicitlyDisabled)
		})
	}
}
