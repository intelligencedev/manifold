package agentd

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func TestDesktopMemoryRevision(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const original = "workdir: .\nmemory:\n  enabled: false\n"
	require.NoError(t, os.WriteFile("config.yaml", []byte(original), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	cfg.Memory.ZeroMem.APIKey = "private-key"
	cfg.Decisions.Endpoint = "https://evaluation.invalid/v1"
	d, keys := profileFixture(t)
	a := &app{cfg: &cfg, desktopSettings: d, singleUser: true}
	h := desktopauth.Middleware("fixture", http.HandlerFunc(a.agentdConfigHandler()))
	send := func(body string, code int) string {
		t.Helper()
		req := httptest.NewRequest("PATCH", "/api/config", strings.NewReader(body))
		req.Header.Set(desktopauth.HeaderName, "fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, code, w.Code)
		require.NotContains(t, w.Body.String(), "private-key")
		return w.Body.String()
	}
	const save = `{"settingsRevision":0,"configPatch":{"memory":{"enabled":true,"retrieval":{"maxTokensPerPrompt":600,"timeoutMs":456},"evolving":{"projectReuse":true},"zeroMem":{"retrievalPolicy":"retrieval-only"}},"transit":{"defaultListLimit":21}}}`
	require.Contains(t, send(save, 200), `"settingsRevision":1`)
	send(save, 200)
	require.False(t, cfg.Memory.Enabled)
	require.True(t, *a.projectReuseOverride.Load())
	require.Equal(t, "retrieval-only", *a.zeroMemPolicy.Load())
	sent := a.currentAgentdSettings()
	require.True(t, sent.MemoryEnabled)
	require.Equal(t, 600, sent.ServerConfig.Memory.Retrieval.MaxTokensPerPrompt)
	require.Equal(t, 21, sent.ServerConfig.Transit.DefaultListLimit)
	send(`{"settingsRevision":0,"configPatch":{"memory":{"enabled":false}}}`, 409)
	for _, bad := range []string{
		`{"memoryEnabled":true}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"zeroMem":{"baseURL":"https://other.invalid"}}}}`,
		`{"configPatch":{"memory":{"enabled":false}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"zeroMem":{"apiKey":"private-key"}}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"zeroMem":{"retrievalPolicy":"unknown"}}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"retrieval":{"timeoutMs":0}}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"evolving":{"shadowWriteAllowedEndpoints":["https://other.invalid"]}}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"enabled":false},"evolvingMemory":{"enabled":true}}}`,
		`{"settingsRevision":1,"configPatch":{"memory":{"enabled":false},"unknown":{}}}`,
		`{"settingsRevision":1,"configPatch":{"__root":{"memory":{"enabled":false}}}}`,
	} {
		send(bad, 400)
	}
	require.Equal(t, uint64(1), d.current.Revision)
	d.write = func(string, []byte) error { return errors.New("private-key") }
	send(`{"settingsRevision":1,"configPatch":{"memory":{"enabled":false,"evolving":{"projectReuse":false}}}}`, 500)
	require.True(t, *a.projectReuseOverride.Load())
	require.True(t, a.currentAgentdSettings().MemoryEnabled)
	raw, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-key")
	source, err := os.ReadFile("config.yaml")
	require.NoError(t, err)
	require.Equal(t, original, string(source))
	fresh := &desktopSettings{dir: d.dir, keys: keys}
	restarted := cfg
	require.NoError(t, fresh.restore(&restarted))
	require.True(t, restarted.EvolvingMemory.Enabled && restarted.BeliefMemory.Enabled && restarted.Magma.Enabled)
	require.Equal(t, 456, restarted.Memory.Retrieval.TimeoutMs)
	require.Equal(t, "private-key", restarted.Memory.ZeroMem.APIKey)
	require.Equal(t, 21, restarted.Transit.DefaultListLimit)
}

func TestDesktopMemoryKeepsEvaluatorScope(t *testing.T) {
	t.Parallel()
	cfg := config.Config{}
	cfg.Memory.ZeroMem = config.ZeroMemConfig{Provider: "typesafe", Model: "a", APIKey: "private"}
	p := config.MemoryPreferences{Memory: cfg.Memory}
	p.Memory.ZeroMem.APIKey = ""
	p.Memory.ZeroMem.Model = "b"
	// Incomplete settings may not displace a working profile.
	require.Error(t, restoreMemory(&cfg, p))
	require.Equal(t, "private", cfg.Memory.ZeroMem.APIKey)
	root := map[string]any{}
	applyOtherSettingsYAML(root, agentdSettings{MemoryEnabled: true})
	require.NotContains(t, root, "memory")
}
