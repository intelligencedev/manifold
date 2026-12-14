package agentd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/credentials"
)

func TestSetupFailurePreservesActiveSettings(t *testing.T) {
	for _, tc := range []struct{ name, body, file string }{
		{"missing key", `{"provider":"google"}`, ""},
		{"missing endpoint", `{"provider":"llamacpp"}`, ""},
		{"corrupt settings", `{"provider":"local","model":"new"}`, "llm_client: [broken"},
		{"null settings", `{"provider":"local","model":"new"}`, "null\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, path, mux := newSetupApp(t)
			before := *a.cfg
			if tc.file != "" {
				require.NoError(t, os.WriteFile(path, []byte(tc.file), 0600))
			}
			response := postSetup(t, mux, tc.body)
			require.GreaterOrEqual(t, response.Code, 400)
			require.Equal(t, before, *a.cfg)
			if tc.file != "" {
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, tc.file, string(raw))
			} else {
				require.NoFileExists(t, path)
			}
		})
	}
}

func TestSetupProviderSwitchDoesNotReuseKey(t *testing.T) {
	a, _, mux := newSetupApp(t)
	a.cfg.LLMClient.OpenAI.APIKey = "fixture-key"
	response := postSetup(t, mux, `{"provider":"local","model":"offline"}`)
	require.Equal(t, 200, response.Code)
	require.Empty(t, a.cfg.LLMClient.ActiveAPIKey())
	require.Empty(t, a.cfg.Summary.LLMClient.ActiveAPIKey())
}

func TestDesktopSetupKeepsKeysOutOfSummary(t *testing.T) {
	a, path, mux := newSetupApp(t)
	dir := t.TempDir()
	store, err := credentials.NewFileStore(filepath.Join(dir, "credentials.json"), filepath.Join(dir, "key"))
	require.NoError(t, err)
	a.primaryCredentialStore = store
	a.cfg.LLMClient.Google.APIKey = "fixture-inactive-key"
	response := postSetup(t, mux, `{"provider":"openai","apiKey":"fixture-active-key"}`)
	require.Equal(t, 200, response.Code)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-active-key")
	require.NotContains(t, string(raw), "fixture-inactive-key")
	require.Equal(t, "fixture-active-key", a.cfg.Summary.LLMClient.ActiveAPIKey())
	key, ok, err := store.Load("openai")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "fixture-active-key", key)
}

func TestSetupRollbackOnPublicationFailure(t *testing.T) {
	for _, prior := range []string{"", "old"} {
		t.Run("prior-"+prior, func(t *testing.T) {
			dir := t.TempDir()
			store, err := credentials.NewFileStore(filepath.Join(dir, "credentials.json"), filepath.Join(dir, "key"))
			require.NoError(t, err)
			if prior != "" {
				require.NoError(t, store.Save("openai", prior))
			}
			client := config.LLMClientConfig{Provider: "openai"}
			client.SetActiveAPIKey("new")
			fail := errors.New("injected publish failure")
			err = commitSetup(store, client, func() error { return fail })
			require.ErrorIs(t, err, fail)
			value, found, err := store.Load("openai")
			require.NoError(t, err)
			require.Equal(t, prior != "", found)
			require.Equal(t, prior, value)
		})
	}
}

func TestSummaryCredentialFollowsOnlyMatchingEndpoint(t *testing.T) {
	dir := t.TempDir()
	store, err := credentials.NewFileStore(filepath.Join(dir, "credentials.json"), filepath.Join(dir, "key"))
	require.NoError(t, err)
	require.NoError(t, store.Save("openai", "fixture"))
	for _, endpoint := range []string{"https://model.invalid", "https://other.invalid", ""} {
		var cfg config.Config
		cfg.LLMClient.Provider = "openai"
		cfg.LLMClient.OpenAI.BaseURL = "https://model.invalid"
		cfg.Summary.LLMClient.Provider = "openai"
		cfg.Summary.LLMClient.OpenAI.BaseURL = endpoint
		require.NoError(t, hydratePrimaryCredential(&cfg, store))
		require.Equal(t, endpoint == cfg.LLMClient.ActiveBaseURL(), cfg.Summary.LLMClient.ActiveAPIKey() == "fixture")
	}
}

func TestSetupDoesNotForwardKeyToAnotherEmbeddingEndpoint(t *testing.T) {
	a, _, mux := newSetupApp(t)
	response := postSetup(t, mux, `{"provider":"openai","apiKey":"fixture","embedBaseURL":"https://other.invalid"}`)
	require.Equal(t, 200, response.Code)
	require.Empty(t, a.cfg.Embedding.APIKey)
}
