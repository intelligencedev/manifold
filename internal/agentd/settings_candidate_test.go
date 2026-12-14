package agentd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/config"
	"manifold/internal/credentials"
)

func TestSettingsCandidateSurvivesPublicationFailure(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"invalid: [", "null\n"} {
		t.Run(body, func(t *testing.T) {
			a, path, _ := newSetupApp(t)
			dir := t.TempDir()
			store, err := credentials.NewFileStore(filepath.Join(dir, "credentials.json"), filepath.Join(dir, "key"))
			require.NoError(t, err)
			a.primaryCredentialStore = store
			a.cfg.LLMClient.SetActiveAPIKey("before")
			require.NoError(t, store.Save("openai", "before"))
			require.NoError(t, os.WriteFile(path, []byte(body), 0600))
			before := *a.cfg
			rr := httptest.NewRecorder()
			a.agentdConfigHandler()(rr, httptest.NewRequest(http.MethodPut, "/api/config", strings.NewReader(`{"llmModel":"replacement","llmApiKey":"after"}`)))
			require.GreaterOrEqual(t, rr.Code, 400)
			require.Equal(t, before.LLMClient, a.cfg.LLMClient)
			require.Equal(t, before, *a.cfg)
			key, ok, err := store.Load("openai")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "before", key)
			saved, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, body, string(saved))
		})
	}
}

func TestSettingsKeyScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ provider, endpoint, key, want string }{
		{"openai", config.OpenAIAPIV1BaseURL, "", "before"},
		{"openai", "https://example.invalid/v1", "", ""},
		{"openrouter", config.OpenAIAPIV1BaseURL, "", ""},
		{"local", "http://localhost:8181/v1", "new", "new"},
		{"google", "https://different.invalid", "", ""},
	} {
		t.Run(tc.provider+tc.endpoint, func(t *testing.T) {
			a, _, _ := newSetupApp(t)
			a.cfg.LLMClient.SetActiveAPIKey("before")
			a.cfg.LLMClient.Google.APIKey = "dormant"
			err := applyPrimaryLLMSettings(a.cfg, agentdSettings{LLMProvider: tc.provider, LLMBaseURL: tc.endpoint, LLMAPIKey: tc.key})
			require.NoError(t, err)
			require.Equal(t, tc.want, a.cfg.LLMClient.ActiveAPIKey())
		})
	}
}

func TestSettingsFileStaysPrivate(t *testing.T) {
	t.Parallel()
	a, path, _ := newSetupApp(t)
	require.NoError(t, os.WriteFile(path, []byte("unrelated: keep\n"), 0644))
	require.NoError(t, editSettingsYAML(a.cfg, func(root map[string]any) { root["test"] = true }))
	st, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Zero(t, st.Mode().Perm()&0077)
	}
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(saved), "unrelated: keep")
}

func TestProviderChangeDropsOldHeadersOnDiskAndInMemory(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"settings", "setup"} {
		t.Run(source, func(t *testing.T) {
			a, path, mux := newSetupApp(t)
			a.cfg.LLMClient.OpenAI.ExtraHeaders = map[string]string{"Authorization": "fixture-sensitive"}
			require.NoError(t, os.WriteFile(path, []byte("llm_client:\n  openai:\n    extraHeaders:\n      Authorization: fixture-sensitive\n"), 0600))
			if source == "setup" {
				res := postSetup(t, mux, `{"provider":"local","model":"test","baseUrl":"http://localhost:7777/v1"}`)
				require.Equal(t, 200, res.Code)
			} else {
				rr := httptest.NewRecorder()
				a.agentdConfigHandler()(rr, httptest.NewRequest(http.MethodPut, "/api/config", strings.NewReader(`{"llmProvider":"local","llmModel":"test","llmBaseUrl":"http://localhost:7777/v1"}`)))
				require.Equal(t, 200, rr.Code)
			}
			contents, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NotContains(t, string(contents), "fixture-sensitive")
			require.Empty(t, a.cfg.LLMClient.OpenAI.ExtraHeaders)
		})
	}
}

func TestSettingsConcurrentSetupAndClone(t *testing.T) {
	t.Parallel()
	a, _, mux := newSetupApp(t)
	a.engine = &agent.Engine{Model: "initial"}
	a.httpClient = &http.Client{}
	status := a.setupStatusHandler()
	for _, name := range []string{"setup", "status", "clone"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 10 {
				switch name {
				case "setup":
					rr := postSetup(t, mux, `{"provider":"local","model":"test","baseUrl":"http://localhost:7777/v1"}`)
					require.Equal(t, 200, rr.Code)
				case "status":
					rr := httptest.NewRecorder()
					status(rr, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
					require.Equal(t, 200, rr.Code)
				case "clone":
					require.Contains(t, []string{"initial", "test"}, a.cloneEngine().Model)
				}
			}
		})
	}
}
