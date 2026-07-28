package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// Saving a config group wrote config.yaml but responded with the untouched
// in-memory config. The settings view assigns that response straight back into
// its state, so a saved change appeared to revert.
func TestUpdateAgentdConfig_PatchResponseReflectsSavedValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("logLevel: info\nmaxSteps: 5\n"), 0o644))
	t.Setenv(config.EnvConfigPath, path)

	a := &app{cfg: &config.Config{ConfigPath: path, MaxSteps: 5}}

	body := `{"configPatch":{"__root":{"maxSteps":42}}}`
	req := httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.agentdConfigHandler()(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// The file must hold the new value...
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "maxSteps: 42")

	// ...and so must the response the UI feeds back into its own state.
	var resp struct {
		ServerConfig struct {
			MaxSteps int `json:"maxSteps"`
		} `json:"serverConfig"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 42, resp.ServerConfig.MaxSteps,
		"response must report the persisted value or the settings view reverts the edit")
}

func TestUpdateAgentdConfig_GroupPatchResponseReflectsSavedValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("logLevel: info\n"), 0o644))
	t.Setenv(config.EnvConfigPath, path)

	a := &app{cfg: &config.Config{ConfigPath: path}}

	body := `{"configPatch":{"models":{"defaultContextWindowTokens":128000}}}`
	req := httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.agentdConfigHandler()(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		ServerConfig struct {
			Models struct {
				DefaultContextWindowTokens int `json:"defaultContextWindowTokens"`
			} `json:"models"`
		} `json:"serverConfig"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 128000, resp.ServerConfig.Models.DefaultContextWindowTokens,
		"a saved config group must come back populated, not reset to the old value")
}

// The settings view spreads every focused field alongside configPatch. That made
// hasFocusedSettingsIntent report focused intent, so the patch branch never ran
// and the group edit was silently dropped before it ever reached config.yaml.
func TestUpdateAgentdConfig_PatchAppliesAlongsideFocusedFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("logLevel: info\n"), 0o644))
	t.Setenv(config.EnvConfigPath, path)

	a := &app{cfg: &config.Config{ConfigPath: path}}

	// Mirrors the real client payload: focused fields + a configPatch.
	body := `{"logLevel":"info","llmProvider":"openai","memoryEnabled":false,` +
		`"configPatch":{"models":{"defaultContextWindowTokens":200000}}}`
	req := httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.agentdConfigHandler()(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "defaultContextWindowTokens: 200000",
		"configPatch must persist even when focused fields ride along")
}
