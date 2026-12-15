package agentd

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

// SQLite removes its write-ahead log when the last connection closes, so a
// log left behind means a failed startup kept the database open.
func TestNewAppReleasesDatabaseOnFailure(t *testing.T) {
	tests := map[string]struct {
		configure func(*config.Config)
		want      string
	}{
		"before the app exists": {
			configure: func(cfg *config.Config) {
				cfg.Summary.Enabled = true
				cfg.Summary.LLMClient.Provider = "bogus"
			},
			want: "build summary llm provider",
		},
		"while the app initializes": {
			configure: func(cfg *config.Config) {
				cfg.BeliefMemory.Enabled = true
				cfg.BeliefMemory.EnableDistillation = true
				cfg.BeliefMemory.Distillation.Mode = "llm"
				cfg.Memory.Specialists.BeliefDistillation = "missing-specialist"
			},
			want: `memory specialist "missing-specialist" not found`,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("USERPROFILE", dir)
			t.Setenv("MANIFOLD_SECRETS_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
			t.Setenv("MANIFOLD_CONFIG", filepath.Join(dir, "missing.yaml"))
			t.Chdir(dir)
			cfg, err := config.Load()
			require.NoError(t, err)
			cfg.Workdir = dir
			cfg.Databases.SQLite.Path = filepath.Join(dir, "manifold.db")
			test.configure(&cfg)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			app, err := newApp(ctx, &cfg, nil, "", nil)

			require.ErrorContains(t, err, test.want)
			assert.Nil(t, app)
			assert.FileExists(t, cfg.Databases.SQLite.Path)
			assert.NoFileExists(t, cfg.Databases.SQLite.Path+"-wal")
		})
	}
}

func TestOptionalBrowserFailureKeepsChatAvailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("MANIFOLD_CONFIG", filepath.Join(dir, "missing.yaml"))
	t.Setenv("MANIFOLD_SECRETS_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Chdir(dir)
	cfg, err := config.Load()
	require.NoError(t, err)
	cfg.Workdir = dir
	cfg.Databases.SQLite.Path = filepath.Join(dir, "chat.db")
	cfg.Browser = config.BrowserConfig{Enabled: true, Headless: config.BrowserRoute{
		Enabled: true, Shell: filepath.Join(dir, "private-missing", "chrome-headless-shell"),
		Origins: []string{"https://private.invalid"},
	}}
	a, err := newApp(t.Context(), &cfg, nil, "", nil)
	require.NoError(t, err)
	defer a.close()
	require.Nil(t, a.browserChat)
	require.Nil(t, a.chromeBrowser)
	require.Nil(t, a.safariSessions)
	_, err = a.chatStore.EnsureSession(t.Context(), nil, "plain", "Chat")
	require.NoError(t, err)
	for _, method := range []string{"GET", "PATCH"} {
		w := httptest.NewRecorder()
		a.browserSettings(w, httptest.NewRequestWithContext(t.Context(), method, "/api/browser/settings", nil))
		if method == "GET" {
			require.Equal(t, 200, w.Code)
			require.JSONEq(t, `{"unavailable":true}`, w.Body.String())
		} else {
			require.Equal(t, 503, w.Code)
		}
	}
	w := httptest.NewRecorder()
	a.browserSession(w, httptest.NewRequestWithContext(t.Context(), "POST", "/api/browser/session?session_id=plain", nil))
	require.Equal(t, 204, w.Code)
}
