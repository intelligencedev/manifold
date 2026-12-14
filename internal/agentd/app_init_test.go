package agentd

import (
	"context"
	"encoding/base64"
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
				cfg.Auth.Enabled = true
				cfg.Auth.Provider = "bogus"
			},
			want: "unsupported auth provider",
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

			app, err := newApp(ctx, &cfg, nil, "")

			require.ErrorContains(t, err, test.want)
			assert.Nil(t, app)
			assert.FileExists(t, cfg.Databases.SQLite.Path)
			assert.NoFileExists(t, cfg.Databases.SQLite.Path+"-wal")
		})
	}
}
