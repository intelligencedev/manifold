package agentd

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/profile"
)

func profileFixture(t *testing.T) (*desktopSettings, *credentials.FileStore) {
	t.Helper()
	dir := t.TempDir()
	keys, err := credentials.NewFileStore(filepath.Join(dir, "credentials.json"), filepath.Join(dir, "key"))
	require.NoError(t, err)
	return &desktopSettings{dir: dir, keys: keys, write: writeSettingsFile}, keys
}

func testPrimary(key, model string) config.LLMClientConfig {
	return config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: model, APIKey: key, BaseURL: "https://fixture.invalid/v1"}}
}

func TestProviderProfileRecovery(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"intent", "previous", "current", "after publication", "success"} {
		t.Run(at, func(t *testing.T) {
			d, keys := profileFixture(t)
			require.NoError(t, d.restore(&config.Config{}))
			require.NoError(t, d.commit(0, testPrimary("key-before", "first")))
			saved := d.current
			injected := errors.New("disk unavailable")
			d.write = func(path string, data []byte) error {
				base := filepath.Base(path)
				if base == map[string]string{"intent": pendingSettingsName, "previous": previousSettingsName, "current": settingsName}[at] {
					return injected
				}
				err := writeSettingsFile(path, data)
				if at == "after publication" && base == settingsName && err == nil {
					return injected
				}
				return err
			}
			err := d.commit(1, testPrimary("key-after", "second"))
			published := at == "success" || at == "after publication"
			if !published {
				require.ErrorIs(t, err, injected)
			} else {
				require.NoError(t, err)
			}
			// Simulate a restart using only the files.
			fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
			cfg := config.Config{LLMClient: testPrimary("unrelated-old", "stale")}
			require.NoError(t, fresh.restore(&cfg))
			expected := testPrimary("key-before", "first")
			if published {
				expected = testPrimary("key-after", "second")
			}
			require.Equal(t, expected.ActiveModel(), cfg.LLMClient.ActiveModel())
			require.Equal(t, expected.ActiveAPIKey(), cfg.LLMClient.ActiveAPIKey())
			original, ok, err := keys.Load(saved.Primary.reference())
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "key-before", original)
			require.ErrorIs(t, fresh.commit(0, testPrimary("another", "third")), errStaleRevision)
			require.NoFileExists(t, filepath.Join(d.dir, pendingSettingsName))
			for _, name := range []string{settingsName, previousSettingsName, "credentials.json"} {
				b, err := os.ReadFile(filepath.Join(d.dir, name))
				if name == previousSettingsName && os.IsNotExist(err) {
					continue
				}
				require.NoError(t, err)
				require.NotContains(t, string(b), "key-before")
				require.NotContains(t, string(b), "key-after")
			}
		})
	}
}

func TestProviderProfileRejectsBrokenOrRedirectedSettings(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"corrupt", "future", "endpoint", "missing-key", "unknown", "no-current"} {
		t.Run(fault, func(t *testing.T) {
			d, keys := profileFixture(t)
			require.NoError(t, d.commit(0, testPrimary("never-forward", "first")))
			require.NoError(t, d.commit(1, testPrimary("known-good", "second")))
			path := filepath.Join(d.dir, settingsName)
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			var doc map[string]any
			require.NoError(t, json.Unmarshal(raw, &doc))
			switch fault {
			case "future":
				doc["schemaVersion"] = 2
			case "unknown":
				doc["unknown"] = true
			case "endpoint":
				doc["primary"].(map[string]any)["endpoint"] = "https://other.invalid"
			case "missing-key":
				require.NoError(t, keys.DeleteCredential(d.current.Primary.reference()))
			}
			raw, err = json.Marshal(doc)
			require.NoError(t, err)
			if fault == "corrupt" {
				raw = []byte("{")
			}
			if fault == "no-current" {
				require.NoError(t, os.Remove(path))
			} else {
				require.NoError(t, os.WriteFile(path, raw, 0600))
			}
			fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
			var cfg config.Config
			require.Error(t, fresh.restore(&cfg))
			require.Empty(t, cfg.LLMClient.ActiveAPIKey())
			require.Error(t, fresh.commit(0, testPrimary("bad", "third")))
			actual, err := os.ReadFile(path)
			if fault == "no-current" {
				require.ErrorIs(t, err, os.ErrNotExist)
			} else {
				require.NoError(t, err)
				require.Equal(t, raw, actual)
			}
		})
	}
}

func TestProviderProfileKeylessDoesNotHydrateLegacyCredential(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	require.NoError(t, keys.Save("local", "old-secret"))
	for _, model := range []string{"first", "second", "third"} {
		require.NoError(t, d.commit(d.current.Revision, testPrimary("key-"+model, model)))
	}
	b, err := os.ReadFile(filepath.Join(d.dir, "credentials.json"))
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(b), "provider-v1-"), "keep current and rollback keys only")
	local := testPrimary("", "local-model")
	local.Provider = "local"
	local.SetActiveBaseURL("http://localhost:8000/v1")
	require.NoError(t, d.commit(3, local))
	var cfg config.Config
	require.NoError(t, d.restore(&cfg))
	require.Empty(t, cfg.LLMClient.ActiveAPIKey())
	require.Equal(t, "local-model", cfg.LLMClient.ActiveModel())
	require.Equal(t, "completions", cfg.LLMClient.OpenAI.API)
}

func TestStartupMissingProviderKeyAllowsRepairWithoutFallback(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	require.NoError(t, d.commit(0, testPrimary("initial", "saved-model")))
	require.NoError(t, keys.DeleteCredential(d.current.Primary.reference()))
	require.NoError(t, keys.Save("openai", "old-secret"))
	cfg := &config.Config{LLMClient: testPrimary("fallback-secret", "fallback-model"), ConfigPath: "private-path"}
	cfg.Memory.Enabled = true
	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	require.NoError(t, fresh.restoreForStartup(cfg))
	require.True(t, fresh.managed.Load())
	require.True(t, cfg.LLMClient.Disconnected)
	require.Empty(t, cfg.LLMClient.ActiveAPIKey())
	a := &app{cfg: cfg, desktopSettings: fresh, singleUser: true, listenAddr: "private-listener", publicURL: "private-url"}
	rr := httptest.NewRecorder()
	a.setupStatusHandler()(rr, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	var status setupStatusResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &status))
	require.Equal(t, "repair_required", status.State)
	require.False(t, status.Ready)
	require.True(t, status.Verified)
	require.False(t, status.EmbeddingRequired)
	require.Equal(t, "saved-model", status.Model)
	require.Equal(t, "https://fixture.invalid/v1", status.Endpoint)
	for _, forbidden := range []string{"private-", "secret", "configPath", "listenAddr", "baseUrl", "fallback-model"} {
		require.NotContains(t, rr.Body.String(), forbidden)
	}
	require.ErrorIs(t, fresh.commit(0, testPrimary("stale", "old")), errStaleRevision)
	require.NoError(t, fresh.commit(status.Revision, testPrimary("repaired", "new-model")))
	require.NoError(t, fresh.restoreForStartup(cfg))
	require.True(t, a.hasPrimaryCredential())
	require.Equal(t, "repaired", cfg.LLMClient.ActiveAPIKey())
	require.NoError(t, os.WriteFile(filepath.Join(d.dir, settingsName), []byte("{"), 0600))
	require.Error(t, fresh.restoreForStartup(cfg))
}

// A profile that saved the Code QA panel before the feature was removed must
// still load. The panel is ignored and gone after the next save.
func TestProfileWithRetiredCodeQAPanelStillLoads(t *testing.T) {
	t.Parallel()
	d, keys := profileFixture(t)
	require.NoError(t, d.commit(0, testPrimary("key", "model")))
	path := filepath.Join(d.dir, settingsName)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	doc["runtime"] = map[string]any{"codeQA": map[string]any{"enabled": true, "artifactDir": "reviews"}}
	raw, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0600))

	fresh := &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "key", cfg.LLMClient.ActiveAPIKey())
	require.Nil(t, fresh.current.Runtime.RetiredCodeQA)
	require.NoError(t, fresh.commit(fresh.current.Revision, testPrimary("key", "next")))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(saved), "codeQA")
}

// profileConfig gives the test a fresh profile and an unrelated working
// directory. It returns the location of the profile's legacy config.yaml.
func profileConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(t.TempDir())
	dir := filepath.Join(home, profile.DirectoryName)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	return filepath.Join(dir, "config.yaml")
}
